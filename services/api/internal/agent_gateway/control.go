package agent_gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const ControlVersion = "1"

type ControlStatus string

const (
	ControlAccepted    ControlStatus = "accepted"
	ControlRunning     ControlStatus = "running"
	ControlCancelling  ControlStatus = "cancelling"
	ControlCompleted   ControlStatus = "completed"
	ControlFailed      ControlStatus = "failed"
	ControlCancelled   ControlStatus = "cancelled"
	ControlTimedOut    ControlStatus = "timed_out"
	ControlInterrupted ControlStatus = "interrupted"
)

type ControlSnapshot struct {
	ControlVersion  string         `json:"control_version"`
	RequestID       string         `json:"request_id"`
	RunID           string         `json:"run_id"`
	SessionID       string         `json:"session_id"`
	Status          ControlStatus  `json:"status"`
	CancelRequested bool           `json:"cancel_requested"`
	UpdatedAt       time.Time      `json:"updated_at"`
	TerminalResult  *ControlResult `json:"terminal_result"`
}

type ControlResult struct {
	Content   string     `json:"content"`
	Evidence  []Evidence `json:"evidence"`
	Usage     *Usage     `json:"usage"`
	ErrorCode *string    `json:"error_code"`
}

type ControlError struct {
	StatusCode int
	Code       string
	Message    string
	RequestID  string
}

func (e *ControlError) Error() string {
	return fmt.Sprintf("agent control returned %d (%s): %s", e.StatusCode, e.Code, e.Message)
}

func (c *Client) Status(ctx context.Context, requestID string) (ControlSnapshot, error) {
	return c.control(ctx, http.MethodGet, requestID, false)
}

func (c *Client) Cancel(ctx context.Context, requestID string) (ControlSnapshot, error) {
	return c.control(ctx, http.MethodPost, requestID, true)
}

func (c *Client) control(ctx context.Context, method, requestID string, cancel bool) (ControlSnapshot, error) {
	if strings.TrimSpace(requestID) == "" {
		return ControlSnapshot{}, errors.New("request_id is required")
	}
	endpoint := strings.TrimRight(c.baseURL.Path, "/") + "/internal/v1/runs/" + requestID
	if cancel {
		endpoint += "/cancel"
	}
	resolved := c.baseURL.ResolveReference(&url.URL{Path: endpoint})
	req, err := http.NewRequestWithContext(ctx, method, resolved.String(), nil)
	if err != nil {
		return ControlSnapshot{}, fmt.Errorf("create agent control request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.serviceToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Request-ID", requestID)
	if cancel {
		req.Header.Set("Idempotency-Key", requestID)
	}
	response, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return ControlSnapshot{}, err
		}
		return ControlSnapshot{}, fmt.Errorf("%w: control request: %v", ErrRuntimeUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return ControlSnapshot{}, decodeControlError(response, requestID)
	}
	var snapshot ControlSnapshot
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxSSELineBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ControlSnapshot{}, fmt.Errorf("%w: decode control snapshot: %v", ErrInvalidEvent, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return ControlSnapshot{}, fmt.Errorf("%w: control snapshot contains trailing data", ErrInvalidEvent)
	}
	if err := snapshot.Validate(requestID); err != nil {
		return ControlSnapshot{}, err
	}
	return snapshot, nil
}

func (s ControlSnapshot) Validate(requestID string) error {
	if len(requestID) < 1 || len(requestID) > 128 || strings.TrimSpace(requestID) != requestID {
		return fmt.Errorf("%w: request_id violates the control contract", ErrInvalidEvent)
	}
	if s.ControlVersion != ControlVersion || s.RequestID != requestID {
		return fmt.Errorf("%w: control identity mismatch", ErrInvalidEvent)
	}
	if !s.Status.Valid() || s.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: control status or timestamp is invalid", ErrInvalidEvent)
	}
	if s.RunID == "" || len(s.RunID) > 255 || len(s.SessionID) > 255 {
		return fmt.Errorf("%w: control identifiers exceed contract limits", ErrInvalidEvent)
	}
	if s.Status.Terminal() && s.TerminalResult == nil {
		return fmt.Errorf("%w: terminal control status requires terminal_result", ErrInvalidEvent)
	}
	if !s.Status.Terminal() && s.TerminalResult != nil {
		return fmt.Errorf("%w: active control status cannot contain terminal_result", ErrInvalidEvent)
	}
	if s.TerminalResult != nil {
		if err := s.TerminalResult.validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidEvent, err)
		}
	}
	return nil
}

func (r ControlResult) validate() error {
	if utf8.RuneCountInString(r.Content) > 200000 {
		return errors.New("terminal content exceeds 200000 characters")
	}
	if r.ErrorCode != nil && (*r.ErrorCode == "" || len(*r.ErrorCode) > 80) {
		return errors.New("terminal error_code must contain 1 to 80 bytes")
	}
	for _, evidence := range r.Evidence {
		if evidence.SourceID == "" || len(evidence.SourceID) > 256 || len(evidence.DocumentTitle) > 256 || len(evidence.Reference) > 256 {
			return errors.New("terminal evidence metadata exceeds contract limits")
		}
	}
	if r.Usage != nil && (r.Usage.InputTokens < 0 || r.Usage.OutputTokens < 0) {
		return errors.New("terminal usage token counts must not be negative")
	}
	return nil
}

func (s ControlStatus) Valid() bool {
	switch s {
	case ControlAccepted, ControlRunning, ControlCancelling, ControlCompleted, ControlFailed, ControlCancelled, ControlTimedOut, ControlInterrupted:
		return true
	default:
		return false
	}
}

func (s ControlStatus) Terminal() bool {
	switch s {
	case ControlCompleted, ControlFailed, ControlCancelled, ControlTimedOut, ControlInterrupted:
		return true
	default:
		return false
	}
}

func decodeControlError(response *http.Response, requestID string) error {
	var payload struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(response.Body, 64*1024)).Decode(&payload)
	if payload.Error.Code == "" {
		payload.Error.Code = "RUNTIME_ERROR"
	}
	if payload.Error.Message == "" {
		payload.Error.Message = http.StatusText(response.StatusCode)
	}
	if payload.Error.RequestID == "" || payload.Error.RequestID != requestID {
		return fmt.Errorf("%w: control error request_id mismatch", ErrInvalidEvent)
	}
	return &ControlError{
		StatusCode: response.StatusCode, Code: payload.Error.Code,
		Message: payload.Error.Message, RequestID: payload.Error.RequestID,
	}
}
