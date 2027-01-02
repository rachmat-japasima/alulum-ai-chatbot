package knowledge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
)

const (
	OCRProviderDeepSeek      = "deepseek"
	OCRProviderPurpose       = "text_recognition"
	OCRProviderMaxAttempts   = 3
	OCRProviderMaxTokens     = 10_000_000
	OCRProviderDefaultBase   = "https://api.deepseek.com"
	OCRProviderRetryBase     = time.Second
	OCRProviderRetrySecond   = 4 * time.Second
	OCRProviderMaxRetryAfter = 30 * time.Second
)

type OCRPageInput struct {
	Data      []byte
	Format    string
	Filename  string
	PageIndex int
}

type OCRPageResult struct {
	Text                   string
	PageCount              int
	FinishReason           string
	InputTokens            int64
	OutputTokens           int64
	TotalTokens            int64
	Attempts               int
	Provider               string
	Model                  string
	ServiceTier            string
	CachedInputTokens      int64
	EnergyJoules           *float64
	EnergyMeasured         bool
	EstimatedCostUSD       *float64
	EstimatedCostUSDScaled int64
	CostBasis              string
	TierMismatch           bool
	ResolvedModel          string
	PromptVersion          string
}

type OCRProvider interface {
	RecognizePage(ctx context.Context, in OCRPageInput) (OCRPageResult, error)
}

type OCRProviderConfig struct {
	BaseURL          string
	APIKey           string
	Environment      string
	PageTimeout      time.Duration
	MaxResponseBytes int64
	MaxAttempts      int
	RetryBase        time.Duration
	HTTPClient       *http.Client
	Sleep            func(context.Context, time.Duration) error
	Jitter           func(time.Duration) time.Duration
}

// ValidateOCRBaseURL enforces the production host allowlist via config so
// the API and OCR worker share one rule set.
func ValidateOCRBaseURL(raw, environment string) (string, error) {
	return config.ValidateOCRBaseURL(raw, environment)
}

type DeepSeekOCRProvider struct {
	baseURL          string
	apiKey           string
	pageTimeout      time.Duration
	maxResponseBytes int64
	maxAttempts      int
	retryBase        time.Duration
	client           *http.Client
	sleep            func(context.Context, time.Duration) error
	jitter           func(time.Duration) time.Duration
}

func NewDeepSeekOCRProvider(cfg OCRProviderConfig) (*DeepSeekOCRProvider, error) {
	baseURL, err := ValidateOCRBaseURL(cfg.BaseURL, cfg.Environment)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("KNOWLEDGE_OCR_API_KEY is required")
	}
	if cfg.PageTimeout <= 0 {
		cfg.PageTimeout = DefaultOCRPageTimeout
	}
	if cfg.MaxResponseBytes <= 0 {
		cfg.MaxResponseBytes = DefaultMaxOCRResponseBytes
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = OCRProviderMaxAttempts
	}
	if cfg.MaxAttempts > OCRProviderMaxAttempts {
		cfg.MaxAttempts = OCRProviderMaxAttempts
	}
	if cfg.RetryBase <= 0 {
		cfg.RetryBase = OCRProviderRetryBase
	}
	if cfg.Sleep == nil {
		cfg.Sleep = sleepContext
	}
	if cfg.Jitter == nil {
		cfg.Jitter = func(d time.Duration) time.Duration {
			factor := 0.8 + rand.Float64()*0.4
			return time.Duration(float64(d) * factor)
		}
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: 0,
			Transport: &http.Transport{
				Proxy:                 nil,
				TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
				ResponseHeaderTimeout: 10 * time.Second,
				TLSHandshakeTimeout:   5 * time.Second,
				DialContext: (&net.Dialer{
					Timeout: 5 * time.Second,
				}).DialContext,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &DeepSeekOCRProvider{
		baseURL: baseURL, apiKey: cfg.APIKey, pageTimeout: cfg.PageTimeout,
		maxResponseBytes: cfg.MaxResponseBytes, maxAttempts: cfg.MaxAttempts,
		retryBase: cfg.RetryBase, client: client, sleep: cfg.Sleep, jitter: cfg.Jitter,
	}, nil
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (p *DeepSeekOCRProvider) RecognizePage(ctx context.Context, in OCRPageInput) (OCRPageResult, error) {
	if len(in.Data) == 0 || !safeOCRFilename(in.Filename) {
		return OCRPageResult{}, mediaFailure(FailureOCRRequestRejected, nil)
	}
	for attempt := 1; attempt <= p.maxAttempts; attempt++ {
		result, err := p.recognizeOnce(ctx, in)
		if err == nil {
			result.Attempts = attempt
			return result, nil
		}
		var failure *MediaFailure
		if !errors.As(err, &failure) {
			return OCRPageResult{}, mediaFailure(FailureOCRUpstream, err)
		}
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return OCRPageResult{}, mediaFailure(FailureOCRTimeout, ctx.Err())
			}
			return OCRPageResult{}, failure
		}
		if !failure.Retryable || attempt == p.maxAttempts {
			return OCRPageResult{}, err
		}
		delay := p.retryDelay(attempt, failure.RetryAfter)
		if err := p.sleep(ctx, delay); err != nil {
			return OCRPageResult{}, mediaFailure(FailureOCRTimeout, err)
		}
	}
	return OCRPageResult{}, mediaFailure(FailureOCRUpstream, nil)
}

func safeOCRFilename(name string) bool {
	if name == "" || len(name) > 64 || strings.ContainsAny(name, "/\\\r\n\x00") {
		return false
	}
	if strings.Contains(name, "..") {
		return false
	}
	return true
}

func (p *DeepSeekOCRProvider) retryDelay(attempt int, retryAfter time.Duration) time.Duration {
	base := p.retryBase
	if attempt >= 2 {
		base = OCRProviderRetrySecond
	}
	delay := p.jitter(base)
	if retryAfter > 0 {
		if retryAfter > OCRProviderMaxRetryAfter {
			retryAfter = OCRProviderMaxRetryAfter
		}
		if retryAfter > delay {
			delay = retryAfter
		}
	}
	return delay
}

type countingReader struct {
	r       io.Reader
	written atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.written.Add(int64(n))
	}
	return n, err
}

func (p *DeepSeekOCRProvider) recognizeOnce(parent context.Context, in OCRPageInput) (OCRPageResult, error) {
	body, err := buildOCRMultipart(in)
	if err != nil {
		return OCRPageResult{}, mediaFailure(FailureOCRRequestRejected, err)
	}
	timeout := p.pageTimeout
	if timeout <= 0 {
		timeout = DefaultOCRPageTimeout
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	counter := &countingReader{r: bytes.NewReader(body)}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/tools/ocr", counter)
	if err != nil {
		return OCRPageResult{}, mediaFailure(FailureOCRRequestRejected, err)
	}
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+ocrMultipartBoundaryValue)
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil || isTimeoutError(err) {
			return OCRPageResult{}, mediaFailure(FailureOCRTimeout, err)
		}
		if counter.written.Load() == 0 {
			return OCRPageResult{}, retryableMediaFailure(FailureOCRUpstream, 0, err)
		}
		// Request body may already be accepted; retrying could double-bill.
		return OCRPageResult{}, mediaFailure(FailureOCRTimeout, err)
	}
	defer func() { _ = resp.Body.Close() }()
	payload, truncated, readErr := readCappedResponse(resp.Body, p.maxResponseBytes)
	if readErr != nil {
		if ctx.Err() != nil {
			return OCRPageResult{}, mediaFailure(FailureOCRTimeout, readErr)
		}
		return OCRPageResult{}, mediaFailure(FailureOCRUpstream, readErr)
	}
	if truncated {
		return OCRPageResult{}, mediaFailure(FailureOCRResponseTooLarge, nil)
	}
	retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
	if resp.StatusCode != http.StatusOK {
		return OCRPageResult{}, mapOCRHTTPError(resp.StatusCode, payload, retryAfter)
	}
	return parseOCRSuccess(payload)
}

func isTimeoutError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func readCappedResponse(r io.Reader, limit int64) ([]byte, bool, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, false, err
	}
	return data, int64(len(data)) > limit, nil
}

func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func mapOCRHTTPError(status int, payload []byte, retryAfter time.Duration) error {
	lower := strings.ToLower(string(payload))
	switch status {
	case http.StatusBadRequest:
		if strings.Contains(lower, "content exists risk") {
			return mediaFailure(FailureOCRContentBlocked, nil)
		}
		return mediaFailure(FailureOCRRequestRejected, nil)
	case http.StatusUnauthorized, http.StatusPaymentRequired:
		return mediaFailure(FailureOCRAuthFailed, nil)
	case http.StatusRequestTimeout:
		return retryableMediaFailure(FailureOCRTimeout, retryAfter, nil)
	case http.StatusRequestEntityTooLarge:
		return mediaFailure(FailureOCRRequestRejected, nil)
	case http.StatusTooManyRequests:
		return retryableMediaFailure(FailureOCRRateLimited, retryAfter, nil)
	case http.StatusGatewayTimeout:
		return mediaFailure(FailureOCRTimeout, nil)
	case http.StatusInternalServerError, http.StatusServiceUnavailable:
		return retryableMediaFailure(FailureOCRUpstream, retryAfter, nil)
	default:
		if status >= 500 {
			return retryableMediaFailure(FailureOCRUpstream, retryAfter, nil)
		}
		return mediaFailure(FailureOCRResponseInvalid, nil)
	}
}

type ocrResponse struct {
	Object    string `json:"object"`
	Purpose   string `json:"purpose"`
	PageCount int    `json:"page_count"`
	Pages     []struct {
		Index        int    `json:"index"`
		Text         string `json:"text"`
		FinishReason string `json:"finish_reason"`
	} `json:"pages"`
	Usage struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
		TotalTokens  int64 `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Param   any    `json:"param"`
		Code    string `json:"code"`
	} `json:"error"`
}

func parseOCRSuccess(payload []byte) (OCRPageResult, error) {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return OCRPageResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	var response ocrResponse
	if err := decoder.Decode(&response); err != nil {
		return OCRPageResult{}, mediaFailure(FailureOCRResponseInvalid, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return OCRPageResult{}, mediaFailure(FailureOCRResponseInvalid, err)
	}
	if response.Error != nil {
		message := strings.ToLower(response.Error.Message)
		code := strings.ToLower(response.Error.Code + " " + response.Error.Type)
		switch {
		case strings.Contains(message, "did not finish") || strings.Contains(code, "timeout"):
			return OCRPageResult{}, mediaFailure(FailureOCRTimeout, nil)
		case strings.Contains(message, "content exists risk"):
			return OCRPageResult{}, mediaFailure(FailureOCRContentBlocked, nil)
		case strings.Contains(code, "auth") || strings.Contains(message, "balance"):
			return OCRPageResult{}, mediaFailure(FailureOCRAuthFailed, nil)
		default:
			return OCRPageResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
		}
	}
	if response.Object != "ocr.result" || response.Purpose != OCRProviderPurpose ||
		response.PageCount != 1 || len(response.Pages) != 1 || response.Pages[0].Index != 0 {
		return OCRPageResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
	}
	page := response.Pages[0]
	if page.FinishReason == "length" {
		return OCRPageResult{}, mediaFailure(FailureOCRTextTruncated, nil)
	}
	if page.FinishReason != "stop" {
		return OCRPageResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
	}
	if response.Usage.InputTokens < 0 || response.Usage.OutputTokens < 0 || response.Usage.TotalTokens < 0 ||
		response.Usage.InputTokens > OCRProviderMaxTokens || response.Usage.OutputTokens > OCRProviderMaxTokens ||
		response.Usage.TotalTokens > OCRProviderMaxTokens {
		return OCRPageResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
	}
	if !utf8.ValidString(page.Text) {
		return OCRPageResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
	}
	return OCRPageResult{
		Text: page.Text, PageCount: response.PageCount, FinishReason: page.FinishReason,
		InputTokens: response.Usage.InputTokens, OutputTokens: response.Usage.OutputTokens,
		TotalTokens: response.Usage.TotalTokens,
	}, nil
}

const ocrMultipartBoundaryValue = "alulum-knowledge-ocr-boundary"

func buildOCRMultipart(in OCRPageInput) ([]byte, error) {
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	if err := writer.SetBoundary(ocrMultipartBoundaryValue); err != nil {
		return nil, err
	}
	if err := writer.WriteField("purpose", OCRProviderPurpose); err != nil {
		return nil, fmt.Errorf("write purpose field")
	}
	part, err := writer.CreateFormFile("file", in.Filename)
	if err != nil {
		return nil, fmt.Errorf("write file part")
	}
	if _, err := part.Write(in.Data); err != nil {
		return nil, fmt.Errorf("write file bytes")
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
