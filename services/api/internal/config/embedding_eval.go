package config

import (
	"errors"
	"os"
	"strings"
	"time"
)

// EmbeddingEvalConfig contains only settings needed by the owner-triggered
// real-corpus evaluation command. It deliberately does not load DATABASE_URL.
type EmbeddingEvalConfig struct {
	Live                 bool
	AdminDatabaseURL     string
	VectorBudget         time.Duration
	ProviderTimeout      time.Duration
	ProviderMaxAttempts  int
	ProviderRetryBase    time.Duration
	ProviderBatch        int
	VoyageAPIKey         string
	VoyageAPIBaseURL     string
	NeuralWattAPIKey     string
	NeuralWattAPIBaseURL string
	RRFFTSWeight         float64
	RRFVectorWeight      float64
}

// LoadEmbeddingEval loads the fail-closed evaluation guard and provider
// settings. Missing provider credentials are reported only by the provider
// factory, never by printing environment values.
func LoadEmbeddingEval() (EmbeddingEvalConfig, error) {
	if strings.EqualFold(env("APP_ENV", "development"), "production") {
		return EmbeddingEvalConfig{}, errors.New("real-corpus evaluation is forbidden when APP_ENV=production")
	}
	cfg := EmbeddingEvalConfig{
		AdminDatabaseURL:     strings.TrimSpace(os.Getenv("KNOWLEDGE_EMBEDDING_EVAL_ADMIN_DATABASE_URL")),
		VoyageAPIKey:         strings.TrimSpace(os.Getenv("VOYAGE_API_KEY")),
		VoyageAPIBaseURL:     strings.TrimSpace(env("VOYAGE_API_BASE_URL", "https://api.voyageai.com/v1")),
		NeuralWattAPIKey:     strings.TrimSpace(os.Getenv("NEURALWATT_API_KEY")),
		NeuralWattAPIBaseURL: strings.TrimSpace(os.Getenv("NEURALWATT_API_BASE_URL")),
	}
	var err error
	if cfg.Live, err = boolEnv("KNOWLEDGE_EMBEDDING_EVAL_LIVE", false); err != nil {
		return EmbeddingEvalConfig{}, err
	}
	if cfg.VectorBudget, err = durationEnv("KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", 2*time.Second); err != nil {
		return EmbeddingEvalConfig{}, err
	}
	if cfg.ProviderTimeout, err = durationEnv("KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT", 10*time.Second); err != nil {
		return EmbeddingEvalConfig{}, err
	}
	if cfg.ProviderMaxAttempts, err = intEnv("KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS", 3); err != nil {
		return EmbeddingEvalConfig{}, err
	}
	if cfg.ProviderRetryBase, err = durationEnv("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", 200*time.Millisecond); err != nil {
		return EmbeddingEvalConfig{}, err
	}
	if cfg.ProviderBatch, err = intEnv("KNOWLEDGE_EMBEDDING_BATCH", 16); err != nil {
		return EmbeddingEvalConfig{}, err
	}
	if cfg.RRFFTSWeight, err = weightEnv("KNOWLEDGE_RRF_FTS_WEIGHT", 1.0); err != nil {
		return EmbeddingEvalConfig{}, err
	}
	if cfg.RRFVectorWeight, err = weightEnv("KNOWLEDGE_RRF_VECTOR_WEIGHT", 1.0); err != nil {
		return EmbeddingEvalConfig{}, err
	}
	if cfg.VectorBudget <= 0 || cfg.VectorBudget > 5*time.Second {
		return EmbeddingEvalConfig{}, errors.New("KNOWLEDGE_EMBEDDING_VECTOR_BUDGET must be positive and not exceed 5s")
	}
	if cfg.ProviderTimeout <= 0 || cfg.ProviderTimeout > 60*time.Second {
		return EmbeddingEvalConfig{}, errors.New("KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT must be positive and not exceed 60s")
	}
	if cfg.ProviderMaxAttempts < 1 || cfg.ProviderMaxAttempts > 5 {
		return EmbeddingEvalConfig{}, errors.New("KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS must be between 1 and 5")
	}
	if cfg.ProviderRetryBase <= 0 || cfg.ProviderRetryBase > 10*time.Second {
		return EmbeddingEvalConfig{}, errors.New("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE must be positive and not exceed 10s")
	}
	if cfg.ProviderBatch < 1 || cfg.ProviderBatch > 100 {
		return EmbeddingEvalConfig{}, errors.New("KNOWLEDGE_EMBEDDING_BATCH must be between 1 and 100")
	}
	return cfg, nil
}
