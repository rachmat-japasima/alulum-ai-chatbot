package whatsapp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	ProviderWAHA            = "waha"
	EventMessage            = "message"
	EventMessageAck         = "message.ack"
	EventSessionStatus      = "session.status"
	MaxProviderMessageRunes = 20000
	maxProviderIDLen        = 255
	maxAddressLen           = 320
	maxSessionLen           = 128
	DefaultSession          = "default"
)

type Webhook struct {
	ID            string
	Event         string
	Session       string
	Payload       json.RawMessage
	Message       *MessagePayload
	Ack           *AckPayload
	SessionStatus *SessionStatusPayload
}

type MessagePayload struct {
	ID        string
	From      string
	To        string
	Timestamp time.Time
	FromMe    bool
	Body      string
	Type      string
	HasMedia  bool
}

type AckPayload struct {
	ID      string
	Ack     int
	AckName string
}

type SessionStatusPayload struct {
	Status string
}

// ParseWebhook validates a single WAHA webhook object against the strict
// envelope contract. Malformed/non-object JSON maps to ErrInvalidRequest;
// envelope or payload field violations map to ErrInvalidPayload.
func ParseWebhook(raw []byte, expectedSession string) (Webhook, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Webhook{}, fmt.Errorf("%w: body must not be empty", ErrInvalidRequest)
	}
	if trimmed[0] != '{' || !utf8.Valid(trimmed) {
		return Webhook{}, fmt.Errorf("%w: body must be a JSON object", ErrInvalidRequest)
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var top map[string]json.RawMessage
	if err := decoder.Decode(&top); err != nil || top == nil {
		return Webhook{}, fmt.Errorf("%w: body must be a valid JSON object", ErrInvalidRequest)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return Webhook{}, fmt.Errorf("%w: body must contain exactly one JSON object", ErrInvalidRequest)
	}

	id, err := requiredString(top, "id", maxProviderIDLen)
	if err != nil {
		return Webhook{}, err
	}
	event, err := requiredString(top, "event", 120)
	if err != nil {
		return Webhook{}, err
	}
	session, err := requiredString(top, "session", maxSessionLen)
	if err != nil {
		return Webhook{}, err
	}
	if expectedSession == "" {
		expectedSession = DefaultSession
	}
	if session != expectedSession {
		return Webhook{}, fmt.Errorf("%w: session does not match the configured WAHA session", ErrInvalidPayload)
	}
	payloadRaw, ok := top["payload"]
	if !ok || len(bytes.TrimSpace(payloadRaw)) == 0 {
		return Webhook{}, fmt.Errorf("%w: payload is required", ErrInvalidPayload)
	}
	payloadTrimmed := bytes.TrimSpace(payloadRaw)
	if payloadTrimmed[0] != '{' {
		return Webhook{}, fmt.Errorf("%w: payload must be an object", ErrInvalidPayload)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(payloadRaw, &payload); err != nil || payload == nil {
		return Webhook{}, fmt.Errorf("%w: payload must be an object", ErrInvalidPayload)
	}
	webhook := Webhook{ID: id, Event: event, Session: session, Payload: append(json.RawMessage(nil), payloadRaw...)}

	switch event {
	case EventMessage:
		message, err := parseMessage(payload)
		if err != nil {
			return Webhook{}, err
		}
		webhook.Message = &message
	case EventMessageAck:
		ack, err := parseAck(payload)
		if err != nil {
			return Webhook{}, err
		}
		webhook.Ack = &ack
	case EventSessionStatus:
		status, err := requiredString(payload, "status", 40)
		if err != nil {
			return Webhook{}, err
		}
		webhook.SessionStatus = &SessionStatusPayload{Status: status}
	default:
		// Unknown event types are still a valid envelope; persistence records
		// them as ignored with a stable error code.
	}
	return webhook, nil
}

func parseMessage(payload map[string]json.RawMessage) (MessagePayload, error) {
	id, err := requiredString(payload, "id", maxProviderIDLen)
	if err != nil {
		return MessagePayload{}, err
	}
	from, err := requiredString(payload, "from", maxAddressLen)
	if err != nil {
		return MessagePayload{}, err
	}
	// WAHA GOWS inbound messages can carry an explicit null recipient even
	// though "to" is otherwise required and must be a non-empty string.
	to, err := requiredNullableString(payload, "to", maxAddressLen)
	if err != nil {
		return MessagePayload{}, err
	}
	timestampRaw, ok := payload["timestamp"]
	if !ok {
		return MessagePayload{}, fmt.Errorf("%w: payload.timestamp is required", ErrInvalidPayload)
	}
	timestampNumber, err := parseJSONNumber(timestampRaw)
	if err != nil {
		return MessagePayload{}, fmt.Errorf("%w: payload.timestamp must be a number", ErrInvalidPayload)
	}
	timestamp, err := parseProviderTimestamp(timestampNumber)
	if err != nil {
		return MessagePayload{}, err
	}
	fromMeRaw, ok := payload["fromMe"]
	if !ok {
		return MessagePayload{}, fmt.Errorf("%w: payload.fromMe is required", ErrInvalidPayload)
	}
	var fromMe bool
	if err := json.Unmarshal(fromMeRaw, &fromMe); err != nil {
		return MessagePayload{}, fmt.Errorf("%w: payload.fromMe must be a boolean", ErrInvalidPayload)
	}
	bodyRaw, ok := payload["body"]
	if !ok {
		return MessagePayload{}, fmt.Errorf("%w: payload.body is required", ErrInvalidPayload)
	}
	var body string
	if err := json.Unmarshal(bodyRaw, &body); err != nil {
		return MessagePayload{}, fmt.Errorf("%w: payload.body must be a string", ErrInvalidPayload)
	}
	message := MessagePayload{ID: id, From: from, To: to, Timestamp: timestamp, FromMe: fromMe, Body: body}
	if raw, ok := payload["type"]; ok {
		if err := json.Unmarshal(raw, &message.Type); err != nil {
			return MessagePayload{}, fmt.Errorf("%w: payload.type must be a string", ErrInvalidPayload)
		}
	}
	if raw, ok := payload["hasMedia"]; ok {
		if err := json.Unmarshal(raw, &message.HasMedia); err != nil {
			return MessagePayload{}, fmt.Errorf("%w: payload.hasMedia must be a boolean", ErrInvalidPayload)
		}
	}
	return message, nil
}

func parseAck(payload map[string]json.RawMessage) (AckPayload, error) {
	id, err := requiredString(payload, "id", maxProviderIDLen)
	if err != nil {
		return AckPayload{}, err
	}
	ackRaw, ok := payload["ack"]
	if !ok {
		return AckPayload{}, fmt.Errorf("%w: payload.ack is required", ErrInvalidPayload)
	}
	ackNumber, err := parseJSONNumber(ackRaw)
	if err != nil {
		return AckPayload{}, fmt.Errorf("%w: payload.ack must be an integer", ErrInvalidPayload)
	}
	ack, err := ackNumber.Int64()
	if err != nil {
		return AckPayload{}, fmt.Errorf("%w: payload.ack must be an integer", ErrInvalidPayload)
	}
	ackName, err := requiredString(payload, "ackName", 40)
	if err != nil {
		return AckPayload{}, err
	}
	return AckPayload{ID: id, Ack: int(ack), AckName: ackName}, nil
}

func requiredString(object map[string]json.RawMessage, key string, maxLen int) (string, error) {
	raw, ok := object[key]
	if !ok {
		return "", fmt.Errorf("%w: %s is required", ErrInvalidPayload, key)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("%w: %s must be a string", ErrInvalidPayload, key)
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%w: %s must not be empty", ErrInvalidPayload, key)
	}
	if len(value) > maxLen {
		return "", fmt.Errorf("%w: %s exceeds the maximum length", ErrInvalidPayload, key)
	}
	return value, nil
}

// requiredNullableString accepts an explicit JSON null as an empty value while
// keeping key presence, non-empty strings, types, and length limits strict.
func requiredNullableString(object map[string]json.RawMessage, key string, maxLen int) (string, error) {
	raw, ok := object[key]
	if !ok {
		return "", fmt.Errorf("%w: %s is required", ErrInvalidPayload, key)
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("%w: %s must be a string or null", ErrInvalidPayload, key)
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%w: %s must not be empty", ErrInvalidPayload, key)
	}
	if len(value) > maxLen {
		return "", fmt.Errorf("%w: %s exceeds the maximum length", ErrInvalidPayload, key)
	}
	return value, nil
}

func parseJSONNumber(raw json.RawMessage) (json.Number, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return "", fmt.Errorf("not a JSON number")
	}
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return "", err
	}
	return number, nil
}

func parseProviderTimestamp(number json.Number) (time.Time, error) {
	raw := number.String()
	var value int64
	if parsed, err := number.Int64(); err == nil {
		value = parsed
	} else {
		asFloat, floatErr := number.Float64()
		if floatErr != nil {
			return time.Time{}, fmt.Errorf("%w: payload.timestamp must be a valid timestamp", ErrInvalidPayload)
		}
		value = int64(asFloat)
	}
	if value <= 0 {
		return time.Time{}, fmt.Errorf("%w: payload.timestamp must be positive", ErrInvalidPayload)
	}
	// WAHA commonly emits epoch seconds; accept epoch milliseconds defensively.
	if value > 1_000_000_000_000 || len(raw) >= 13 {
		return time.UnixMilli(value).UTC(), nil
	}
	return time.Unix(value, 0).UTC(), nil
}

func validMessageRunes(value string) bool {
	return utf8.RuneCountInString(value) <= MaxProviderMessageRunes
}
