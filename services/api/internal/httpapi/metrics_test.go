package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"
)

func TestMetricsEndpointReturnsUnavailableExposition(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, testCase := range []struct {
		name          string
		monitoring    *monitoring.Service
		wantEmbedding string
	}{
		{name: "unconfigured monitoring", monitoring: nil, wantEmbedding: "0"},
		{name: "unavailable snapshot", monitoring: monitoring.NewService(nil, nil, monitoring.Config{}), wantEmbedding: "0"},
		{
			name:          "unavailable snapshot with configured embedding flag",
			monitoring:    monitoring.NewService(nil, nil, monitoring.Config{EmbeddingEnabled: true}),
			wantEmbedding: "1",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			router := NewRouter(Dependencies{Logger: logger, Environment: "test", Monitoring: testCase.monitoring})
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/internal/metrics", nil))

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
			}
			if !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/plain; version=0.0.4") {
				t.Fatalf("content type = %q", recorder.Header().Get("Content-Type"))
			}
			body := recorder.Body.String()
			for _, line := range []string{
				"alulum_monitoring_up 0",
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
			} {
				if !strings.Contains(body, line+"\n") {
					t.Fatalf("missing %q in exposition:\n%s", line, body)
				}
			}
			if strings.Count(body, "\n") != 30 {
				t.Fatalf("expected 30 series, got %d:\n%s", strings.Count(body, "\n"), body)
			}
			for _, forbidden := range []string{"request_id", "password", "secret", "error", "AUTH_", `"error"`} {
				if strings.Contains(body, forbidden) {
					t.Fatalf("exposition leaked %q:\n%s", forbidden, body)
				}
			}
		})
	}
}

func TestMetricsEndpointRejectsWrongMethodWithEnvelope(t *testing.T) {
	router := NewRouter(Dependencies{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test"})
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
