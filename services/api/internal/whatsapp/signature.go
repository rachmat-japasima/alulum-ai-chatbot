package whatsapp

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"strings"
)

var (
	ErrNotConfigured    = errors.New("waha webhook secret is not configured")
	ErrInvalidSignature = errors.New("webhook signature is invalid")
	ErrInvalidRequest   = errors.New("webhook request is invalid")
	ErrInvalidPayload   = errors.New("webhook payload is invalid")
)

// VerifyWebhookSignature checks the raw body HMAC-SHA512 in constant time.
// The algorithm header must explicitly declare sha512 (trimmed, case-insensitive).
func VerifyWebhookSignature(secret string, body []byte, signatureHeader, algorithmHeader string) error {
	if secret == "" {
		return ErrNotConfigured
	}
	if !strings.EqualFold(strings.TrimSpace(algorithmHeader), "sha512") {
		return ErrInvalidSignature
	}
	provided, err := hex.DecodeString(strings.TrimSpace(signatureHeader))
	if err != nil || len(provided) != sha512.Size {
		return ErrInvalidSignature
	}
	mac := hmac.New(sha512.New, []byte(secret))
	_, _ = mac.Write(body)
	if !hmac.Equal(provided, mac.Sum(nil)) {
		return ErrInvalidSignature
	}
	return nil
}

// SignWebhook produces the lowercase hex HMAC-SHA512 used by WAHA webhooks.
func SignWebhook(secret string, body []byte) string {
	mac := hmac.New(sha512.New, []byte(secret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
