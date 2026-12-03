package whatsapp

import (
	"context"
	"encoding/json"
	"time"
)

// Adapter isolates business code from provider payloads and SDKs.
type Adapter interface {
	ParseWebhook(payload []byte, headers map[string]string) (InboundEvent, error)
	SendText(ctx context.Context, request SendTextRequest) (SendResult, error)
	GetConnectionStatus(ctx context.Context) (ConnectionStatus, error)
}

type InboundEvent struct {
	Provider          string          `json:"provider"`
	ProviderEventID   string          `json:"provider_event_id"`
	ProviderMessageID string          `json:"provider_message_id"`
	Sender            string          `json:"sender"`
	Recipient         string          `json:"recipient"`
	MessageType       string          `json:"message_type"`
	Text              string          `json:"text,omitempty"`
	MediaReference    string          `json:"media_reference,omitempty"`
	OccurredAt        time.Time       `json:"occurred_at"`
	RawReference      json.RawMessage `json:"raw_reference,omitempty"`
}

type SendTextRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
	Recipient      string `json:"recipient"`
	Text           string `json:"text"`
}

type SendResult struct {
	ProviderMessageID string `json:"provider_message_id"`
	Status            string `json:"status"`
}

type ConnectionStatus struct {
	Connected bool   `json:"connected"`
	State     string `json:"state"`
}
