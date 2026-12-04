package agent_gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxSSELineBytes covers the worst-case JSON escaping of the 200k-rune agent
// response limit plus the event envelope. The runtime is internal, but its
// response is still treated as bounded input.
const maxSSELineBytes = 2 * 1024 * 1024

var (
	ErrRuntimeUnavailable = errors.New("agent runtime unavailable")
	ErrInvalidEvent       = errors.New("invalid agent runtime event")
	ErrInvalidRequestID   = errors.New("invalid durable run request_id")
)

type RuntimeError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *RuntimeError) Error() string {
	return fmt.Sprintf("agent runtime returned %d (%s): %s", e.StatusCode, e.Code, e.Message)
}

type Client struct {
	baseURL      *url.URL
	serviceToken string
	httpClient   *http.Client
}

func NewClient(rawBaseURL, serviceToken string, timeout time.Duration) (*Client, error) {
	baseURL, err := url.Parse(rawBaseURL)
	if err != nil || baseURL.Host == "" {
		return nil, errors.New("agent runtime URL must be absolute")
	}
	if serviceToken == "" {
		return nil, errors.New("agent runtime service token is required")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &Client{
		baseURL:      baseURL,
		serviceToken: serviceToken,
		httpClient:   &http.Client{Timeout: timeout, Transport: transport},
	}, nil
}

func (c *Client) Stream(ctx context.Context, request ExecutionRequest, receive func(Event) error) error {
	if err := request.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode agent request: %w", err)
	}
	endpoint := c.baseURL.ResolveReference(&url.URL{Path: strings.TrimRight(c.baseURL.Path, "/") + "/internal/v1/runs"})
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create agent request: %w", err)
	}
	httpRequest.Header.Set("Authorization", "Bearer "+c.serviceToken)
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "text/event-stream")
	httpRequest.Header.Set("Idempotency-Key", request.RequestID)

	response, err := c.httpClient.Do(httpRequest)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrRuntimeUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return decodeRuntimeError(response)
	}
	if mediaType := strings.ToLower(strings.Split(response.Header.Get("Content-Type"), ";")[0]); mediaType != "text/event-stream" {
		return fmt.Errorf("%w: expected text/event-stream, got %q", ErrInvalidEvent, mediaType)
	}
	terminal := false
	err = readEvents(response.Body, func(event Event) error {
		if terminal {
			return fmt.Errorf("%w: event received after terminal event", ErrInvalidEvent)
		}
		if isTerminalEvent(event.EventType) {
			terminal = true
		}
		return receive(event)
	})
	if err != nil {
		return err
	}
	if !terminal {
		return fmt.Errorf("%w: stream ended without a terminal event", ErrInvalidEvent)
	}
	return nil
}

func readEvents(reader io.Reader, receive func(Event) error) error {
	lineReader := bufio.NewReaderSize(reader, maxSSELineBytes)
	var dataLines []string
	for {
		rawLine, readErr := lineReader.ReadSlice('\n')
		if errors.Is(readErr, bufio.ErrBufferFull) {
			return fmt.Errorf("%w: read stream: SSE line exceeds %d bytes", ErrRuntimeUnavailable, maxSSELineBytes)
		}
		line := strings.TrimSuffix(string(rawLine), "\n")
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			if err := dispatchEvent(dataLines, receive); err != nil {
				return err
			}
			dataLines = dataLines[:0]
			if readErr == nil {
				continue
			}
		} else if !strings.HasPrefix(line, ":") && strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if errors.Is(readErr, context.Canceled) || errors.Is(readErr, context.DeadlineExceeded) {
				return readErr
			}
			return fmt.Errorf("%w: read stream: %v", ErrRuntimeUnavailable, readErr)
		}
	}
	if err := dispatchEvent(dataLines, receive); err != nil {
		return err
	}
	return nil
}

func dispatchEvent(dataLines []string, receive func(Event) error) error {
	if len(dataLines) == 0 {
		return nil
	}
	var event Event
	decoder := json.NewDecoder(strings.NewReader(strings.Join(dataLines, "\n")))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&event); err != nil {
		return fmt.Errorf("%w: decode JSON: %v", ErrInvalidEvent, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: event contains trailing JSON data", ErrInvalidEvent)
	}
	if event.ContractVersion != ContractVersion || event.RunID == "" || !validEventType(event.EventType) || !validEventStatus(event.Status) || event.Timestamp.IsZero() {
		return fmt.Errorf("%w: required event fields are missing or unsupported", ErrInvalidEvent)
	}
	if event.EventType == "message.delta" && event.ContentDelta == "" {
		return fmt.Errorf("%w: message.delta requires content_delta", ErrInvalidEvent)
	}
	if (event.EventType == "tool.started" || event.EventType == "tool.completed") && event.ToolName == "" {
		return fmt.Errorf("%w: tool events require tool_name", ErrInvalidEvent)
	}
	if (event.EventType == "run.failed" || event.EventType == "run.cancelled") && event.ErrorCode == "" {
		return fmt.Errorf("%w: terminal failure events require error_code", ErrInvalidEvent)
	}
	if len(event.RunID) > 255 || len(event.SessionID) > 255 || len(event.ErrorCode) > 80 {
		return fmt.Errorf("%w: event identifier exceeds contract limits", ErrInvalidEvent)
	}
	return receive(event)
}

func validEventType(eventType string) bool {
	switch eventType {
	case "run.started", "agent.started", "agent.status", "tool.started", "tool.completed", "message.delta", "message.completed", "run.completed", "run.failed", "run.cancelled":
		return true
	default:
		return false
	}
}

func isTerminalEvent(eventType string) bool {
	return eventType == "run.completed" || eventType == "run.failed" || eventType == "run.cancelled"
}

func validEventStatus(status string) bool {
	switch status {
	case "pending", "running", "streaming", "completed", "failed", "cancelled", "timed_out":
		return true
	default:
		return false
	}
}

func decodeRuntimeError(response *http.Response) error {
	var payload struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64*1024)).Decode(&payload); err != nil {
		return &RuntimeError{StatusCode: response.StatusCode, Code: "RUNTIME_ERROR", Message: http.StatusText(response.StatusCode)}
	}
	if payload.Error.Code == "" {
		payload.Error.Code = "RUNTIME_ERROR"
	}
	if payload.Error.Message == "" {
		payload.Error.Message = http.StatusText(response.StatusCode)
	}
	return &RuntimeError{StatusCode: response.StatusCode, Code: payload.Error.Code, Message: payload.Error.Message}
}
