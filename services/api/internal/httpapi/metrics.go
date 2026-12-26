package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

// metrics serves the backend-only Prometheus exposition for the API. It is
// unauthenticated beyond private network isolation and Caddy's /internal/*
// denial; it never returns snapshot JSON, error text, or secrets.
func (h handlers) metrics(c *gin.Context) {
	embeddingConfigured := h.monitoring != nil && h.monitoring.EmbeddingConfigured()
	samples := observability.MonitoringSamples(monitoring.Snapshot{}, false, embeddingConfigured)
	if h.monitoring != nil {
		if snapshot, err := h.monitoring.Snapshot(c.Request.Context()); err == nil {
			samples = observability.MonitoringSamples(snapshot, true, embeddingConfigured)
		}
	}
	c.Header("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	c.Status(http.StatusOK)
	_ = observability.WriteExposition(c.Writer, samples)
}
