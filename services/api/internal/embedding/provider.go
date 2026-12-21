package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	CodeProviderNotConfigured = "EMBEDDING_PROVIDER_NOT_CONFIGURED"
	CodeInvalidProfile        = "EMBEDDING_INVALID_PROFILE"
	CodeProviderTimeout       = "EMBEDDING_PROVIDER_TIMEOUT"
	CodeProviderCanceled      = "EMBEDDING_PROVIDER_CANCELED"
	CodeProviderUnavailable   = "EMBEDDING_PROVIDER_UNAVAILABLE"
	CodeProviderRateLimited   = "EMBEDDING_PROVIDER_RATE_LIMITED"
	CodeProviderUnauthorized  = "EMBEDDING_PROVIDER_UNAUTHORIZED"
	CodeProviderRejected      = "EMBEDDING_PROVIDER_REJECTED"
	CodeProviderInvalidBody   = "EMBEDDING_PROVIDER_INVALID_RESPONSE"
	CodeInvalidInput          = "EMBEDDING_INVALID_INPUT"
	CodeInvalidVector         = "EMBEDDING_INVALID_VECTOR"

	defaultVoyageBaseURL     = "https://api.voyageai.com/v1"
	defaultProviderTimeout   = 10 * time.Second
	defaultProviderAttempts  = 3
	defaultProviderRetryBase = 200 * time.Millisecond
	maxProviderResponseBytes = 4 << 20
	maxProviderAttempts      = 5
)

// ProviderError carries only a stable code. It deliberately never includes
// provider bodies, headers, URLs, secrets, content, or vectors.
type ProviderError struct {
	Code      string
	Retryable bool
}

func (e *ProviderError) Error() string {
	if e == nil {
		return ""
	}
	return "embedding error: " + e.Code
}

func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var providerErr *ProviderError
	if errors.As(err, &providerErr) {
		return providerErr.Code
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return CodeProviderTimeout
	}
	if errors.Is(err, context.Canceled) {
		return CodeProviderCanceled
	}
	return "EMBEDDING_INTERNAL"
}

func IsRetryable(err error) bool {
	var providerErr *ProviderError
	return errors.As(err, &providerErr) && providerErr.Retryable
}

type Embedder interface {
	Profile() Profile
	EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error)
	EmbedQuery(ctx context.Context, query string) ([]float32, error)
}

type ProviderFactory interface {
	ForProfile(Profile) (Embedder, error)
}

// ResponseMetadata is observability emitted after a successful provider
// response. It deliberately excludes request/response bodies, headers,
// endpoints, and credentials.
type ResponseMetadata struct {
	ProfileID      string
	Provider       string
	RequestedModel string
	ResponseModel  string
	Operation      string
	InputTokens    int
	TotalTokens    int
	DurationMS     float64
}

type ResponseObserver interface {
	ObserveProviderResponse(ResponseMetadata)
}

type ProviderConfig struct {
	VoyageAPIKey      string
	VoyageBaseURL     string
	NeuralWattAPIKey  string
	NeuralWattBaseURL string
	RequestTimeout    time.Duration
	MaxAttempts       int
	RetryBaseDelay    time.Duration
	HTTPClient        *http.Client
	Observer          ResponseObserver
}

type Providers struct {
	Config ProviderConfig
}

func (p Providers) ForProfile(profile Profile) (Embedder, error) {
	if !profile.Valid() {
		return nil, &ProviderError{Code: CodeInvalidProfile}
	}
	cfg := p.Config
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = defaultProviderTimeout
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = defaultProviderAttempts
	}
	if cfg.MaxAttempts > maxProviderAttempts {
		return nil, &ProviderError{Code: CodeProviderNotConfigured}
	}
	if cfg.RetryBaseDelay <= 0 {
		cfg.RetryBaseDelay = defaultProviderRetryBase
	}

	var apiKey, baseURL string
	switch profile.Provider {
	case "voyage":
		apiKey = strings.TrimSpace(cfg.VoyageAPIKey)
		baseURL = strings.TrimSpace(cfg.VoyageBaseURL)
		if baseURL == "" {
			baseURL = defaultVoyageBaseURL
		}
	case "neuralwatt":
		apiKey = strings.TrimSpace(cfg.NeuralWattAPIKey)
		baseURL = strings.TrimSpace(cfg.NeuralWattBaseURL)
		if baseURL == "" {
			return nil, &ProviderError{Code: CodeProviderNotConfigured}
		}
	default:
		return nil, &ProviderError{Code: CodeProviderNotConfigured}
	}
	if apiKey == "" {
		return nil, &ProviderError{Code: CodeProviderNotConfigured}
	}
	parsed, err := url.ParseRequestURI(baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, &ProviderError{Code: CodeProviderNotConfigured}
	}
	baseURL = strings.TrimRight(baseURL, "/")
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: cfg.RequestTimeout}
	}
	return &httpEmbedder{
		profile: profile, apiKey: apiKey, endpoint: baseURL + "/embeddings",
		client: client, timeout: cfg.RequestTimeout,
		maxAttempts: cfg.MaxAttempts, retryBase: cfg.RetryBaseDelay,
		observer: cfg.Observer,
	}, nil
}

type httpEmbedder struct {
	profile     Profile
	apiKey      string
	endpoint    string
	client      *http.Client
	timeout     time.Duration
	maxAttempts int
	retryBase   time.Duration
	observer    ResponseObserver
}

func (e *httpEmbedder) Profile() Profile { return e.profile }

func (e *httpEmbedder) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return [][]float32{}, nil
	}
	for _, text := range texts {
		if strings.TrimSpace(text) == "" {
			return nil, &ProviderError{Code: CodeInvalidInput}
		}
	}
	return e.embed(ctx, texts, false)
}

func (e *httpEmbedder) EmbedQuery(ctx context.Context, query string) ([]float32, error) {
	if strings.TrimSpace(query) == "" {
		return nil, &ProviderError{Code: CodeInvalidInput}
	}
	vectors, err := e.embed(ctx, []string{query}, true)
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (e *httpEmbedder) embed(ctx context.Context, texts []string, query bool) ([][]float32, error) {
	var lastErr error
	for attempt := 1; attempt <= e.maxAttempts; attempt++ {
		vectors, err := e.doOnce(ctx, texts, query)
		if err == nil {
			return vectors, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, contextError(ctx.Err())
		}
		if !IsRetryable(err) || attempt == e.maxAttempts {
			return nil, err
		}
		delay := e.retryDelay(attempt)
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
			return nil, &ProviderError{Code: CodeProviderTimeout}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, contextError(ctx.Err())
		case <-timer.C:
		}
	}
	return nil, lastErr
}

func (e *httpEmbedder) retryDelay(attempt int) time.Duration {
	delay := e.retryBase
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay > 2*time.Second {
			delay = 2 * time.Second
			break
		}
	}
	jitterRange := int64(delay / 4)
	if jitterRange > 0 {
		delay += time.Duration(rand.Int64N(jitterRange + 1))
	}
	return delay
}

func (e *httpEmbedder) doOnce(ctx context.Context, texts []string, query bool) ([][]float32, error) {
	inputs := make([]string, len(texts))
	copy(inputs, texts)
	if query && e.profile.Provider == "neuralwatt" {
		for index, text := range inputs {
			inputs[index] = "Instruct: " + QwenQueryInstruction + "\nQuery: " + text
		}
	}

	var payload any
	switch e.profile.Provider {
	case "voyage":
		inputType := "document"
		if query {
			inputType = "query"
		}
		payload = struct {
			Model           string   `json:"model"`
			Input           []string `json:"input"`
			InputType       string   `json:"input_type"`
			OutputDimension int      `json:"output_dimension"`
		}{Model: e.profile.Model, Input: inputs, InputType: inputType, OutputDimension: Dimensions}
	case "neuralwatt":
		payload = struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}{Model: e.profile.Model, Input: inputs, Dimensions: Dimensions}
	default:
		return nil, &ProviderError{Code: CodeProviderNotConfigured}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, &ProviderError{Code: CodeInvalidInput}
	}

	callCtx := ctx
	var cancel context.CancelFunc
	if e.timeout > 0 {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > e.timeout {
			callCtx, cancel = context.WithTimeout(ctx, e.timeout)
			defer cancel()
		}
	}
	request, err := http.NewRequestWithContext(callCtx, http.MethodPost, e.endpoint, bytes.NewReader(encoded))
	if err != nil {
		return nil, &ProviderError{Code: CodeProviderNotConfigured}
	}
	request.Header.Set("Authorization", "Bearer "+e.apiKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	requestStarted := time.Now()
	response, err := e.client.Do(request)
	if err != nil {
		if callCtx.Err() != nil {
			if ctx.Err() != nil {
				return nil, contextError(ctx.Err())
			}
			return nil, &ProviderError{Code: CodeProviderTimeout, Retryable: true}
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return nil, &ProviderError{Code: CodeProviderTimeout, Retryable: true}
		}
		return nil, &ProviderError{Code: CodeProviderUnavailable, Retryable: true}
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return nil, statusError(response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxProviderResponseBytes+1))
	if err != nil {
		if callCtx.Err() != nil {
			if ctx.Err() != nil {
				return nil, contextError(ctx.Err())
			}
			return nil, &ProviderError{Code: CodeProviderTimeout, Retryable: true}
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return nil, &ProviderError{Code: CodeProviderTimeout, Retryable: true}
		}
		return nil, &ProviderError{Code: CodeProviderUnavailable, Retryable: true}
	}
	if len(body) > maxProviderResponseBytes {
		return nil, &ProviderError{Code: CodeProviderInvalidBody}
	}
	var decoded struct {
		Model string `json:"model"`
		Data  []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil || len(decoded.Data) != len(inputs) {
		return nil, &ProviderError{Code: CodeProviderInvalidBody}
	}
	ordered := make([][]float32, len(inputs))
	seen := make([]bool, len(inputs))
	for _, item := range decoded.Data {
		if item.Index < 0 || item.Index >= len(inputs) || seen[item.Index] {
			return nil, &ProviderError{Code: CodeProviderInvalidBody}
		}
		seen[item.Index] = true
		ordered[item.Index] = item.Embedding
	}
	validated, err := ValidateVectors(ordered, len(inputs))
	if err != nil {
		return nil, &ProviderError{Code: CodeProviderInvalidBody}
	}
	if e.observer != nil {
		var usage struct {
			InputTokens  int `json:"input_tokens"`
			PromptTokens int `json:"prompt_tokens"`
			TotalTokens  int `json:"total_tokens"`
		}
		_ = json.Unmarshal(decoded.Usage, &usage)
		inputTokens := usage.InputTokens
		if inputTokens == 0 {
			inputTokens = usage.PromptTokens
		}
		if inputTokens == 0 {
			inputTokens = usage.TotalTokens
		}
		totalTokens := usage.TotalTokens
		if totalTokens == 0 {
			totalTokens = inputTokens
		}
		operation := "documents"
		if query {
			operation = "query"
		}
		e.observer.ObserveProviderResponse(ResponseMetadata{
			ProfileID: e.profile.ID, Provider: e.profile.Provider,
			RequestedModel: e.profile.Model, ResponseModel: decoded.Model,
			Operation: operation, InputTokens: inputTokens, TotalTokens: totalTokens,
			DurationMS: float64(time.Since(requestStarted).Microseconds()) / 1000,
		})
	}
	return validated, nil
}

func statusError(status int) error {
	switch {
	case status == http.StatusTooManyRequests:
		return &ProviderError{Code: CodeProviderRateLimited, Retryable: true}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &ProviderError{Code: CodeProviderUnauthorized}
	case status >= 500 && status <= 599:
		return &ProviderError{Code: CodeProviderUnavailable, Retryable: true}
	default:
		return &ProviderError{Code: CodeProviderRejected}
	}
}

func contextError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &ProviderError{Code: CodeProviderTimeout}
	}
	return &ProviderError{Code: CodeProviderCanceled}
}

// ValidateVectors enforces exact cardinality, 1024 finite dimensions, and a
// non-zero L2 norm, returning unit-normalized copies.
func ValidateVectors(vectors [][]float32, count int) ([][]float32, error) {
	if len(vectors) != count {
		return nil, &ProviderError{Code: CodeInvalidVector}
	}
	validated := make([][]float32, len(vectors))
	for index, vector := range vectors {
		normalized, err := ValidateVector(vector)
		if err != nil {
			return nil, err
		}
		validated[index] = normalized
	}
	return validated, nil
}

func ValidateVector(vector []float32) ([]float32, error) {
	if len(vector) != Dimensions {
		return nil, &ProviderError{Code: CodeInvalidVector}
	}
	var sumSquares float64
	for _, value := range vector {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return nil, &ProviderError{Code: CodeInvalidVector}
		}
		sumSquares += float64(value) * float64(value)
	}
	if sumSquares == 0 || math.IsInf(sumSquares, 0) || math.IsNaN(sumSquares) {
		return nil, &ProviderError{Code: CodeInvalidVector}
	}
	norm := math.Sqrt(sumSquares)
	normalized := make([]float32, len(vector))
	for index, value := range vector {
		normalized[index] = float32(float64(value) / norm)
	}
	return normalized, nil
}

func VectorLiteral(vector []float32) (string, error) {
	validated, err := ValidateVector(vector)
	if err != nil {
		return "", err
	}
	var builder strings.Builder
	builder.WriteByte('[')
	for index, value := range validated {
		if index > 0 {
			builder.WriteByte(',')
		}
		builder.WriteString(fmt.Sprintf("%g", value))
	}
	builder.WriteByte(']')
	return builder.String(), nil
}

// FakeEmbedder is a deterministic test/evaluation double.
type FakeEmbedder struct {
	ProfileValue Profile
	Documents    func(context.Context, []string) ([][]float32, error)
	Query        func(context.Context, string) ([]float32, error)
}

func (f *FakeEmbedder) Profile() Profile { return f.ProfileValue }

func (f *FakeEmbedder) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	if f.Documents == nil {
		return nil, &ProviderError{Code: CodeProviderNotConfigured}
	}
	return f.Documents(ctx, texts)
}

func (f *FakeEmbedder) EmbedQuery(ctx context.Context, query string) ([]float32, error) {
	if f.Query == nil {
		return nil, &ProviderError{Code: CodeProviderNotConfigured}
	}
	return f.Query(ctx, query)
}

func NewFakeProviders(embedders map[string]Embedder) FakeProviders {
	copies := make(map[string]Embedder, len(embedders))
	for id, embedder := range embedders {
		copies[id] = embedder
	}
	return FakeProviders{Embedders: copies}
}

type FakeProviders struct {
	Embedders map[string]Embedder
}

func (f FakeProviders) ForProfile(profile Profile) (Embedder, error) {
	if embedder, ok := f.Embedders[profile.ID]; ok {
		if embedder.Profile().ID != profile.ID {
			return nil, &ProviderError{Code: CodeInvalidProfile}
		}
		return embedder, nil
	}
	return nil, &ProviderError{Code: CodeProviderNotConfigured}
}
