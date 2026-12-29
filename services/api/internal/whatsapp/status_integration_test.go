package whatsapp

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type whatsappChannelObservation struct {
	Status    string
	UpdatedAt time.Time
}

func readWhatsAppChannelObservation(t *testing.T, env *whatsappIntegrationEnv) whatsappChannelObservation {
	t.Helper()
	var observation whatsappChannelObservation
	if err := env.client.DB.Raw(`
		SELECT status, updated_at FROM channels WHERE id = ?`, env.channelID).Scan(&observation).Error; err != nil {
		t.Fatal(err)
	}
	if observation.Status == "" || observation.UpdatedAt.IsZero() {
		t.Fatalf("unexpected whatsapp channel observation: %+v", observation)
	}
	return observation
}

func setWhatsAppChannelStatusForStatusTest(t *testing.T, env *whatsappIntegrationEnv, status string) {
	t.Helper()
	if err := env.client.DB.Exec(`UPDATE channels SET status = ? WHERE id = ?`, status, env.channelID).Error; err != nil {
		t.Fatal(err)
	}
}

func newStatusIntegrationWorker(t *testing.T, env *whatsappIntegrationEnv, rawBaseURL, apiKey, session string) *StatusWorker {
	t.Helper()
	client, err := NewWAHAClient(rawBaseURL, apiKey, session, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := NewStatusWorker(env.store, client, StatusWorkerConfig{
		Owner: "status-integration-test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestIntegrationStatusWorkerProbePersistsWorkingAndRefreshesUpdatedAt(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	const (
		session = "Al-Ulum-Bot"
		apiKey  = "waha-status-integration-key"
	)
	var (
		mu        sync.Mutex
		gotPath   string
		gotAPIKey string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPath = r.URL.EscapedPath()
		gotAPIKey = r.Header.Get("X-Api-Key")
		mu.Unlock()
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"`+session+`","status":"WORKING"}`)
	}))
	defer server.Close()
	worker := newStatusIntegrationWorker(t, env, server.URL, apiKey, session)

	setWhatsAppChannelStatusForStatusTest(t, env, "disconnected")
	before := readWhatsAppChannelObservation(t, env)
	time.Sleep(20 * time.Millisecond)
	observed, err := worker.ProbeOnce(context.Background())
	if err != nil || !observed {
		t.Fatalf("ProbeOnce = (%v, %v), want observed success", observed, err)
	}
	after := readWhatsAppChannelObservation(t, env)
	if after.Status != "active" {
		t.Fatalf("channel status = %q, want active", after.Status)
	}
	if !after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("updated_at did not refresh: before=%s after=%s", before.UpdatedAt, after.UpdatedAt)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/api/sessions/"+session || gotAPIKey != apiKey {
		t.Fatalf("probe request = path %q key %q", gotPath, gotAPIKey)
	}
}

func TestIntegrationStatusWorkerProbeMapsNonWorkingStatesToDisconnected(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	const session = "Al-Ulum-Bot"
	var (
		mu            sync.Mutex
		currentStatus = "STOPPED"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		status := currentStatus
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"`+session+`","status":"`+status+`"}`)
	}))
	defer server.Close()
	worker := newStatusIntegrationWorker(t, env, server.URL, "waha-status-key", session)

	for _, status := range []string{"STOPPED", "FAILED", "STARTING", "SCAN_QR_CODE"} {
		t.Run(status, func(t *testing.T) {
			setWhatsAppChannelStatusForStatusTest(t, env, "active")
			before := readWhatsAppChannelObservation(t, env)
			time.Sleep(20 * time.Millisecond)
			mu.Lock()
			currentStatus = status
			mu.Unlock()
			observed, err := worker.ProbeOnce(context.Background())
			if err != nil || !observed {
				t.Fatalf("ProbeOnce(%s) = (%v, %v), want observed success", status, observed, err)
			}
			after := readWhatsAppChannelObservation(t, env)
			if after.Status != "disconnected" {
				t.Fatalf("%s -> channel status %q, want disconnected", status, after.Status)
			}
			if !after.UpdatedAt.After(before.UpdatedAt) {
				t.Fatalf("%s did not refresh updated_at: before=%s after=%s", status, before.UpdatedAt, after.UpdatedAt)
			}
		})
	}
}

func TestIntegrationStatusWorkerProbeFailureLeavesChannelRowUntouched(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	const session = "Al-Ulum-Bot"
	var (
		mu   sync.Mutex
		mode = "503"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		current := mode
		mu.Unlock()
		switch current {
		case "503":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":"provider-response-secret"}`)
		case "404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"missing-session"}`)
		case "malformed":
			_, _ = io.WriteString(w, `{not-json`)
		default:
			t.Errorf("unknown test mode %q", current)
		}
	}))
	defer server.Close()
	worker := newStatusIntegrationWorker(t, env, server.URL, "waha-status-key", session)

	setWhatsAppChannelStatusForStatusTest(t, env, "active")
	before := readWhatsAppChannelObservation(t, env)
	for _, failureMode := range []string{"503", "404", "malformed"} {
		mu.Lock()
		mode = failureMode
		mu.Unlock()
		observed, err := worker.ProbeOnce(context.Background())
		if observed || err == nil {
			t.Fatalf("%s ProbeOnce = (%v, %v), want probe error", failureMode, observed, err)
		}
		after := readWhatsAppChannelObservation(t, env)
		if after.Status != before.Status || !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Fatalf("%s changed channel row: before=%+v after=%+v", failureMode, before, after)
		}
	}
}
