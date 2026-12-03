package httpapi

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	conversationapp "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

type concurrentHTTPRuntime struct {
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *concurrentHTTPRuntime) Stream(ctx context.Context, request agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error {
	r.calls.Add(1)
	r.once.Do(func() { close(r.started) })
	select {
	case <-r.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	events := []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-" + request.RequestID, EventType: "run.started", Status: "running"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-" + request.RequestID, EventType: "message.delta", Status: "streaming", ContentDelta: "race answer"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-" + request.RequestID, EventType: "message.completed", Status: "completed"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-" + request.RequestID, EventType: "run.completed", Status: "completed"},
	}
	for _, event := range events {
		if err := receive(event); err != nil {
			return err
		}
	}
	return nil
}

type concurrentHTTPResult struct {
	recorder *httptest.ResponseRecorder
	key      string
}

func TestConcurrentDifferentKeysReturnPersistedActiveExecutionHeaders(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client, err := database.Open(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	ownerID, unitID := uuid.New(), uuid.New()
	if err := client.DB.Exec("INSERT INTO users (id,email,display_name) VALUES (?, ?, 'Race User')", ownerID, ownerID.String()+"@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(
		"INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Race Unit', ?)",
		unitID, "RACE-"+unitID.String()[:8], "race-unit-"+unitID.String(),
	).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.DB.Exec("DELETE FROM conversations WHERE owner_user_id = ?", ownerID).Error
		_ = client.DB.Exec("DELETE FROM education_units WHERE id = ?", unitID).Error
		_ = client.DB.Exec("DELETE FROM users WHERE id = ?", ownerID).Error
		_ = client.Close()
	})

	principal := access.Principal{UserID: ownerID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
		Permissions: []string{conversationapp.PermissionCreate, conversationapp.PermissionRead, conversationapp.PermissionReply},
	}}}

	const rounds = 10
	const requestCount = 6
	for round := 0; round < rounds; round++ {
		t.Run(fmt.Sprintf("round %d", round+1), func(t *testing.T) {
			runtime := &concurrentHTTPRuntime{started: make(chan struct{}), release: make(chan struct{})}
			store := conversationapp.NewPostgresStore(client.DB)
			service := conversationapp.NewService(store, runtime, 5*time.Second)
			conversation, err := service.Create(context.Background(), principal, unitID, fmt.Sprintf("Race %d", round+1))
			if err != nil {
				t.Fatal(err)
			}
			router := NewRouter(Dependencies{
				Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
				Authenticator: staticAuthenticator{principal: principal}, Conversations: service,
			})

			start := make(chan struct{})
			results := make(chan concurrentHTTPResult, requestCount)
			for index := 0; index < requestCount; index++ {
				key := fmt.Sprintf("race-%d-%d", round+1, index+1)
				go func(key string) {
					<-start
					request := httptest.NewRequest(
						http.MethodPost,
						"/api/v1/conversations/"+conversation.ID.String()+"/messages",
						strings.NewReader(`{"message":"`+key+`"}`),
					)
					request.Header.Set("Authorization", "Bearer test")
					request.Header.Set("Content-Type", "application/json")
					request.Header.Set("Idempotency-Key", key)
					recorder := httptest.NewRecorder()
					router.ServeHTTP(recorder, request)
					results <- concurrentHTTPResult{recorder: recorder, key: key}
				}(key)
			}
			close(start)

			select {
			case <-runtime.started:
			case <-time.After(5 * time.Second):
				close(runtime.release)
				t.Fatal("winning runtime did not start")
			}
			var active struct {
				ID     uuid.UUID
				Status string
			}
			if err := client.DB.Raw(
				"SELECT id, status FROM agent_runs WHERE conversation_id = ? AND status IN ('queued', 'running')",
				conversation.ID,
			).Scan(&active).Error; err != nil {
				close(runtime.release)
				t.Fatal(err)
			}
			if active.ID == uuid.Nil || active.Status != "running" {
				close(runtime.release)
				t.Fatalf("unexpected active execution: %+v", active)
			}

			for index := 0; index < requestCount-1; index++ {
				select {
				case result := <-results:
					reportedStatus := result.recorder.Header().Get("X-Run-Status")
					if reportedStatus != "queued" && reportedStatus != "running" {
						t.Fatalf("request %s reported invalid active status %q", result.key, reportedStatus)
					}
					assertActiveExecutionResponse(t, result.recorder, active.ID, conversation.ID, reportedStatus)
					if headerRunID := result.recorder.Header().Get("X-Run-ID"); headerRunID != active.ID.String() {
						t.Fatalf("request %s reported run %s, persisted active run is %s", result.key, headerRunID, active.ID)
					}
				case <-time.After(5 * time.Second):
					close(runtime.release)
					t.Fatalf("only %d of %d losing requests returned", index, requestCount-1)
				}
			}
			close(runtime.release)

			var winner concurrentHTTPResult
			select {
			case winner = <-results:
			case <-time.After(5 * time.Second):
				t.Fatal("winning request did not finish")
			}
			if winner.recorder.Code != http.StatusOK || winner.recorder.Header().Get("X-Run-ID") != active.ID.String() {
				t.Fatalf("winning request = %d headers=%v body=%s", winner.recorder.Code, winner.recorder.Header(), winner.recorder.Body.String())
			}
			if got := runtime.calls.Load(); got != 1 {
				t.Fatalf("runtime invoked %d times, want 1", got)
			}

			var runs, messages, inbound, assistant int64
			if err := client.DB.Raw("SELECT count(*) FROM agent_runs WHERE conversation_id = ?", conversation.ID).Scan(&runs).Error; err != nil {
				t.Fatal(err)
			}
			if err := client.DB.Raw("SELECT count(*) FROM messages WHERE conversation_id = ?", conversation.ID).Scan(&messages).Error; err != nil {
				t.Fatal(err)
			}
			if err := client.DB.Raw("SELECT count(*) FROM messages WHERE conversation_id = ? AND sender_type = 'contact'", conversation.ID).Scan(&inbound).Error; err != nil {
				t.Fatal(err)
			}
			if err := client.DB.Raw("SELECT count(*) FROM messages WHERE conversation_id = ? AND sender_type = 'agent'", conversation.ID).Scan(&assistant).Error; err != nil {
				t.Fatal(err)
			}
			if runs != 1 || messages != 2 || inbound != 1 || assistant != 1 {
				t.Fatalf("unexpected persisted state runs=%d messages=%d inbound=%d assistant=%d", runs, messages, inbound, assistant)
			}
		})
	}
}
