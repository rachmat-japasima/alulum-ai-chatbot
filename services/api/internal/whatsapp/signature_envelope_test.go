package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestVerifyWebhookSignatureRawBodyAndAlgorithm(t *testing.T) {
	secret := "s3cret"
	body := []byte(`{"id":"evt","event":"message"}`)
	signature := SignWebhook(secret, body)
	if err := VerifyWebhookSignature(secret, body, signature, "sha512"); err != nil {
		t.Fatal(err)
	}
	if err := VerifyWebhookSignature(secret, body, signature, "  SHA512  "); err != nil {
		t.Fatal(err)
	}
	if err := VerifyWebhookSignature(secret, body, " "+signature+" ", "sha512"); err != nil {
		t.Fatal(err)
	}

	for name, check := range map[string]func() error{
		"unconfigured":      func() error { return VerifyWebhookSignature("", body, signature, "sha512") },
		"algorithm missing": func() error { return VerifyWebhookSignature(secret, body, signature, "") },
		"algorithm wrong":   func() error { return VerifyWebhookSignature(secret, body, signature, "sha256") },
		"body changed":      func() error { return VerifyWebhookSignature(secret, append(body, ' '), signature, "sha512") },
		"secret wrong":      func() error { return VerifyWebhookSignature("other", body, signature, "sha512") },
		"signature missing": func() error { return VerifyWebhookSignature(secret, body, "", "sha512") },
		"signature short":   func() error { return VerifyWebhookSignature(secret, body, "abcd", "sha512") },
		"signature nonhex":  func() error { return VerifyWebhookSignature(secret, body, strings.Repeat("z", 128), "sha512") },
	} {
		t.Run(name, func(t *testing.T) {
			err := check()
			if err == nil {
				t.Fatal("expected signature rejection")
			}
			if name == "unconfigured" {
				if !errors.Is(err, ErrNotConfigured) {
					t.Fatalf("got %v, want ErrNotConfigured", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidSignature) {
				t.Fatalf("got %v, want ErrInvalidSignature", err)
			}
		})
	}
}

func TestParseWebhookAcceptsWAHAInboundNullRecipient(t *testing.T) {
	raw := `{"id":"evt-null-to","event":"message","session":"default","payload":{"id":"msg-null-to","from":"synthetic-sender@c.us","to":null,"timestamp":1790000000,"fromMe":false,"body":"Halo","type":"chat","hasMedia":false,"ack":3,"ackName":"READ"}}`
	webhook, err := ParseWebhook([]byte(raw), "default")
	if err != nil {
		t.Fatalf("parse WAHA inbound with to:null: %v", err)
	}
	if webhook.Message == nil {
		t.Fatal("message payload was not parsed")
	}
	message := webhook.Message
	if message.ID != "msg-null-to" || message.From != "synthetic-sender@c.us" || message.To != "" ||
		message.Timestamp.Unix() != 1790000000 || message.FromMe || message.Body != "Halo" ||
		message.Type != "chat" || message.HasMedia {
		t.Fatalf("unexpected parsed message: %+v", message)
	}

	malformed := map[string]string{
		"missing to":  `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"synthetic-sender@c.us","timestamp":1790000000,"fromMe":false,"body":"x"}}`,
		"empty to":    `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"synthetic-sender@c.us","to":"","timestamp":1790000000,"fromMe":false,"body":"x"}}`,
		"blank to":    `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"synthetic-sender@c.us","to":"   ","timestamp":1790000000,"fromMe":false,"body":"x"}}`,
		"numeric to":  `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"synthetic-sender@c.us","to":1,"timestamp":1790000000,"fromMe":false,"body":"x"}}`,
		"boolean to":  `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"synthetic-sender@c.us","to":false,"timestamp":1790000000,"fromMe":false,"body":"x"}}`,
		"array to":    `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"synthetic-sender@c.us","to":[],"timestamp":1790000000,"fromMe":false,"body":"x"}}`,
		"object to":   `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"synthetic-sender@c.us","to":{},"timestamp":1790000000,"fromMe":false,"body":"x"}}`,
		"too long to": `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"synthetic-sender@c.us","to":"` + strings.Repeat("a", maxAddressLen+1) + `","timestamp":1790000000,"fromMe":false,"body":"x"}}`,
	}
	for name, input := range malformed {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseWebhook([]byte(input), "default"); !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("got %v, want ErrInvalidPayload", err)
			}
		})
	}
}

func TestParseWebhookStrictEnvelope(t *testing.T) {
	validMessage := `{"id":"e1","event":"message","session":"default","payload":{"id":"m1","from":"628@c.us","to":"629@c.us","timestamp":1790000000000,"fromMe":false,"body":"Halo","type":"chat","hasMedia":false}}`
	webhook, err := ParseWebhook([]byte(validMessage), "default")
	if err != nil {
		t.Fatal(err)
	}
	if webhook.ID != "e1" || webhook.Event != EventMessage || webhook.Message == nil || webhook.Message.Body != "Halo" ||
		webhook.Message.Timestamp.UnixMilli() != 1790000000000 {
		t.Fatalf("unexpected parsed message: %+v", webhook)
	}

	ack, err := ParseWebhook([]byte(`{"id":"e2","event":"message.ack","session":"default","payload":{"id":"m1","ack":3,"ackName":"DEVICE"}}`), "default")
	if err != nil {
		t.Fatal(err)
	}
	if ack.Ack == nil || ack.Ack.Ack != 3 || ack.Ack.AckName != "DEVICE" {
		t.Fatalf("unexpected parsed ack: %+v", ack)
	}

	status, err := ParseWebhook([]byte(`{"id":"e3","event":"session.status","session":"default","payload":{"status":"WORKING"}}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if status.SessionStatus == nil || status.SessionStatus.Status != "WORKING" {
		t.Fatalf("unexpected parsed session status: %+v", status)
	}

	unknown, err := ParseWebhook([]byte(`{"id":"e4","event":"message.any","session":"default","payload":{"x":1}}`), "default")
	if err != nil {
		t.Fatal(err)
	}
	if unknown.Event != "message.any" || unknown.Message != nil || unknown.Ack != nil || unknown.SessionStatus != nil {
		t.Fatalf("unexpected unknown event parse: %+v", unknown)
	}

	requestCases := []string{
		"",
		"   ",
		"[]",
		"null",
		`"text"`,
		"{",
		validMessage + ` {}`,
		"{\"id\":\"\xff\"}",
	}
	for _, input := range requestCases {
		if _, err := ParseWebhook([]byte(input), "default"); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("input %q: got %v, want ErrInvalidRequest", input, err)
		}
	}

	payloadCases := map[string]string{
		"missing id":             `{"event":"message","session":"default","payload":{}}`,
		"empty id":               `{"id":" ","event":"message","session":"default","payload":{}}`,
		"nonstring event":        `{"id":"e","event":1,"session":"default","payload":{}}`,
		"session mismatch":       `{"id":"e","event":"message","session":"other","payload":{}}`,
		"missing payload":        `{"id":"e","event":"message","session":"default"}`,
		"payload array":          `{"id":"e","event":"message","session":"default","payload":[]}`,
		"message missing data":   `{"id":"e","event":"message","session":"default","payload":{}}`,
		"message id empty":       `{"id":"e","event":"message","session":"default","payload":{"id":"","from":"a","to":"b","timestamp":1,"fromMe":false,"body":"x"}}`,
		"message bad timestamp":  `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","to":"b","timestamp":"1","fromMe":false,"body":"x"}}`,
		"message zero timestamp": `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","to":"b","timestamp":0,"fromMe":false,"body":"x"}}`,
		"message bad fromMe":     `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","to":"b","timestamp":1,"fromMe":"false","body":"x"}}`,
		"message body number":    `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","to":"b","timestamp":1,"fromMe":false,"body":1}}`,
		"message bad type":       `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","to":"b","timestamp":1,"fromMe":false,"body":"x","type":1}}`,
		"message bad media":      `{"id":"e","event":"message","session":"default","payload":{"id":"m","from":"a","to":"b","timestamp":1,"fromMe":false,"body":"x","hasMedia":"no"}}`,
		"ack missing ack":        `{"id":"e","event":"message.ack","session":"default","payload":{"id":"m","ackName":"SERVER"}}`,
		"ack noninteger":         `{"id":"e","event":"message.ack","session":"default","payload":{"id":"m","ack":1.5,"ackName":"SERVER"}}`,
		"ack missing name":       `{"id":"e","event":"message.ack","session":"default","payload":{"id":"m","ack":1}}`,
		"status missing":         `{"id":"e","event":"session.status","session":"default","payload":{}}`,
	}
	for name, input := range payloadCases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseWebhook([]byte(input), "default"); !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("got %v, want ErrInvalidPayload", err)
			}
		})
	}
}

func TestMessageIgnoreReason(t *testing.T) {
	long := strings.Repeat("é", MaxProviderMessageRunes+1)
	tests := []struct {
		name    string
		message MessagePayload
		want    string
	}{
		{"valid", MessagePayload{Body: " Halo ", Type: "chat"}, ""},
		{"plain", MessagePayload{Body: "Halo"}, ""},
		{"own echo", MessagePayload{FromMe: true, Body: "Halo"}, reasonOwnEcho},
		{"media", MessagePayload{HasMedia: true, Body: "Halo"}, reasonUnsupportedMessage},
		{"non text type", MessagePayload{Type: "image", Body: "Halo"}, reasonUnsupportedMessage},
		{"blank", MessagePayload{Body: "   "}, reasonEmptyMessage},
		{"too long", MessagePayload{Body: long}, reasonMessageTooLong},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := messageIgnoreReason(test.message); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestAckTargetAndRetryBackoff(t *testing.T) {
	for name, want := range map[string]struct {
		status string
		rank   int
		ok     bool
	}{
		"SERVER":  {"sent", 2, true},
		"DEVICE":  {"delivered", 3, true},
		"PLAYED":  {"delivered", 3, true},
		"READ":    {"read", 4, true},
		"PENDING": {"", 0, false},
		"OTHER":   {"", 0, false},
	} {
		status, rank, ok := ackTarget(name)
		if status != want.status || rank != want.rank || ok != want.ok {
			t.Fatalf("%s: got (%q,%d,%v), want %+v", name, status, rank, ok, want)
		}
	}
	base := 5 * time.Second
	for attempt, multiplier := range map[int]time.Duration{1: 1, 2: 6, 3: 24, 4: 120, 5: 120} {
		if got := retryBackoff(attempt, base); got != base*multiplier {
			t.Fatalf("attempt %d: got %v, want %v", attempt, got, base*multiplier)
		}
	}
}

func TestWAHAClientSendTextRequestAndErrorClassification(t *testing.T) {
	var gotPath, gotKey, gotSession, gotChat, gotText string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("X-Api-Key")
		var body struct {
			Session string `json:"session"`
			ChatID  string `json:"chatId"`
			Text    string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		gotSession, gotChat, gotText = body.Session, body.ChatID, body.Text
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"waha-msg-1"}`)
	}))
	defer server.Close()
	client, err := NewWAHAClient(server.URL+"/base", "api-key", "sess", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.SendText(context.Background(), "6281@c.us", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if result.ProviderMessageID != "waha-msg-1" || result.Status != "accepted" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if gotPath != "/base/api/sendText" || gotKey != "api-key" || gotSession != "sess" || gotChat != "6281@c.us" || gotText != "hello" {
		t.Fatalf("unexpected request: path=%q key=%q session=%q chat=%q text=%q", gotPath, gotKey, gotSession, gotChat, gotText)
	}

	reject := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer reject.Close()
	client, _ = NewWAHAClient(reject.URL, "key", "sess", time.Second)
	_, err = client.SendText(context.Background(), "c", "t")
	var sendErr *SendError
	if !errors.As(err, &sendErr) || sendErr.StatusCode != http.StatusUnauthorized || !sendErr.Wrote {
		t.Fatalf("expected post-write 401 SendError, got %#v", err)
	}

	client, _ = NewWAHAClient("http://127.0.0.1:1", "", "sess", time.Second)
	_, err = client.SendText(context.Background(), "c", "t")
	sendErr = nil
	if !errors.As(err, &sendErr) || sendErr.StatusCode != 0 || sendErr.Wrote {
		t.Fatalf("expected pre-write dial SendError, got %#v", err)
	}

	_, _ = io.Discard.Write(nil)
	for name, args := range map[string][3]string{
		"bad scheme": {"ftp://host", "", "sess"},
		"empty host": {"http://", "", "sess"},
		"no session": {server.URL, "", " "},
	} {
		if _, err := NewWAHAClient(args[0], args[1], args[2], time.Second); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
}
