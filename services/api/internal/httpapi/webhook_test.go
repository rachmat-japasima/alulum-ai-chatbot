package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/whatsapp"
)

type fakeWhatsAppIngestor struct {
	calls    int
	raw      []byte
	event    whatsapp.Webhook
	result   whatsapp.WebhookResult
	err      error
	onIngest func()
}

func (f *fakeWhatsAppIngestor) Ingest(_ context.Context, raw []byte, event whatsapp.Webhook) (whatsapp.WebhookResult, error) {
	f.calls++
	f.raw = append([]byte(nil), raw...)
	f.event = event
	if f.onIngest != nil {
		f.onIngest()
	}
	return f.result, f.err
}

func TestWhatsAppWebhookPublicIngressContract(t *testing.T) {
	secret := "webhook-secret"
	validBody := `{"id":"event-1","event":"message","session":"default","payload":{"id":"msg-1","from":"628111@c.us","to":"628222@c.us","timestamp":1790000000,"fromMe":false,"body":"Halo"}}`

	routerWith := func(ingestor whatsapp.Ingestor, secretValue string) http.Handler {
		return NewRouter(Dependencies{
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
			WhatsAppWebhook: ingestor, WAHAWebhookSecret: secretValue, WAHASession: "default",
		})
	}
	signedRequest := func(body string) *http.Request {
		request := httptest.NewRequest(http.MethodPost, "/webhooks/whatsapp", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json; charset=utf-8")
		request.Header.Set("X-Webhook-Hmac", whatsapp.SignWebhook(secret, []byte(body)))
		request.Header.Set("X-Webhook-Hmac-Algorithm", " sha512 ")
		return request
	}
	errorCode := func(t *testing.T, recorder *httptest.ResponseRecorder) string {
		t.Helper()
		var envelope struct {
			Error struct {
				Code      string `json:"code"`
				RequestID string `json:"request_id"`
			} `json:"error"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode error envelope: %v body=%s", err, recorder.Body.String())
		}
		if envelope.Error.RequestID == "" {
			t.Fatal("missing request id in error envelope")
		}
		return envelope.Error.Code
	}

	t.Run("not configured", func(t *testing.T) {
		ingestor := &fakeWhatsAppIngestor{result: whatsapp.WebhookResult{Status: "accepted"}}
		recorder := httptest.NewRecorder()
		routerWith(ingestor, "").ServeHTTP(recorder, signedRequest(validBody))
		if recorder.Code != http.StatusServiceUnavailable || errorCode(t, recorder) != "WAHA_NOT_CONFIGURED" || ingestor.calls != 0 {
			t.Fatalf("status=%d body=%s calls=%d", recorder.Code, recorder.Body.String(), ingestor.calls)
		}
	})

	t.Run("unsupported media type", func(t *testing.T) {
		ingestor := &fakeWhatsAppIngestor{}
		request := signedRequest(validBody)
		request.Header.Set("Content-Type", "text/plain")
		recorder := httptest.NewRecorder()
		routerWith(ingestor, secret).ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnsupportedMediaType || errorCode(t, recorder) != "UNSUPPORTED_MEDIA_TYPE" || ingestor.calls != 0 {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("invalid signature headers", func(t *testing.T) {
		cases := map[string]func(*http.Request){
			"missing signature": func(r *http.Request) { r.Header.Del("X-Webhook-Hmac") },
			"wrong signature":   func(r *http.Request) { r.Header.Set("X-Webhook-Hmac", strings.Repeat("a", 128)) },
			"non hex signature": func(r *http.Request) { r.Header.Set("X-Webhook-Hmac", strings.Repeat("z", 128)) },
			"wrong length":      func(r *http.Request) { r.Header.Set("X-Webhook-Hmac", "abcd") },
			"missing algorithm": func(r *http.Request) { r.Header.Del("X-Webhook-Hmac-Algorithm") },
			"wrong algorithm":   func(r *http.Request) { r.Header.Set("X-Webhook-Hmac-Algorithm", "sha256") },
			"different body": func(r *http.Request) {
				r.Header.Set("X-Webhook-Hmac", whatsapp.SignWebhook(secret, []byte(validBody+" ")))
			},
		}
		for name, mutate := range cases {
			t.Run(name, func(t *testing.T) {
				ingestor := &fakeWhatsAppIngestor{}
				request := signedRequest(validBody)
				mutate(request)
				recorder := httptest.NewRecorder()
				routerWith(ingestor, secret).ServeHTTP(recorder, request)
				if recorder.Code != http.StatusUnauthorized || errorCode(t, recorder) != "WEBHOOK_SIGNATURE_INVALID" || ingestor.calls != 0 {
					t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
				}
			})
		}
	})

	t.Run("signature checked before parse", func(t *testing.T) {
		ingestor := &fakeWhatsAppIngestor{}
		request := httptest.NewRequest(http.MethodPost, "/webhooks/whatsapp", strings.NewReader("{"))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Webhook-Hmac", "deadbeef")
		request.Header.Set("X-Webhook-Hmac-Algorithm", "sha512")
		recorder := httptest.NewRecorder()
		routerWith(ingestor, secret).ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized || errorCode(t, recorder) != "WEBHOOK_SIGNATURE_INVALID" || ingestor.calls != 0 {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("malformed request body", func(t *testing.T) {
		cases := map[string]string{
			"empty":         "",
			"whitespace":    "   ",
			"truncated":     "{",
			"array":         "[]",
			"null":          "null",
			"string":        `"x"`,
			"trailing data": validBody + ` {}`,
			"invalid utf8":  "{\"id\":\"\xff\"}",
		}
		for name, body := range cases {
			t.Run(name, func(t *testing.T) {
				ingestor := &fakeWhatsAppIngestor{}
				recorder := httptest.NewRecorder()
				routerWith(ingestor, secret).ServeHTTP(recorder, signedRequest(body))
				if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_REQUEST" || ingestor.calls != 0 {
					t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
				}
			})
		}
	})

	t.Run("valid WAHA inbound with null recipient", func(t *testing.T) {
		nullToBody := `{"id":"event-null-to","event":"message","session":"default","payload":{"id":"msg-null-to","from":"synthetic-sender@c.us","to":null,"timestamp":1790000000,"fromMe":false,"body":"Halo","type":"chat","hasMedia":false,"ack":3,"ackName":"READ"}}`
		ingestor := &fakeWhatsAppIngestor{result: whatsapp.WebhookResult{Status: "accepted"}}
		recorder := httptest.NewRecorder()
		routerWith(ingestor, secret).ServeHTTP(recorder, signedRequest(nullToBody))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		if ingestor.calls != 1 || ingestor.event.Message == nil ||
			ingestor.event.Message.From != "synthetic-sender@c.us" || ingestor.event.Message.To != "" ||
			string(ingestor.raw) != nullToBody {
			t.Fatalf("ingestor got calls=%d raw=%q event=%+v", ingestor.calls, ingestor.raw, ingestor.event)
		}
	})

	t.Run("invalid envelope payload", func(t *testing.T) {
		cases := map[string]string{
			"missing id":        `{"event":"message","session":"default","payload":{}}`,
			"empty session":     `{"id":"e","event":"message","session":"","payload":{}}`,
			"session mismatch":  `{"id":"e","event":"message","session":"other","payload":{}}`,
			"payload not obj":   `{"id":"e","event":"message","session":"default","payload":[]}`,
			"message missing":   `{"id":"e","event":"message","session":"default","payload":{}}`,
			"message bad time":  `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","to":"b","timestamp":0,"fromMe":false,"body":"x"}}`,
			"message no to":     `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","timestamp":1,"fromMe":false,"body":"x"}}`,
			"message empty to":  `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","to":"","timestamp":1,"fromMe":false,"body":"x"}}`,
			"message bad to":    `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","to":1,"timestamp":1,"fromMe":false,"body":"x"}}`,
			"ack missing name":  `{"id":"e","event":"message.ack","session":"default","payload":{"id":"m","ack":1}}`,
			"session no status": `{"id":"e","event":"session.status","session":"default","payload":{}}`,
		}
		for name, body := range cases {
			t.Run(name, func(t *testing.T) {
				ingestor := &fakeWhatsAppIngestor{}
				recorder := httptest.NewRecorder()
				routerWith(ingestor, secret).ServeHTTP(recorder, signedRequest(body))
				if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_PAYLOAD" || ingestor.calls != 0 {
					t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
				}
			})
		}
	})

	t.Run("request too large", func(t *testing.T) {
		ingestor := &fakeWhatsAppIngestor{}
		body := strings.Repeat("a", (1<<20)+1)
		request := signedRequest(body)
		recorder := httptest.NewRecorder()
		routerWith(ingestor, secret).ServeHTTP(recorder, request)
		if recorder.Code != http.StatusRequestEntityTooLarge || errorCode(t, recorder) != "REQUEST_TOO_LARGE" || ingestor.calls != 0 {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("valid accepted uses shared envelope", func(t *testing.T) {
		ingestor := &fakeWhatsAppIngestor{result: whatsapp.WebhookResult{Status: "accepted"}}
		recorder := httptest.NewRecorder()
		routerWith(ingestor, secret).ServeHTTP(recorder, signedRequest(validBody))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		var response struct {
			Data whatsapp.WebhookResult `json:"data"`
			Meta struct {
				RequestID string `json:"request_id"`
				TraceID   string `json:"trace_id"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Data.Status != "accepted" || response.Meta.RequestID == "" || response.Meta.TraceID == "" {
			t.Fatalf("unexpected response: %s", recorder.Body.String())
		}
		if ingestor.calls != 1 || string(ingestor.raw) != validBody || ingestor.event.ID != "event-1" || ingestor.event.Message == nil || ingestor.event.Message.Body != "Halo" {
			t.Fatalf("ingestor got calls=%d raw=%q event=%+v", ingestor.calls, ingestor.raw, ingestor.event)
		}
	})

	t.Run("ingest failure does not leak details", func(t *testing.T) {
		ingestor := &fakeWhatsAppIngestor{err: errors.New("database password secret")}
		recorder := httptest.NewRecorder()
		routerWith(ingestor, secret).ServeHTTP(recorder, signedRequest(validBody))
		if recorder.Code != http.StatusInternalServerError || errorCode(t, recorder) != "INTERNAL_ERROR" {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), "secret") {
			t.Fatalf("internal error leaked: %s", recorder.Body.String())
		}
	})
}
