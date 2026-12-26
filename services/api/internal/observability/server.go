package observability

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

// MetricsServer is the optional private listener for worker metrics. It is
// started only by long-running worker commands, never by healthcheck, and is
// bound to METRICS_ADDR; Compose must not publish that port on the host.
type MetricsServer struct {
	server   *http.Server
	listener net.Listener
}

func NewMetricsHandler(gather func() []Sample) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/metrics", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		var samples []Sample
		if gather != nil {
			samples = gather()
		}
		w.WriteHeader(http.StatusOK)
		_ = WriteExposition(w, samples)
	})
	return mux
}

// StartMetricsServer returns (nil, nil) when addr is empty, keeping metrics
// disabled by default. A non-empty address binds synchronously so a bad or
// occupied address fails worker startup instead of disappearing silently.
func StartMetricsServer(addr string, gather func() []Sample, logger *slog.Logger) (*MetricsServer, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil, nil
	}
	if gather == nil {
		return nil, errors.New("metrics gatherer is required")
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	server := &http.Server{
		Handler:           NewMetricsHandler(gather),
		ReadHeaderTimeout: 5 * time.Second,
	}
	result := &MetricsServer{server: server, listener: listener}
	go func() {
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) && logger != nil {
			logger.Error("metrics_server_failed")
		}
	}()
	return result, nil
}

func (s *MetricsServer) Addr() string {
	if s == nil || s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

func (s *MetricsServer) Shutdown(ctx context.Context) error {
	if s == nil || s.server == nil {
		return nil
	}
	return s.server.Shutdown(ctx)
}

// ShutdownMetricsServer gives the private listener a bounded graceful stop.
// It is nil-safe so commands can defer it unconditionally.
func ShutdownMetricsServer(server *MetricsServer, logger *slog.Logger) {
	if server == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		if logger != nil {
			logger.Error("metrics_server_shutdown_failed")
		}
	}
}
