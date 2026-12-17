package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/whatsapp"
)

func (h handlers) whatsappWebhook(c *gin.Context) {
	if h.wahaWebhookSecret == "" {
		writeError(c, http.StatusServiceUnavailable, "WAHA_NOT_CONFIGURED", "WhatsApp webhooks are not configured.", nil)
		return
	}
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(c, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Content-Type must be application/json.", nil)
		return
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(c, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", "The request body exceeds the 1 MiB limit.", nil)
			return
		}
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request body could not be read.", nil)
		return
	}
	if err := whatsapp.VerifyWebhookSignature(
		h.wahaWebhookSecret, raw,
		c.GetHeader("X-Webhook-Hmac"), c.GetHeader("X-Webhook-Hmac-Algorithm"),
	); err != nil {
		if errors.Is(err, whatsapp.ErrNotConfigured) {
			writeError(c, http.StatusServiceUnavailable, "WAHA_NOT_CONFIGURED", "WhatsApp webhooks are not configured.", nil)
			return
		}
		writeError(c, http.StatusUnauthorized, "WEBHOOK_SIGNATURE_INVALID", "The webhook signature is invalid.", nil)
		return
	}
	event, err := whatsapp.ParseWebhook(raw, h.wahaSession)
	if err != nil {
		if errors.Is(err, whatsapp.ErrInvalidRequest) {
			writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request body must be a single JSON object.", nil)
			return
		}
		if errors.Is(err, whatsapp.ErrInvalidPayload) {
			writeError(c, http.StatusBadRequest, "INVALID_PAYLOAD", "The webhook envelope or payload is invalid.", nil)
			return
		}
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request body is invalid.", nil)
		return
	}
	if h.whatsappIngestor == nil {
		writeError(c, http.StatusServiceUnavailable, "WAHA_NOT_CONFIGURED", "WhatsApp webhooks are not configured.", nil)
		return
	}
	result, err := h.whatsappIngestor.Ingest(c.Request.Context(), raw, event)
	if err != nil {
		_ = c.Error(err)
		writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
		return
	}
	writeData(c, http.StatusOK, result, nil)
}
