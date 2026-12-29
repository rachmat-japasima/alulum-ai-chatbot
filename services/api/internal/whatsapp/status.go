package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

const (
	DefaultStatusInterval    = 30 * time.Second
	maxSessionStatusBodySize = 64 * 1024

	wahaSessionStatusRequestFailed   = "WAHA_SESSION_STATUS_REQUEST_FAILED"
	wahaSessionStatusTimeout         = "WAHA_SESSION_STATUS_TIMEOUT"
	wahaSessionStatusResponseInvalid = "WAHA_SESSION_STATUS_RESPONSE_INVALID"
	wahaSessionStatusTooLarge        = "WAHA_SESSION_STATUS_RESPONSE_TOO_LARGE"
	wahaSessionStatusSessionMismatch = "WAHA_SESSION_STATUS_SESSION_MISMATCH"
)

type sessionStatusError struct {
	code       string
	statusCode int
	err        error
}

func (e *sessionStatusError) Error() string {
	if e.statusCode != 0 {
		return fmt.Sprintf("waha session status returned HTTP %d", e.statusCode)
	}
	return "waha session status failed: " + e.code
}

func (e *sessionStatusError) Unwrap() error { return e.err }

// GetConnectionStatus performs one authenticated, bounded read-only probe of
// the configured WAHA session. Errors carry only stable codes or HTTP status,
// never the API key, session path, transport URL, or provider response body.
func (c *WAHAClient) GetConnectionStatus(ctx context.Context) (ConnectionStatus, error) {
	endpoint := *c.baseURL
	basePath := strings.TrimRight(c.baseURL.Path, "/")
	endpoint.Path = basePath + "/api/sessions/" + c.session
	endpoint.RawPath = basePath + "/api/sessions/" + url.PathEscape(c.session)
	endpoint.RawQuery = ""
	endpoint.Fragment = ""
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return ConnectionStatus{}, &sessionStatusError{code: wahaSessionStatusRequestFailed}
	}
	request.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		request.Header.Set("X-Api-Key", c.apiKey)
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		code := wahaSessionStatusRequestFailed
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
			code = wahaSessionStatusTimeout
		}
		return ConnectionStatus{}, &sessionStatusError{code: code, err: err}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return ConnectionStatus{}, &sessionStatusError{statusCode: response.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSessionStatusBodySize+1))
	if err != nil {
		return ConnectionStatus{}, &sessionStatusError{code: wahaSessionStatusResponseInvalid}
	}
	if len(body) > maxSessionStatusBodySize {
		return ConnectionStatus{}, &sessionStatusError{code: wahaSessionStatusTooLarge}
	}
	var decoded struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return ConnectionStatus{}, &sessionStatusError{code: wahaSessionStatusResponseInvalid}
	}
	if strings.TrimSpace(decoded.Name) == "" || strings.TrimSpace(decoded.Status) == "" {
		return ConnectionStatus{}, &sessionStatusError{code: wahaSessionStatusResponseInvalid}
	}
	if decoded.Name != c.session {
		return ConnectionStatus{}, &sessionStatusError{code: wahaSessionStatusSessionMismatch}
	}
	return ConnectionStatus{Connected: decoded.Status == "WORKING", State: decoded.Status}, nil
}

func channelStatusForSessionState(state string) string {
	if state == "WORKING" {
		return "active"
	}
	return "disconnected"
}

// SessionStatusProbe is the read-only WAHA session status source used by the
// status heartbeat worker.
type SessionStatusProbe interface {
	GetConnectionStatus(context.Context) (ConnectionStatus, error)
}

type StatusWorkerConfig struct {
	Owner    string
	Interval time.Duration
	Logger   *slog.Logger
	Metrics  *observability.WorkerTracker
}

type StatusWorker struct {
	store  *PostgresStore
	client SessionStatusProbe
	config StatusWorkerConfig
}

func NewStatusWorker(store *PostgresStore, client SessionStatusProbe, config StatusWorkerConfig) (*StatusWorker, error) {
	if store == nil || store.db == nil {
		return nil, errors.New("status store is required")
	}
	if client == nil {
		return nil, errors.New("waha status client is required")
	}
	if strings.TrimSpace(config.Owner) == "" {
		return nil, errors.New("status worker owner is required")
	}
	if config.Interval <= 0 {
		config.Interval = DefaultStatusInterval
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &StatusWorker{store: store, client: client, config: config}, nil
}

func (w *StatusWorker) Run(ctx context.Context) {
	w.config.Metrics.Start()
	ticker := time.NewTicker(w.config.Interval)
	defer ticker.Stop()
	for {
		observed, err := w.ProbeOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		items := 0
		if observed {
			items = 1
		}
		w.config.Metrics.Record(items, err)
		if err != nil {
			w.config.Logger.ErrorContext(ctx, "whatsapp_status_probe_failed", "owner", w.config.Owner, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ProbeOnce reads WAHA session state and persists the observation only on a
// successful probe. Transport, HTTP, malformed, or missing-session failures
// leave channels.status and updated_at untouched so real outages age stale.
func (w *StatusWorker) ProbeOnce(ctx context.Context) (bool, error) {
	status, err := w.client.GetConnectionStatus(ctx)
	if err != nil {
		return false, err
	}
	if err := w.store.recordWAHAStatus(ctx, channelStatusForSessionState(status.State)); err != nil {
		return false, err
	}
	return true, nil
}

func (s *PostgresStore) recordWAHAStatus(ctx context.Context, status string) error {
	result := s.db.WithContext(ctx).Exec(`
		UPDATE channels SET status = ?
		WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'`,
		status)
	if result.Error != nil {
		return fmt.Errorf("update whatsapp channel status: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return errors.New("whatsapp waha channel is not configured")
	}
	return nil
}
