package whatsapp

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"
)

// TestDeterministicWAHAStatusHeartbeatAcceptance is a deterministic harness for
// the worker heartbeat contract. It uses a short stale threshold while running
// the real WAHA HTTP probe, status worker loop, PostgreSQL channel row update,
// and monitoring WAHA observation path.
func TestDeterministicWAHAStatusHeartbeatAcceptance(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	const (
		session    = "Al-Ulum-Bot"
		apiKey     = "waha-status-acceptance-key"
		interval   = 50 * time.Millisecond
		staleAfter = 2 * time.Second
	)
	var (
		mu            sync.Mutex
		currentStatus = "WORKING"
		failureMode   = ""
		reads         atomic.Int64
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/api/sessions/"+session ||
			r.Header.Get("X-Api-Key") != apiKey {
			t.Errorf("unexpected WAHA probe request: %s %s", r.Method, r.URL.EscapedPath())
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		status := currentStatus
		mode := failureMode
		mu.Unlock()
		if mode != "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":"provider-response-secret"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"`+session+`","status":"`+status+`"}`)
	}))
	defer server.Close()

	client, err := NewWAHAClient(server.URL, apiKey, session, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker, err := NewStatusWorker(env.store, client, StatusWorkerConfig{
		Owner: "status-acceptance", Interval: interval, Logger: logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx)
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("status worker did not stop after cancellation")
		}
	}()

	service := monitoring.NewService(env.client.DB, nil, monitoring.Config{
		WAHAConfigured: true, WAHAStaleSeconds: staleAfter, Logger: logger,
	})
	snapshot := func() monitoring.Snapshot {
		t.Helper()
		got, err := service.Snapshot(context.Background())
		if err != nil {
			t.Fatalf("monitoring snapshot: %v", err)
		}
		return got
	}
	waitFor := func(name string, deadline time.Duration, ready func(monitoring.Snapshot) bool) monitoring.Snapshot {
		t.Helper()
		stop := time.Now().Add(deadline)
		for {
			got := snapshot()
			if ready(got) {
				return got
			}
			if time.Now().After(stop) {
				t.Fatalf("%s timed out; WAHA component = %+v", name, got.Components.WAHA)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	setFake := func(status, mode string) {
		mu.Lock()
		currentStatus = status
		failureMode = mode
		mu.Unlock()
	}
	readChannel := func() whatsappChannelObservation {
		t.Helper()
		return readWhatsAppChannelObservation(t, env)
	}

	// Idle WORKING: heartbeats keep the observation fresh past the short stale
	// threshold, advancing observed_at while the channel stays active.
	first := waitFor("initial idle WORKING observation", 5*time.Second, func(got monitoring.Snapshot) bool {
		waha := got.Components.WAHA
		return waha.Status == "ok" && waha.SessionStatus == "connected" &&
			waha.ObservedAt != nil && waha.ErrorCode == nil
	})
	firstObserved := *first.Components.WAHA.ObservedAt
	firstChannel := readChannel()
	time.Sleep(staleAfter + 300*time.Millisecond)
	afterIdle := snapshot()
	if afterIdle.Components.WAHA.Status != "ok" || afterIdle.Components.WAHA.SessionStatus != "connected" ||
		afterIdle.Components.WAHA.ObservedAt == nil || afterIdle.Components.WAHA.ErrorCode != nil {
		t.Fatalf("idle WORKING WAHA after stale threshold = %+v", afterIdle.Components.WAHA)
	}
	if !afterIdle.Components.WAHA.ObservedAt.After(firstObserved) {
		t.Fatalf("idle WORKING observation did not advance: first=%s after=%s",
			firstObserved, afterIdle.Components.WAHA.ObservedAt)
	}
	afterIdleChannel := readChannel()
	if afterIdleChannel.Status != "active" || !afterIdleChannel.UpdatedAt.After(firstChannel.UpdatedAt) {
		t.Fatalf("idle WORKING channel = %+v, want active refreshed after %s", afterIdleChannel, firstChannel.UpdatedAt)
	}

	// Non-WORKING status maps to disconnected/degraded and still refreshes.
	setFake("STOPPED", "")
	waitFor("STOPPED degraded observation", 3*time.Second, func(got monitoring.Snapshot) bool {
		waha := got.Components.WAHA
		return waha.Status == "degraded" && waha.SessionStatus == "disconnected" && waha.ErrorCode == nil
	})
	if row := readChannel(); row.Status != "disconnected" {
		t.Fatalf("STOPPED channel row = %+v, want disconnected", row)
	}

	// Restore WORKING, then make the probe fail. Repeated failures must leave
	// the last successful observation untouched until it ages stale.
	setFake("WORKING", "")
	waitFor("WORKING restore", 3*time.Second, func(got monitoring.Snapshot) bool {
		waha := got.Components.WAHA
		return waha.Status == "ok" && waha.SessionStatus == "connected" && waha.ErrorCode == nil
	})
	setFake("WORKING", "503")
	failedFrom := reads.Load()
	stop := time.Now().Add(2 * time.Second)
	for reads.Load() < failedFrom+2 {
		if time.Now().After(stop) {
			t.Fatalf("status worker did not keep probing during failure: reads=%d", reads.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	stable := snapshot()
	stableObserved := *stable.Components.WAHA.ObservedAt
	stableChannel := readChannel()
	if stable.Components.WAHA.Status != "ok" || stableChannel.Status != "active" {
		t.Fatalf("baseline before staleness = waha %+v channel %+v", stable.Components.WAHA, stableChannel)
	}

	aged := waitFor("probe failure aging stale", staleAfter+2*time.Second, func(got monitoring.Snapshot) bool {
		waha := got.Components.WAHA
		return waha.Status == "stale" && waha.SessionStatus == "connected" &&
			waha.ObservedAt != nil && waha.ErrorCode == nil
	})
	if !aged.Components.WAHA.ObservedAt.Equal(stableObserved) {
		t.Fatalf("failed probe changed observation: before=%s after=%s",
			stableObserved, aged.Components.WAHA.ObservedAt)
	}
	agedChannel := readChannel()
	if agedChannel.Status != stableChannel.Status || !agedChannel.UpdatedAt.Equal(stableChannel.UpdatedAt) {
		t.Fatalf("failed probe changed channel row: before=%+v after=%+v", stableChannel, agedChannel)
	}
}
