package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

// metrics serves the backend-only Prometheus exposition for the API behind
// requireServiceAuthentication; it never returns snapshot JSON, error text, or
// secrets.
func (h handlers) metrics(c *gin.Context) {
	embeddingConfigured := h.monitoring != nil && h.monitoring.EmbeddingConfigured()
	ocrConfigured := h.monitoring != nil && h.monitoring.OCRConfigured()
	samples := observability.MonitoringSamples(monitoring.Snapshot{}, false, embeddingConfigured, ocrConfigured)
	if h.monitoring != nil {
		if snapshot, err := h.monitoring.Snapshot(c.Request.Context()); err == nil {
			samples = observability.MonitoringSamples(snapshot, true, embeddingConfigured, ocrConfigured)
		}
	}
	samples = append(samples, h.verifierSamples()...)
	c.Header("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	c.Status(http.StatusOK)
	_ = observability.WriteExposition(c.Writer, samples)
}

func (h handlers) verifierSamples() []observability.Sample {
	counts := observability.VerifierCounts{}
	if h.verifierMetrics != nil {
		snapshot := h.verifierMetrics.Snapshot()
		counts = observability.VerifierCounts{
			Calls: snapshot.Calls, Sufficient: snapshot.Sufficient,
			Insufficient: snapshot.Insufficient, Errors: snapshot.Errors,
			Fallbacks: snapshot.Fallbacks, InputTokens: snapshot.InputTokens,
			OutputTokens: snapshot.OutputTokens, TotalTokens: snapshot.TotalTokens,
			LatencyMS: snapshot.LatencyMS,
		}
	}
	return observability.VerifierSamples(counts, h.verifierEnabled)
}
