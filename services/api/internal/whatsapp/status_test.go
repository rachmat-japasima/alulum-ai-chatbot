package whatsapp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

func TestWAHAClientGetConnectionStatusRequestAuthAndStateMapping(t *testing.T) {
	const (
		session = "Al-Ulum Bot/Secondary"
		apiKey  = "waha-status-api-key"
	)
	var (
		mu            sync.Mutex
		method        string
		escapedPath   string
		rawQuery      string
		apiKeyHeader  string
		acceptHeader  string
		requestCount  int
		currentStatus = "WORKING"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method = r.Method
		escapedPath = r.URL.EscapedPath()
		rawQuery = r.URL.RawQuery
		apiKeyHeader = r.Header.Get("X-Api-Key")
		acceptHeader = r.Header.Get("Accept")
		requestCount++
		status := currentStatus
		mu.Unlock()
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.Header.Get("X-Api-Key") != apiKey {
			t.Errorf("missing or wrong API key header")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"`+session+`","status":"`+status+`","extra":"ignored"}`)
	}))
	defer server.Close()

	client, err := NewWAHAClient(server.URL+"/base/?ignored=1", apiKey, session, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		status        string
		wantConnected bool
	}{
		{"WORKING", true},
		{"STARTING", false},
		{"SCAN_QR_CODE", false},
		{"STOPPED", false},
		{"FAILED", false},
	}
	for _, testCase := range cases {
		mu.Lock()
		currentStatus = testCase.status
		mu.Unlock()
		got, err := client.GetConnectionStatus(context.Background())
		if err != nil {
			t.Fatalf("%s: %v", testCase.status, err)
		}
		if got.Connected != testCase.wantConnected || got.State != testCase.status {
			t.Fatalf("%s: got %+v, want connected=%v state=%s", testCase.status, got, testCase.wantConnected, testCase.status)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if requestCount != len(cases) {
		t.Fatalf("request count = %d, want %d", requestCount, len(cases))
	}
	if method != http.MethodGet || escapedPath != "/base/api/sessions/Al-Ulum%20Bot%2FSecondary" ||
		rawQuery != "" || apiKeyHeader != apiKey || !strings.Contains(acceptHeader, "application/json") {
		t.Fatalf("unexpected request: method=%q escapedPath=%q rawQuery=%q apiKey=%q accept=%q",
			method, escapedPath, rawQuery, apiKeyHeader, acceptHeader)
	}
}

func TestWAHAClientGetConnectionStatusErrorsAreSafe(t *testing.T) {
	const (
		session       = "Al-Ulum-Bot-Secret"
		apiKey        = "waha-secret-key-123"
		providerBody  = "provider-response-secret-body"
		mismatchName  = "other-secret-session"
		sessionMarker = "Al-Ulum-Bot-Secret"
	)
	forbidden := []string{apiKey, sessionMarker, providerBody, mismatchName}

	assertSafe := func(t *testing.T, err error, wantCode string, wantStatus int) {
		t.Helper()
		if err == nil {
			t.Fatal("expected error")
		}
		var statusErr *sessionStatusError
		if !errors.As(err, &statusErr) {
			t.Fatalf("error type = %T, want *sessionStatusError", err)
		}
		if statusErr.code != wantCode || statusErr.statusCode != wantStatus {
			t.Fatalf("error = %+v, want code=%q status=%d", statusErr, wantCode, wantStatus)
		}
		message := err.Error()
		for _, value := range forbidden {
			if strings.Contains(message, value) {
				t.Fatalf("error %q leaked forbidden value %q", message, value)
			}
		}
		if strings.Contains(message, "127.0.0.1") || strings.Contains(message, "http://") || strings.Contains(message, "https://") {
			t.Fatalf("error %q leaked endpoint URL", message)
		}
	}

	t.Run("non-2xx unauthorized", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, providerBody)
		}))
		defer server.Close()
		client, err := NewWAHAClient(server.URL, apiKey, session, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetConnectionStatus(context.Background())
		assertSafe(t, err, "", http.StatusUnauthorized)
	})

	t.Run("missing session 404", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"`+providerBody+`"}`)
		}))
		defer server.Close()
		client, err := NewWAHAClient(server.URL, apiKey, session, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetConnectionStatus(context.Background())
		assertSafe(t, err, "", http.StatusNotFound)
	})

	t.Run("malformed json", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{not-json `+providerBody)
		}))
		defer server.Close()
		client, err := NewWAHAClient(server.URL, apiKey, session, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetConnectionStatus(context.Background())
		assertSafe(t, err, wahaSessionStatusResponseInvalid, 0)
	})

	t.Run("missing status field", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"name":"`+session+`","status":"   "}`)
		}))
		defer server.Close()
		client, err := NewWAHAClient(server.URL, apiKey, session, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetConnectionStatus(context.Background())
		assertSafe(t, err, wahaSessionStatusResponseInvalid, 0)
	})

	t.Run("session mismatch", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"name":"`+mismatchName+`","status":"WORKING"}`)
		}))
		defer server.Close()
		client, err := NewWAHAClient(server.URL, apiKey, session, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetConnectionStatus(context.Background())
		assertSafe(t, err, wahaSessionStatusSessionMismatch, 0)
	})

	t.Run("oversized response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat("a", maxSessionStatusBodySize+1))
		}))
		defer server.Close()
		client, err := NewWAHAClient(server.URL, apiKey, session, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetConnectionStatus(context.Background())
		assertSafe(t, err, wahaSessionStatusTooLarge, 0)
	})

	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer server.Close()
		client, err := NewWAHAClient(server.URL, apiKey, session, 40*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetConnectionStatus(context.Background())
		assertSafe(t, err, wahaSessionStatusTimeout, 0)
	})

	t.Run("transport failure", func(t *testing.T) {
		client, err := NewWAHAClient("http://127.0.0.1:1", apiKey, session, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetConnectionStatus(context.Background())
		assertSafe(t, err, wahaSessionStatusRequestFailed, 0)
	})
}

func TestChannelStatusForSessionState(t *testing.T) {
	cases := map[string]string{
		"WORKING":       "active",
		"STARTING":      "disconnected",
		"SCAN_QR_CODE":  "disconnected",
		"STOPPED":       "disconnected",
		"FAILED":        "disconnected",
		"UNKNOWN-STATE": "disconnected",
	}
	for input, want := range cases {
		if got := channelStatusForSessionState(input); got != want {
			t.Fatalf("state %q: got %q, want %q", input, got, want)
		}
	}
}

type stubStatusProbe struct {
	fn func(context.Context) (ConnectionStatus, error)
}

func (s stubStatusProbe) GetConnectionStatus(ctx context.Context) (ConnectionStatus, error) {
	return s.fn(ctx)
}

func TestStatusWorkerConfigurationAndProbeFailureShortCircuit(t *testing.T) {
	store := unreachableWhatsAppStore(t)
	probe := stubStatusProbe{fn: func(context.Context) (ConnectionStatus, error) {
		return ConnectionStatus{}, errors.New("probe failed")
	}}
	if _, err := NewStatusWorker(nil, probe, StatusWorkerConfig{Owner: "owner"}); err == nil {
		t.Fatal("expected nil store error")
	}
	if _, err := NewStatusWorker(store, nil, StatusWorkerConfig{Owner: "owner"}); err == nil {
		t.Fatal("expected nil client error")
	}
	if _, err := NewStatusWorker(store, probe, StatusWorkerConfig{Owner: " "}); err == nil {
		t.Fatal("expected owner validation error")
	}
	worker, err := NewStatusWorker(store, probe, StatusWorkerConfig{Owner: "owner", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if worker.config.Interval != DefaultStatusInterval {
		t.Fatalf("default interval = %v, want %v", worker.config.Interval, DefaultStatusInterval)
	}
	observed, err := worker.ProbeOnce(context.Background())
	if observed || err == nil || err.Error() != "probe failed" {
		t.Fatalf("ProbeOnce = (%v, %v), want probe error without DB access", observed, err)
	}
}

func TestStatusWorkerRunRecordsMetrics(t *testing.T) {
	metrics := observability.NewWorkerMetrics()
	tracker := metrics.Tracker("whatsapp-worker-status", true)
	probe := stubStatusProbe{fn: func(context.Context) (ConnectionStatus, error) {
		return ConnectionStatus{}, &sessionStatusError{code: wahaSessionStatusRequestFailed}
	}}
	worker, err := NewStatusWorker(unreachableWhatsAppStore(t), probe, StatusWorkerConfig{
		Owner: "status-metrics-test", Interval: time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: tracker,
	})
	if err != nil {
		t.Fatal(err)
	}
	runWhatsAppWorkerMetricsCycle(t, tracker, worker.Run)

	state := tracker.State()
	if !state.Enabled || state.Cycles < 1 || state.Errors < 1 || state.LastSuccess.IsZero() || state.LastBatch != 0 {
		t.Fatalf("unexpected status worker metrics state: %+v", state)
	}
	var out bytes.Buffer
	if err := observability.WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`alulum_worker_enabled{worker="whatsapp-worker-status"} 1`,
		`alulum_worker_errors_total{worker="whatsapp-worker-status"}`,
		`alulum_worker_cycles_total{worker="whatsapp-worker-status"}`,
	} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("metrics missing %q:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "WAHA_SESSION_STATUS") || strings.Contains(out.String(), "waha-test-key") {
		t.Fatalf("metrics leaked error code or secret:\n%s", out.String())
	}
}
