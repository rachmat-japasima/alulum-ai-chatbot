package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

func verifierServiceFixture(t *testing.T, options ServiceOptions) (*fakeStore, *Service, uuid.UUID) {
	t.Helper()
	ownerID, unitID := uuid.New(), uuid.New()
	store := &fakeStore{execution: ExecutionContext{
		RunID: uuid.New(), ConversationID: uuid.New(), OwnerUserID: &ownerID, EducationUnitID: &unitID,
		ChannelKey: "web", ChannelType: "web", ChannelProvider: "internal",
		ConversationStatus: "active", ExecutionStatus: "running", AllowedTools: []string{SearchTool},
	}}
	principal := access.Principal{UserID: ownerID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
		Permissions: []string{PermissionRead},
	}}}
	service := NewServiceWithOptions(store, fakeAccess{principal: principal}, options)
	return store, service, unitID
}

func verifierFixtureResults(count int, unitID uuid.UUID) []Result {
	results := make([]Result, 0, count)
	for index := 0; index < count; index++ {
		results = append(results, Result{
			ChunkID: uuid.New(), DocumentID: uuid.New(),
			Title:           "Title " + string(rune('A'+index)),
			Content:         "evidence content " + string(rune('A'+index)) + strings.Repeat("x", MaxContentRunes+50),
			Score:           1.0 - float64(index)/100,
			EducationUnitID: unitID,
		})
	}
	return results
}

func TestVerifierDisabledPreservesSearchContract(t *testing.T) {
	store, service, unitID := verifierServiceFixture(t, ServiceOptions{})
	store.results = verifierFixtureResults(7, unitID)
	response, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "ppdb", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 2 || store.queriedLimit != 2 || store.queriedUnit != unitID || store.queriedAllUnits {
		t.Fatalf("disabled verifier changed scoped retrieval: results=%d store=%+v", len(response.Results), store)
	}
	if len([]rune(response.Results[0].Content)) != MaxContentRunes {
		t.Fatalf("content truncation changed: %d", len([]rune(response.Results[0].Content)))
	}
	for index := range response.Results {
		if response.Results[index].ChunkID != store.results[index].ChunkID {
			t.Fatalf("disabled verifier changed ranking at %d", index)
		}
	}
}

func TestVerifierSufficientReturnsRankedBoundedCandidates(t *testing.T) {
	var mu sync.Mutex
	var captured VerifierInput
	var callCount int
	verifier := NewFakeVerifier(func(_ context.Context, input VerifierInput) (VerifierResult, error) {
		mu.Lock()
		captured = input
		callCount++
		mu.Unlock()
		return VerifierResult{
			Verdict: VerdictSufficient, ResponseModel: "deepseek-chat", InputTokens: 90,
			OutputTokens: 8, TotalTokens: 98, StatusCode: 200, Attempts: 1,
		}, nil
	})
	metrics := NewVerifierMetricsRecorder()
	store, service, unitID := verifierServiceFixture(t, ServiceOptions{
		VerifierEnabled: true, Verifier: verifier, VerifierTopN: 5, VerifierTimeout: time.Second,
		VerifierIdentity: VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat", PromptVersion: VerifierPromptVersion},
		VerifierObserver: metrics,
	})
	store.results = verifierFixtureResults(7, unitID)
	response, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "kapan dibuka?", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 2 || store.queriedLimit != 5 || store.queriedUnit != unitID {
		t.Fatalf("verifier topN/fetch mismatch: results=%d queriedLimit=%d unit=%s", len(response.Results), store.queriedLimit, store.queriedUnit)
	}
	for index := range response.Results {
		if response.Results[index].ChunkID != store.results[index].ChunkID {
			t.Fatalf("verifier changed candidate order at %d", index)
		}
	}
	mu.Lock()
	input := captured
	calls := callCount
	mu.Unlock()
	if calls != 1 || input.Query != "kapan dibuka?" || len(input.Candidates) != 5 {
		t.Fatalf("verifier input calls=%d input=%+v", calls, input)
	}
	for index, candidate := range input.Candidates {
		if candidate.ChunkID != store.results[index].ChunkID {
			t.Fatalf("candidate %d id = %s", index, candidate.ChunkID)
		}
		if len([]rune(candidate.Content)) != MaxContentRunes || len([]rune(candidate.Title)) > 300 {
			t.Fatalf("candidate %d prompt content was not bounded", index)
		}
	}
	raw, _ := json.Marshal(response)
	for _, forbidden := range []string{"verdict", "confidence", "deepseek"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("API response leaked verifier metadata %q: %s", forbidden, raw)
		}
	}
	snapshot := metrics.Snapshot()
	if snapshot.Calls != 1 || snapshot.Sufficient != 1 || snapshot.Insufficient != 0 || snapshot.Errors != 0 ||
		snapshot.Fallbacks != 0 || snapshot.TotalTokens != 98 {
		t.Fatalf("metrics snapshot = %+v", snapshot)
	}
}

func TestVerifierEnabledFailClosedOnEveryNonSufficientOutcome(t *testing.T) {
	timeoutVerifier := NewFakeVerifier(func(ctx context.Context, _ VerifierInput) (VerifierResult, error) {
		<-ctx.Done()
		return VerifierResult{}, ctx.Err()
	})
	cases := []struct {
		name     string
		verifier EvidenceVerifier
		timeout  time.Duration
		cancel   bool
		wantFrom string
		wantCode string
	}{
		{
			name: "insufficient", verifier: NewFakeVerifier(func(context.Context, VerifierInput) (VerifierResult, error) {
				return VerifierResult{Verdict: VerdictInsufficient, StatusCode: 200}, nil
			}), timeout: time.Second,
		},
		{
			name: "provider error", verifier: NewFakeVerifier(func(context.Context, VerifierInput) (VerifierResult, error) {
				return VerifierResult{}, &VerifierError{Code: CodeVerifierRateLimited, StatusCode: 429, Retryable: true, Attempts: 1}
			}), timeout: time.Second, wantCode: CodeVerifierRateLimited,
		},
		{
			name: "malformed verdict", verifier: NewFakeVerifier(func(context.Context, VerifierInput) (VerifierResult, error) {
				return VerifierResult{Verdict: "maybe", StatusCode: 200}, nil
			}), timeout: time.Second, wantCode: CodeVerifierInvalidResponse,
		},
		{
			name: "timeout", verifier: timeoutVerifier, timeout: 25 * time.Millisecond, wantCode: CodeVerifierTimeout,
		},
		{
			name: "canceled", verifier: NewFakeVerifier(func(ctx context.Context, _ VerifierInput) (VerifierResult, error) {
				return VerifierResult{}, ctx.Err()
			}), timeout: time.Second, cancel: true, wantCode: CodeVerifierCanceled,
		},
		{
			name: "not configured", verifier: nil, timeout: time.Second, wantCode: CodeVerifierNotConfigured,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var logged bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelInfo}))
			metrics := NewVerifierMetricsRecorder()
			store, service, unitID := verifierServiceFixture(t, ServiceOptions{
				VerifierEnabled: true, Verifier: test.verifier, VerifierTopN: 5, VerifierTimeout: test.timeout,
				VerifierIdentity: VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat", PromptVersion: VerifierPromptVersion},
				VerifierObserver: VerifierObservers{metrics, NewVerifierLogObserver(logger)},
			})
			store.results = verifierFixtureResults(7, unitID)
			ctx := context.Background()
			if test.cancel {
				canceled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = canceled
			}
			started := time.Now()
			response, err := service.Search(ctx, SearchRequest{RequestID: "request-1", Query: "secret-query-text", Limit: 5})
			if err != nil {
				t.Fatalf("search returned error instead of fail-closed empty: %v", err)
			}
			if len(response.Results) != 0 {
				t.Fatalf("fail-closed violated: results=%+v", response.Results)
			}
			if test.timeout > 0 && test.timeout < time.Second && time.Since(started) > time.Second {
				t.Fatalf("verifier timeout was not bounded: %v", time.Since(started))
			}
			snapshot := metrics.Snapshot()
			if snapshot.Calls != 1 {
				t.Fatalf("metrics calls = %+v", snapshot)
			}
			if test.wantCode == "" {
				if snapshot.Insufficient != 1 || snapshot.Fallbacks != 0 {
					t.Fatalf("insufficient metrics = %+v", snapshot)
				}
			} else if snapshot.Errors != 1 || snapshot.Fallbacks != 1 || !strings.Contains(logged.String(), test.wantCode) {
				t.Fatalf("error metrics/log = %+v log=%s", snapshot, logged.String())
			}
			logText := logged.String()
			for _, required := range []string{"knowledge_verifier", "provider=deepseek", "requested_model=deepseek-chat", "prompt_version=" + VerifierPromptVersion} {
				if !strings.Contains(logText, required) {
					t.Fatalf("metadata log missing %q: %s", required, logText)
				}
			}
			for _, forbidden := range []string{"secret-query-text", "evidence content", "Title A", "deepseek-chat-secret"} {
				if strings.Contains(logText, forbidden) {
					t.Fatalf("metadata log leaked %q: %s", forbidden, logText)
				}
			}
		})
	}
}

func TestVerifierSkipsCallWhenNoCandidatesAndRespectsTopNBound(t *testing.T) {
	var mu sync.Mutex
	var candidatesSeen int
	verifier := NewFakeVerifier(func(_ context.Context, input VerifierInput) (VerifierResult, error) {
		mu.Lock()
		candidatesSeen = len(input.Candidates)
		mu.Unlock()
		return VerifierResult{Verdict: VerdictSufficient}, nil
	})
	store, service, _ := verifierServiceFixture(t, ServiceOptions{
		VerifierEnabled: true, Verifier: verifier, VerifierTopN: 8, VerifierTimeout: time.Second,
		VerifierIdentity: VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat"},
	})
	store.results = nil
	if response, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "q", Limit: 5}); err != nil || len(response.Results) != 0 || verifier.CallCount() != 0 {
		t.Fatalf("empty candidates called verifier: response=%+v err=%v calls=%d", response, err, verifier.CallCount())
	}

	store.results = verifierFixtureResults(7, uuid.Nil)
	response, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "q", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	seen := candidatesSeen
	mu.Unlock()
	if seen != 7 || store.queriedLimit != 8 || len(response.Results) != 3 {
		t.Fatalf("topN bound mismatch seen=%d queriedLimit=%d results=%d", seen, store.queriedLimit, len(response.Results))
	}
}

func TestVerifierEnabledRejectsUnauthorizedScopeBeforeVerification(t *testing.T) {
	verifier := NewFakeVerifier(func(context.Context, VerifierInput) (VerifierResult, error) {
		return VerifierResult{Verdict: VerdictSufficient}, nil
	})
	store, service, _ := verifierServiceFixture(t, ServiceOptions{
		VerifierEnabled: true, Verifier: verifier, VerifierTimeout: time.Second,
		VerifierIdentity: VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat"},
	})
	store.execution.EducationUnitID = new(uuid.UUID)
	*store.execution.EducationUnitID = uuid.New()
	_, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "q", Limit: 5})
	if err == nil || !strings.Contains(err.Error(), ErrScopeForbidden.Error()) {
		t.Fatalf("expected scope forbidden, got %v", err)
	}
	if verifier.CallCount() != 0 || store.queriedUnit != uuid.Nil {
		t.Fatalf("unauthorized request reached verifier/store: calls=%d store=%+v", verifier.CallCount(), store)
	}
}

func TestVerifierFailureNeverFallsBackToUnfilteredHybrid(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ftsID, vectorID := uuid.New(), uuid.New()
	profile := testHybridProfile(embPrimaryID, "voyage", embedding.VoyageLiteModel, embedding.RolePrimary)
	store := &fakeHybridStore{
		profiles: []embedding.Profile{profile},
		fts: []ftsCandidate{{
			ChunkID: ftsID, DocumentID: uuid.New(), Title: "FTS", Content: "fts", Score: 0.9,
			PublishedAt: now, Sequence: 1,
		}},
		vectors: []vectorCandidate{{ChunkID: vectorID, Distance: 0.1, PublishedAt: now, Sequence: 2}},
		rows: []Result{
			{ChunkID: ftsID, Title: "FTS", Content: "fts", Score: 0.9},
			{ChunkID: vectorID, Title: "Vec", Content: "vec"},
		},
	}
	providers := embedding.NewFakeProviders(map[string]embedding.Embedder{
		embPrimaryID: &embedding.FakeEmbedder{ProfileValue: profile, Query: func(context.Context, string) ([]float32, error) {
			return constantVector(), nil
		}},
	})
	verifier := NewFakeVerifier(func(context.Context, VerifierInput) (VerifierResult, error) {
		return VerifierResult{}, &VerifierError{Code: CodeVerifierUnavailable, StatusCode: 503, Retryable: true, Attempts: 1}
	})
	metrics := NewVerifierMetricsRecorder()
	service := NewServiceWithOptions(store, nil, ServiceOptions{
		EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providers,
		VerifierEnabled: true, Verifier: verifier, VerifierTopN: 5, VerifierTimeout: time.Second,
		VerifierIdentity: VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat"},
		VerifierObserver: metrics,
	})
	results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Fatalf("verifier failure leaked unfiltered hybrid/FTS evidence: %+v", results)
	}
	if store.vectorCalled != 1 || len(store.fetchIDs) != 2 || metrics.Snapshot().Fallbacks != 1 {
		t.Fatalf("hybrid path/verifier metadata unexpected: vec=%d fetch=%v metrics=%+v", store.vectorCalled, store.fetchIDs, metrics.Snapshot())
	}

	successVerifier := NewFakeVerifier(func(_ context.Context, input VerifierInput) (VerifierResult, error) {
		if len(input.Candidates) > 2 {
			t.Fatalf("unexpected candidate count %d", len(input.Candidates))
		}
		return VerifierResult{Verdict: VerdictSufficient}, nil
	})
	service = NewServiceWithOptions(store, nil, ServiceOptions{
		EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providers,
		VerifierEnabled: true, Verifier: successVerifier, VerifierTopN: 5, VerifierTimeout: time.Second,
		VerifierIdentity: VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat"},
	})
	results, err = service.searchScoped(context.Background(), uuid.New(), "query", 2)
	if err != nil || len(results) != 2 {
		t.Fatalf("sufficient verifier hybrid results=%+v err=%v", results, err)
	}
}

func TestVerifierConcurrentSearchCallsAreSafe(t *testing.T) {
	verifier := NewFakeVerifier(func(ctx context.Context, _ VerifierInput) (VerifierResult, error) {
		if err := ctx.Err(); err != nil {
			return VerifierResult{}, err
		}
		return VerifierResult{Verdict: VerdictSufficient, StatusCode: 200}, nil
	})
	store, service, unitID := verifierServiceFixture(t, ServiceOptions{
		VerifierEnabled: true, Verifier: verifier, VerifierTopN: 5, VerifierTimeout: time.Second,
		VerifierIdentity: VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat"},
		VerifierObserver: NewVerifierMetricsRecorder(),
	})
	store.results = verifierFixtureResults(3, unitID)
	var wait sync.WaitGroup
	errCh := make(chan error, 8)
	for index := 0; index < 8; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			response, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "q", Limit: 2})
			if err != nil {
				errCh <- err
				return
			}
			if len(response.Results) != 2 {
				errCh <- ErrInvalidRequest
			}
		}()
	}
	wait.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	if verifier.CallCount() != 8 {
		t.Fatalf("concurrent calls = %d", verifier.CallCount())
	}
}

func TestVerifierObserverMetricsNoContentAndCounts(t *testing.T) {
	recorder := NewVerifierMetricsRecorder()
	recorder.ObserveVerifierResponse(VerifierMetadata{
		Provider: "deepseek", RequestedModel: "m", PromptVersion: VerifierPromptVersion,
		Verdict: string(VerdictSufficient), Outcome: string(VerifierOutcomeSufficient),
		InputTokens: 10, OutputTokens: 3, TotalTokens: 13, LatencyMS: 1.5,
	})
	recorder.ObserveVerifierResponse(VerifierMetadata{
		Provider: "deepseek", RequestedModel: "m", PromptVersion: VerifierPromptVersion,
		Verdict: string(VerdictInsufficient), Outcome: string(VerifierOutcomeInsufficient),
		InputTokens: 12, OutputTokens: 4, TotalTokens: 16,
	})
	recorder.ObserveVerifierResponse(VerifierMetadata{
		Provider: "deepseek", RequestedModel: "m", PromptVersion: VerifierPromptVersion,
		Outcome: string(VerifierOutcomeError), ErrorCode: CodeVerifierTimeout, Fallback: true,
	})
	snapshot := recorder.Snapshot()
	if snapshot.Calls != 3 || snapshot.Sufficient != 1 || snapshot.Insufficient != 1 ||
		snapshot.Errors != 1 || snapshot.Fallbacks != 1 || snapshot.InputTokens != 22 ||
		snapshot.OutputTokens != 7 || snapshot.TotalTokens != 29 || snapshot.LatencyMS != 1.5 {
		t.Fatalf("metrics = %+v", snapshot)
	}
	var logged bytes.Buffer
	slog.New(slog.NewTextHandler(&logged, nil)).Info("noop")
	NewVerifierLogObserver(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))).ObserveVerifierResponse(VerifierMetadata{
		Provider: "deepseek", RequestedModel: "m", ResponseModel: "m-returned",
		PromptVersion: VerifierPromptVersion, Verdict: string(VerdictSufficient),
		Outcome: string(VerifierOutcomeSufficient), ErrorCode: "",
		StatusCode: 200, InputTokens: 10, OutputTokens: 3, TotalTokens: 13,
		LatencyMS: 2.5, Attempts: 1,
	})
	text := logged.String()
	for _, required := range []string{"response_model=m-returned", "total_tokens=13", "status_code=200", "latency_ms=2.5", "attempts=1", "fallback=false"} {
		if !strings.Contains(text, required) {
			t.Fatalf("log missing %q: %s", required, text)
		}
	}
}

func TestVerifierEnabledPreservesAllUnitsScope(t *testing.T) {
	verifier := NewFakeVerifier(func(_ context.Context, input VerifierInput) (VerifierResult, error) {
		if len(input.Candidates) != 4 {
			t.Fatalf("candidates = %d want 4", len(input.Candidates))
		}
		return VerifierResult{Verdict: VerdictSufficient}, nil
	})
	store, service, _ := verifierServiceFixture(t, ServiceOptions{
		VerifierEnabled: true, Verifier: verifier, VerifierTopN: 5, VerifierTimeout: time.Second,
		VerifierIdentity: VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat"},
	})
	contactID := uuid.New()
	store.execution = ExecutionContext{
		RunID: uuid.New(), ConversationID: uuid.New(), ContactID: &contactID,
		ChannelKey: "whatsapp", ChannelType: "whatsapp", ChannelProvider: "waha",
		ConversationStatus: "active", ExecutionStatus: "running", AllowedTools: []string{SearchTool},
		RunMetadata: json.RawMessage(`{"validated_scope":{"type":"all_units"}}`),
	}
	store.results = verifierFixtureResults(4, uuid.Nil)
	response, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "q", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !store.queriedAllUnits || store.queriedLimit != 5 || len(response.Results) != 2 || verifier.CallCount() != 1 {
		t.Fatalf("all-units verifier scope changed: store=%+v results=%d calls=%d", store, len(response.Results), verifier.CallCount())
	}
}
