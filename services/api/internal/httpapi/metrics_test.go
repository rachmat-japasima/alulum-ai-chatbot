package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"
)

func TestMetricsEndpointReturnsUnavailableExposition(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, testCase := range []struct {
		name          string
		monitoring    *monitoring.Service
		wantEmbedding string
		wantOCR       string
	}{
		{name: "unconfigured monitoring", monitoring: nil, wantEmbedding: "0", wantOCR: "0"},
		{name: "unavailable snapshot", monitoring: monitoring.NewService(nil, nil, monitoring.Config{}), wantEmbedding: "0", wantOCR: "0"},
		{
			name:          "unavailable snapshot with configured embedding flag",
			monitoring:    monitoring.NewService(nil, nil, monitoring.Config{EmbeddingEnabled: true}),
			wantEmbedding: "1",
			wantOCR:       "0",
		},
		{
			name:          "unavailable snapshot with configured OCR flag",
			monitoring:    monitoring.NewService(nil, nil, monitoring.Config{OCREnabled: true}),
			wantEmbedding: "0",
			wantOCR:       "1",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			router := NewRouter(Dependencies{Logger: logger, Environment: "test", Monitoring: testCase.monitoring, KnowledgeServiceToken: "service-secret"})
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
			request.Header.Set("Authorization", "Bearer service-secret")
			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
			}
			if !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/plain; version=0.0.4") {
				t.Fatalf("content type = %q", recorder.Header().Get("Content-Type"))
			}
			body := recorder.Body.String()
			for _, line := range []string{
				"alulum_monitoring_up 0",
				`alulum_monitoring_status{status="ok"} 0`,
				`alulum_monitoring_status{status="degraded"} 0`,
				`alulum_monitoring_status{status="partial"} 0`,
				`alulum_component_up{component="queues_inbound"} 0`,
				`alulum_component_up{component="queues_outbox"} 0`,
				`alulum_component_up{component="agent_runs"} 0`,
				`alulum_component_up{component="knowledge_attention"} 0`,
				"alulum_postgres_up 0",
				"alulum_redis_up 0",
				"alulum_waha_configured 0",
				"alulum_waha_ok 0",
				"alulum_waha_stale 0",
				"alulum_waha_observed_timestamp_seconds 0",
				"alulum_waha_stale_after_seconds 0",
				`alulum_inbound_jobs{status="queued"} 0`,
				`alulum_inbound_jobs{status="leased"} 0`,
				"alulum_inbound_dead_lettered 0",
				"alulum_inbound_dead_lettered_24h 0",
				"alulum_inbound_expired_leases 0",
				"alulum_inbound_oldest_queued_age_seconds 0",
				"alulum_inbound_oldest_dead_letter_age_seconds 0",
				`alulum_outbox_jobs{status="pending"} 0`,
				`alulum_outbox_jobs{status="processing"} 0`,
				"alulum_outbox_dead_lettered 0",
				"alulum_outbox_dead_lettered_24h 0",
				"alulum_outbox_expired_leases 0",
				"alulum_outbox_oldest_pending_age_seconds 0",
				"alulum_outbox_oldest_dead_letter_age_seconds 0",
				`alulum_agent_runs{status="queued"} 0`,
				`alulum_agent_runs{status="running"} 0`,
				"alulum_agent_runs_failed_24h 0",
				"alulum_agent_runs_timed_out_24h 0",
				"alulum_agent_runs_oldest_active_age_seconds 0",
				"alulum_knowledge_attention_count 0",
				"alulum_knowledge_oldest_attention_age_seconds 0",
				"alulum_embedding_enabled " + testCase.wantEmbedding,
				"alulum_knowledge_ocr_enabled " + testCase.wantOCR,
				"alulum_knowledge_verifier_enabled 0",
				"alulum_knowledge_verifier_calls 0",
				`alulum_knowledge_verifier_verdicts{verdict="sufficient"} 0`,
				`alulum_knowledge_verifier_verdicts{verdict="insufficient"} 0`,
				"alulum_knowledge_verifier_failures 0",
				"alulum_knowledge_verifier_fallbacks 0",
				"alulum_knowledge_verifier_input_tokens 0",
				"alulum_knowledge_verifier_output_tokens 0",
				"alulum_knowledge_verifier_total_tokens 0",
				"alulum_knowledge_verifier_latency_ms 0",
			} {
				if !strings.Contains(body, line+"\n") {
					t.Fatalf("missing %q in exposition:\n%s", line, body)
				}
			}
			if strings.Count(body, "\n") != 48 {
				t.Fatalf("expected 48 series, got %d:\n%s", strings.Count(body, "\n"), body)
			}
			for _, forbidden := range []string{"request_id", "password", "secret", "error", "AUTH_", `"error"`} {
				if strings.Contains(body, forbidden) {
					t.Fatalf("exposition leaked %q:\n%s", forbidden, body)
				}
			}
		})
	}
}

func TestMetricsEndpointRequiresServiceAuthentication(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, testCase := range []struct {
		name       string
		token      string
		header     string
		wantStatus int
		wantCode   string
	}{
		{name: "missing token", token: "service-secret", wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED"},
		{name: "wrong token", token: "service-secret", header: "Bearer wrong", wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED"},
		{name: "unconfigured token", wantStatus: http.StatusServiceUnavailable, wantCode: "INTERNAL_AUTH_UNAVAILABLE"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			router := NewRouter(Dependencies{Logger: logger, Environment: "test", KnowledgeServiceToken: testCase.token})
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
			if testCase.header != "" {
				request.Header.Set("Authorization", testCase.header)
			}
			router.ServeHTTP(recorder, request)

			if recorder.Code != testCase.wantStatus {
				t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
			}
			body := recorder.Body.String()
			if !strings.Contains(body, `"code":"`+testCase.wantCode+`"`) || !strings.Contains(body, `"request_id"`) {
				t.Fatalf("unexpected error envelope: %s", body)
			}
			if strings.Contains(body, "alulum_") {
				t.Fatalf("unauthenticated request received metrics: %s", body)
			}
		})
	}
}

func TestMetricsEndpointRejectsWrongMethodWithEnvelope(t *testing.T) {
	router := NewRouter(Dependencies{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test", KnowledgeServiceToken: "service-secret"})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/internal/metrics", nil))

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("content type = %q", recorder.Header().Get("Content-Type"))
	}
	if body := recorder.Body.String(); !strings.Contains(body, `"code":"METHOD_NOT_ALLOWED"`) || !strings.Contains(body, `"request_id"`) {
		t.Fatalf("unexpected error envelope: %s", body)
	}
}

func TestMetricsEndpointExposesVerifierRecorderSnapshotMetadataOnly(t *testing.T) {
	recorder := knowledge.NewVerifierMetricsRecorder()
	recorder.ObserveVerifierResponse(knowledge.VerifierMetadata{
		Provider: "deepseek", RequestedModel: "secret-model", PromptVersion: knowledge.VerifierPromptVersion,
		Outcome: string(knowledge.VerifierOutcomeSufficient), Verdict: string(knowledge.VerdictSufficient),
		InputTokens: 10, OutputTokens: 3, TotalTokens: 13, LatencyMS: 1.5,
	})
	recorder.ObserveVerifierResponse(knowledge.VerifierMetadata{
		Provider: "deepseek", RequestedModel: "secret-model", PromptVersion: knowledge.VerifierPromptVersion,
		Outcome: string(knowledge.VerifierOutcomeInsufficient), Verdict: string(knowledge.VerdictInsufficient),
		InputTokens: 12, OutputTokens: 4, TotalTokens: 16,
	})
	recorder.ObserveVerifierResponse(knowledge.VerifierMetadata{
		Provider: "deepseek", RequestedModel: "secret-model", PromptVersion: knowledge.VerifierPromptVersion,
		Outcome: string(knowledge.VerifierOutcomeError), ErrorCode: knowledge.CodeVerifierTimeout, Fallback: true,
	})
	router := NewRouter(Dependencies{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
		KnowledgeServiceToken: "service-secret", VerifierMetrics: recorder, VerifierEnabled: true,
	})
	recorderHTTP := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
	request.Header.Set("Authorization", "Bearer service-secret")
	router.ServeHTTP(recorderHTTP, request)
	if recorderHTTP.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorderHTTP.Code, recorderHTTP.Body.String())
	}
	body := recorderHTTP.Body.String()
	for _, line := range []string{
		"alulum_knowledge_verifier_enabled 1",
		"alulum_knowledge_verifier_calls 3",
		`alulum_knowledge_verifier_verdicts{verdict="sufficient"} 1`,
		`alulum_knowledge_verifier_verdicts{verdict="insufficient"} 1`,
		"alulum_knowledge_verifier_failures 1",
		"alulum_knowledge_verifier_fallbacks 1",
		"alulum_knowledge_verifier_input_tokens 22",
		"alulum_knowledge_verifier_output_tokens 7",
		"alulum_knowledge_verifier_total_tokens 29",
		"alulum_knowledge_verifier_latency_ms 1.5",
	} {
		if !strings.Contains(body, line+"\n") {
			t.Fatalf("missing %q in exposition:\n%s", line, body)
		}
	}
	for _, forbidden := range []string{"secret-model", "query", "candidate", "VERIFIER_TIMEOUT", "deepseek"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("exposition leaked %q:\n%s", forbidden, body)
		}
	}
}
