package knowledge

import (
	"context"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
)

// Shared OCR provider policy constants re-exported from config so the worker
// packages use one authoritative allowlist/default source.
const (
	OCRProviderNameDeepSeek   = config.OCRProviderNameDeepSeek
	OCRProviderNameNeuralwatt = config.OCRProviderNameNeuralwatt

	OCRServiceTierFlex10 = config.OCRServiceTierFlex10
	OCRServiceTierFlex35 = config.OCRServiceTierFlex35

	OCRModelDeepSeekV41FlashFlex = config.OCRModelDeepSeekV41FlashFlex

	DefaultOCRMaxResponseBytes            = config.DefaultOCRMaxResponseBytes
	DefaultOCRNeuralwattConcurrency       = config.DefaultOCRNeuralwattConcurrency
	DefaultOCRNeuralwattFlex35Page        = config.DefaultOCRNeuralwattFlex35Page
	MinOCRNeuralwattFlex35Page            = config.MinOCRNeuralwattFlex35Page
	MaxOCRNeuralwattFlex35Page            = config.MaxOCRNeuralwattFlex35Page
	DefaultOCRNeuralwattFlex10Page        = config.DefaultOCRNeuralwattFlex10Page
	MinOCRNeuralwattFlex10Page            = config.MinOCRNeuralwattFlex10Page
	MaxOCRNeuralwattFlex10Page            = config.MaxOCRNeuralwattFlex10Page
	DefaultOCRNeuralwattJob               = config.DefaultOCRNeuralwattJob
	MaxOCRNeuralwattJob                   = config.MaxOCRNeuralwattJob
	DefaultOCRMaxOutputTokens             = config.DefaultOCRMaxOutputTokens
	LimitOCRMaxOutputTokens               = config.LimitOCRMaxOutputTokens
	DefaultOCRInlineImageMaxBytes   int64 = config.DefaultOCRInlineImageMaxBytes
	LimitOCRInlineImageMaxBytes     int64 = config.LimitOCRInlineImageMaxBytes
)

func ValidateOCRBaseURLForProvider(raw, provider, environment string) (string, error) {
	return config.ValidateOCRBaseURLForProvider(raw, provider, environment)
}

// OCRProviderInfo is implemented by providers that expose non-secret identity
// for metadata aggregation and structured logs.
type OCRProviderInfo interface {
	ProviderName() string
	OperationName() string
	ModelName() string
	ServiceTierName() string
	PageTimeoutValue() time.Duration
}

// OCRProviderRuntimeInfo is implemented by providers that also expose runtime
// limits used by worker preflight/metrics wiring.
type OCRProviderRuntimeInfo interface {
	OCRProviderInfo
	MaxOutputTokens() int
	InlineImageMaxBytesValue() int64
}

func providerIdentity(provider OCRProvider) OCRProviderInfo {
	if info, ok := provider.(OCRProviderInfo); ok {
		return info
	}
	if info, ok := provider.(*metricsOCRProvider); ok {
		return providerIdentity(info.next)
	}
	return nil
}

// disabledOCRProvider stands in for the configured provider when OCR is
// disabled. It carries provider identity/policy for worker defaults and logs
// without requiring worker-only secrets or rate-card configuration.
type disabledOCRProvider struct {
	provider    string
	model       string
	serviceTier string
	pageTimeout time.Duration
}

func NewDisabledOCRProvider(provider, model, serviceTier string, pageTimeout time.Duration) OCRProvider {
	if provider != OCRProviderNameNeuralwatt {
		provider = OCRProviderNameDeepSeek
	}
	return &disabledOCRProvider{provider: provider, model: model, serviceTier: serviceTier, pageTimeout: pageTimeout}
}

func (p *disabledOCRProvider) RecognizePage(context.Context, OCRPageInput) (OCRPageResult, error) {
	return OCRPageResult{}, mediaFailure(FailureOCRDisabled, nil)
}

func (p *disabledOCRProvider) ProviderName() string {
	return p.provider
}
func (p *disabledOCRProvider) OperationName() string {
	if p.provider == OCRProviderNameNeuralwatt {
		return OCRProviderOperationNeuralwatt
	}
	return OCRProviderOperationDeepSeek
}
func (p *disabledOCRProvider) ModelName() string               { return p.model }
func (p *disabledOCRProvider) ServiceTierName() string         { return p.serviceTier }
func (p *disabledOCRProvider) PageTimeoutValue() time.Duration { return p.pageTimeout }
func (p *disabledOCRProvider) MaxOutputTokens() int {
	if p.provider == OCRProviderNameNeuralwatt {
		return DefaultOCRMaxOutputTokens
	}
	return 0
}
func (p *disabledOCRProvider) InlineImageMaxBytesValue() int64 {
	if p.provider == OCRProviderNameNeuralwatt {
		return LimitOCRInlineImageMaxBytes
	}
	return 0
}
