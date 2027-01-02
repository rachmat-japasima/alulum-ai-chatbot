package config

import (
	"strings"
	"testing"
	"time"
)

func setNeuralwattEnabledEnv(t *testing.T) {
	t.Helper()
	t.Setenv("KNOWLEDGE_OCR_ENABLED", "true")
	t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
	t.Setenv("KNOWLEDGE_OCR_API_KEY", "local-test-only-not-a-real-ocr-key")
	t.Setenv("KNOWLEDGE_OCR_INPUT_USD_PER_MILLION", "0.15")
	t.Setenv("KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION", "0.015")
	t.Setenv("KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION", "0.60")
	t.Setenv("KNOWLEDGE_OCR_ENERGY_USD_PER_KWH", "10")
	t.Setenv("KNOWLEDGE_OCR_FLEX_MULTIPLIER", "0.65")
	t.Setenv("KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD", "100")
	t.Setenv("KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD", "0.0001")
}

func TestOCRProviderPolicySharedDefaultsAndValidation(t *testing.T) {
	cases := []struct {
		name       string
		env        map[string]string
		wantErr    string
		wantPolicy OCRProviderPolicy
	}{
		{
			name: "default DeepSeek",
			wantPolicy: OCRProviderPolicy{
				Provider: OCRProviderNameDeepSeek, ServiceTier: OCRServiceTierFlex35,
				PageTimeout: 30 * time.Second, JobTimeout: 10 * time.Minute,
			},
		},
		{
			name: "DeepSeek ignores invalid tier and model",
			env: map[string]string{
				"KNOWLEDGE_OCR_SERVICE_TIER": "bogus-tier",
				"KNOWLEDGE_OCR_MODEL":        "bogus-model",
			},
			wantPolicy: OCRProviderPolicy{
				Provider: OCRProviderNameDeepSeek, ServiceTier: OCRServiceTierFlex35,
				PageTimeout: 30 * time.Second, JobTimeout: 10 * time.Minute,
			},
		},
		{
			name: "DeepSeek accepts lower timeout bounds",
			env: map[string]string{
				"KNOWLEDGE_OCR_PAGE_TIMEOUT": "1s",
				"KNOWLEDGE_OCR_JOB_TIMEOUT":  "2s",
			},
			wantPolicy: OCRProviderPolicy{
				Provider: OCRProviderNameDeepSeek, ServiceTier: OCRServiceTierFlex35,
				PageTimeout: time.Second, JobTimeout: 2 * time.Second,
			},
		},
		{
			name: "NeuralWatt flex-35 defaults",
			env: map[string]string{
				"KNOWLEDGE_OCR_PROVIDER": "neuralwatt",
			},
			wantPolicy: OCRProviderPolicy{
				Provider: OCRProviderNameNeuralwatt, ServiceTier: OCRServiceTierFlex35,
				PageTimeout: 6 * time.Minute, JobTimeout: 60 * time.Minute,
			},
		},
		{
			name: "NeuralWatt flex-10 defaults",
			env: map[string]string{
				"KNOWLEDGE_OCR_PROVIDER":     "neuralwatt",
				"KNOWLEDGE_OCR_SERVICE_TIER": "flex-10",
			},
			wantPolicy: OCRProviderPolicy{
				Provider: OCRProviderNameNeuralwatt, ServiceTier: OCRServiceTierFlex10,
				PageTimeout: 2 * time.Minute, JobTimeout: 60 * time.Minute,
			},
		},
		{
			name: "NeuralWatt flex-35 lower bounds",
			env: map[string]string{
				"KNOWLEDGE_OCR_PROVIDER":     "neuralwatt",
				"KNOWLEDGE_OCR_PAGE_TIMEOUT": "5m30s",
				"KNOWLEDGE_OCR_JOB_TIMEOUT":  "5m30s",
			},
			wantPolicy: OCRProviderPolicy{
				Provider: OCRProviderNameNeuralwatt, ServiceTier: OCRServiceTierFlex35,
				PageTimeout: 5*time.Minute + 30*time.Second, JobTimeout: 5*time.Minute + 30*time.Second,
			},
		},
		{
			name: "NeuralWatt flex-35 upper bounds",
			env: map[string]string{
				"KNOWLEDGE_OCR_PROVIDER":     "neuralwatt",
				"KNOWLEDGE_OCR_PAGE_TIMEOUT": "10m",
				"KNOWLEDGE_OCR_JOB_TIMEOUT":  "120m",
			},
			wantPolicy: OCRProviderPolicy{
				Provider: OCRProviderNameNeuralwatt, ServiceTier: OCRServiceTierFlex35,
				PageTimeout: 10 * time.Minute, JobTimeout: 120 * time.Minute,
			},
		},
		{
			name: "NeuralWatt flex-10 bounds",
			env: map[string]string{
				"KNOWLEDGE_OCR_PROVIDER":     "neuralwatt",
				"KNOWLEDGE_OCR_SERVICE_TIER": "flex-10",
				"KNOWLEDGE_OCR_PAGE_TIMEOUT": "3m",
				"KNOWLEDGE_OCR_JOB_TIMEOUT":  "3m",
			},
			wantPolicy: OCRProviderPolicy{
				Provider: OCRProviderNameNeuralwatt, ServiceTier: OCRServiceTierFlex10,
				PageTimeout: 3 * time.Minute, JobTimeout: 3 * time.Minute,
			},
		},
		{name: "unknown provider", env: map[string]string{"KNOWLEDGE_OCR_PROVIDER": "other"}, wantErr: "KNOWLEDGE_OCR_PROVIDER"},
		{name: "speed model tier", env: map[string]string{"KNOWLEDGE_OCR_PROVIDER": "neuralwatt", "KNOWLEDGE_OCR_SERVICE_TIER": "flex-50"}, wantErr: "KNOWLEDGE_OCR_SERVICE_TIER"},
		{name: "NeuralWatt page too short flex-35", env: map[string]string{"KNOWLEDGE_OCR_PROVIDER": "neuralwatt", "KNOWLEDGE_OCR_PAGE_TIMEOUT": "5m29s"}, wantErr: "KNOWLEDGE_OCR_PAGE_TIMEOUT"},
		{name: "NeuralWatt page too long flex-35", env: map[string]string{"KNOWLEDGE_OCR_PROVIDER": "neuralwatt", "KNOWLEDGE_OCR_PAGE_TIMEOUT": "10m1s"}, wantErr: "KNOWLEDGE_OCR_PAGE_TIMEOUT"},
		{name: "NeuralWatt page too short flex-10", env: map[string]string{"KNOWLEDGE_OCR_PROVIDER": "neuralwatt", "KNOWLEDGE_OCR_SERVICE_TIER": "flex-10", "KNOWLEDGE_OCR_PAGE_TIMEOUT": "89s"}, wantErr: "KNOWLEDGE_OCR_PAGE_TIMEOUT"},
		{name: "NeuralWatt page too long flex-10", env: map[string]string{"KNOWLEDGE_OCR_PROVIDER": "neuralwatt", "KNOWLEDGE_OCR_SERVICE_TIER": "flex-10", "KNOWLEDGE_OCR_PAGE_TIMEOUT": "3m1s"}, wantErr: "KNOWLEDGE_OCR_PAGE_TIMEOUT"},
		{name: "NeuralWatt job shorter than page", env: map[string]string{"KNOWLEDGE_OCR_PROVIDER": "neuralwatt", "KNOWLEDGE_OCR_JOB_TIMEOUT": "2m"}, wantErr: "KNOWLEDGE_OCR_JOB_TIMEOUT"},
		{name: "NeuralWatt job too long", env: map[string]string{"KNOWLEDGE_OCR_PROVIDER": "neuralwatt", "KNOWLEDGE_OCR_JOB_TIMEOUT": "120m1s"}, wantErr: "KNOWLEDGE_OCR_JOB_TIMEOUT"},
		{name: "DeepSeek page too long", env: map[string]string{"KNOWLEDGE_OCR_PAGE_TIMEOUT": "31s"}, wantErr: "KNOWLEDGE_OCR_PAGE_TIMEOUT"},
		{name: "DeepSeek job too long", env: map[string]string{"KNOWLEDGE_OCR_JOB_TIMEOUT": "10m1s"}, wantErr: "KNOWLEDGE_OCR_JOB_TIMEOUT"},
		{name: "zero timeout", env: map[string]string{"KNOWLEDGE_OCR_PAGE_TIMEOUT": "0s"}, wantErr: "KNOWLEDGE_OCR_PAGE_TIMEOUT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			for k, v := range tc.env {
				env[k] = v
			}
			get := func(key string) string { return env[key] }
			got, err := LoadOCRProviderPolicy("test", get)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want mention of %s", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.wantPolicy {
				t.Fatalf("policy = %+v, want %+v", got, tc.wantPolicy)
			}
		})
	}
}

func TestAPIConfigLoadsSharedPolicyWithoutWorkerSecrets(t *testing.T) {
	clearOCRWorkerEnv(t)
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("KNOWLEDGE_OCR_ENABLED", "true")
	t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
	t.Setenv("KNOWLEDGE_OCR_SERVICE_TIER", "flex-10")
	t.Setenv("KNOWLEDGE_OCR_PAGE_TIMEOUT", "2m")
	t.Setenv("KNOWLEDGE_OCR_JOB_TIMEOUT", "50m")
	// No worker API key, base URL, rate card, or cap values are provided.
	cfg, err := Load()
	if err != nil {
		t.Fatalf("API load failed without worker secrets: %v", err)
	}
	if cfg.KnowledgeOCRProvider != OCRProviderNameNeuralwatt || cfg.KnowledgeOCRServiceTier != OCRServiceTierFlex10 ||
		cfg.KnowledgeOCRPageTimeout != 2*time.Minute || cfg.KnowledgeOCRJobTimeout != 50*time.Minute {
		t.Fatalf("API policy = %s/%s/%v/%v", cfg.KnowledgeOCRProvider, cfg.KnowledgeOCRServiceTier,
			cfg.KnowledgeOCRPageTimeout, cfg.KnowledgeOCRJobTimeout)
	}

	for _, key := range []string{"KNOWLEDGE_OCR_PROVIDER", "KNOWLEDGE_OCR_SERVICE_TIER", "KNOWLEDGE_OCR_PAGE_TIMEOUT", "KNOWLEDGE_OCR_JOB_TIMEOUT"} {
		t.Run("API rejects invalid "+key, func(t *testing.T) {
			clearOCRWorkerEnv(t)
			t.Setenv("REDIS_URL", "redis://localhost:6379/0")
			t.Setenv("KNOWLEDGE_OCR_ENABLED", "false")
			t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
			switch key {
			case "KNOWLEDGE_OCR_PROVIDER":
				t.Setenv(key, "future-v9")
			case "KNOWLEDGE_OCR_SERVICE_TIER":
				t.Setenv(key, "flex-50")
			case "KNOWLEDGE_OCR_PAGE_TIMEOUT":
				t.Setenv(key, "1s")
			case "KNOWLEDGE_OCR_JOB_TIMEOUT":
				t.Setenv(key, "1m")
			}
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("API Load error = %v, want mention of %s", err, key)
			}
		})
	}
}

func TestKnowledgeOCRWorkerNeuralwattConfigDefaultsAndFailClosed(t *testing.T) {
	t.Run("disabled NeuralWatt needs no key or caps", func(t *testing.T) {
		clearOCRWorkerEnv(t)
		t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
		cfg, err := LoadKnowledgeOCRWorker()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.OCREnabled || cfg.OCRProvider != OCRProviderNameNeuralwatt ||
			cfg.OCRServiceTier != OCRServiceTierFlex35 || cfg.OCRModel != OCRModelDeepSeekV41FlashFlex ||
			cfg.OCRBaseURL != "" || cfg.OCRAPIKey != "" || cfg.OCRPageTimeout != 6*time.Minute ||
			cfg.OCRJobTimeout != 60*time.Minute || cfg.OCRConcurrency != DefaultOCRNeuralwattConcurrency ||
			cfg.OCRMonthlyCostCapUSD != "" {
			t.Fatalf("disabled NeuralWatt config = %+v", cfg)
		}
	})

	t.Run("disabled NeuralWatt still rejects invalid provided values", func(t *testing.T) {
		cases := []struct {
			name string
			key  string
			val  string
		}{
			{"invalid input rate", "KNOWLEDGE_OCR_INPUT_USD_PER_MILLION", "abc"},
			{"exponent rate", "KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION", "1e-2"},
			{"negative cached rate", "KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION", "-0.1"},
			{"zero energy", "KNOWLEDGE_OCR_ENERGY_USD_PER_KWH", "0"},
			{"flex multiplier above one", "KNOWLEDGE_OCR_FLEX_MULTIPLIER", "1.01"},
			{"zero monthly cap", "KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD", "0"},
			{"invalid reservation", "KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD", "NaN"},
			{"invalid alert", "KNOWLEDGE_OCR_COST_ALERT_USD", "inf"},
			{"invalid model", "KNOWLEDGE_OCR_MODEL", "deepseek-v4.1-flash-flex-speed"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				clearOCRWorkerEnv(t)
				t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
				t.Setenv(tc.key, tc.val)
				if _, err := LoadKnowledgeOCRWorker(); err == nil || !strings.Contains(err.Error(), tc.key) {
					t.Fatalf("err = %v, want mention of %s", err, tc.key)
				}
			})
		}
	})

	t.Run("enabled NeuralWatt requires key and all caps", func(t *testing.T) {
		clearOCRWorkerEnv(t)
		t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
		t.Setenv("KNOWLEDGE_OCR_ENABLED", "true")
		if _, err := LoadKnowledgeOCRWorker(); err == nil || !strings.Contains(err.Error(), "KNOWLEDGE_OCR_API_KEY") {
			t.Fatalf("missing key err = %v", err)
		}
		t.Setenv("KNOWLEDGE_OCR_API_KEY", "local-test-only-not-a-real-ocr-key")
		for _, key := range []string{
			"KNOWLEDGE_OCR_INPUT_USD_PER_MILLION", "KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION",
			"KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION", "KNOWLEDGE_OCR_ENERGY_USD_PER_KWH",
			"KNOWLEDGE_OCR_FLEX_MULTIPLIER", "KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD",
			"KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD",
		} {
			t.Run("missing "+key, func(t *testing.T) {
				clearOCRWorkerEnv(t)
				t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
				t.Setenv("KNOWLEDGE_OCR_ENABLED", "true")
				t.Setenv("KNOWLEDGE_OCR_API_KEY", "local-test-only-not-a-real-ocr-key")
				// Set every required value except the one under test.
				t.Setenv("KNOWLEDGE_OCR_INPUT_USD_PER_MILLION", "0.15")
				t.Setenv("KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION", "0.015")
				t.Setenv("KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION", "0.60")
				t.Setenv("KNOWLEDGE_OCR_ENERGY_USD_PER_KWH", "10")
				t.Setenv("KNOWLEDGE_OCR_FLEX_MULTIPLIER", "0.65")
				t.Setenv("KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD", "100")
				t.Setenv("KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD", "0.0001")
				t.Setenv(key, "")
				if _, err := LoadKnowledgeOCRWorker(); err == nil || !strings.Contains(err.Error(), key) {
					t.Fatalf("err = %v, want mention of %s", err, key)
				}
			})
		}
	})

	t.Run("enabled NeuralWatt local fake provider config", func(t *testing.T) {
		clearOCRWorkerEnv(t)
		setNeuralwattEnabledEnv(t)
		t.Setenv("KNOWLEDGE_OCR_BASE_URL", "http://127.0.0.1:18082")
		t.Setenv("KNOWLEDGE_OCR_SERVICE_TIER", "flex-10")
		t.Setenv("KNOWLEDGE_OCR_PAGE_TIMEOUT", "2m")
		t.Setenv("KNOWLEDGE_OCR_JOB_TIMEOUT", "50m")
		t.Setenv("KNOWLEDGE_OCR_CONCURRENCY", "3")
		t.Setenv("KNOWLEDGE_OCR_MAX_RESPONSE_BYTES", "1048576")
		t.Setenv("KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS", "1024")
		t.Setenv("KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES", "1048576")
		t.Setenv("KNOWLEDGE_OCR_COST_ALERT_USD", "80")
		cfg, err := LoadKnowledgeOCRWorker()
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.OCREnabled || cfg.OCRProvider != OCRProviderNameNeuralwatt || cfg.OCRServiceTier != OCRServiceTierFlex10 ||
			cfg.OCRBaseURL != "http://127.0.0.1:18082" || cfg.OCRModel != OCRModelDeepSeekV41FlashFlex ||
			cfg.OCRConcurrency != 3 || cfg.OCRPageTimeout != 2*time.Minute || cfg.OCRJobTimeout != 50*time.Minute ||
			cfg.OCRMaxResponseBytes != 1048576 || cfg.OCRMaxOutputTokens != 1024 || cfg.OCRInlineImageMaxBytes != 1048576 ||
			cfg.OCRInputUSDPerMillion != "0.15" || cfg.OCRCachedInputUSDPerMillion != "0.015" ||
			cfg.OCROutputUSDPerMillion != "0.60" || cfg.OCREnergyUSDPerKWh != "10" ||
			cfg.OCRFlexMultiplier != "0.65" || cfg.OCRMonthlyCostCapUSD != "100" ||
			cfg.OCRPageCostReservationUSD != "0.0001" || cfg.OCRCostAlertUSD != "80" {
			t.Fatalf("enabled NeuralWatt config = %+v", cfg)
		}
	})

	t.Run("cross-provider and loopback environment rules", func(t *testing.T) {
		clearOCRWorkerEnv(t)
		t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
		t.Setenv("KNOWLEDGE_OCR_BASE_URL", "https://api.deepseek.com")
		if _, err := LoadKnowledgeOCRWorker(); err == nil || !strings.Contains(err.Error(), "KNOWLEDGE_OCR_BASE_URL") {
			t.Fatalf("cross-provider host err = %v", err)
		}
		clearOCRWorkerEnv(t)
		t.Setenv("KNOWLEDGE_OCR_PROVIDER", "deepseek")
		t.Setenv("KNOWLEDGE_OCR_BASE_URL", "https://api.neuralwatt.com")
		if _, err := LoadKnowledgeOCRWorker(); err == nil || !strings.Contains(err.Error(), "KNOWLEDGE_OCR_BASE_URL") {
			t.Fatalf("DeepSeek accepted NeuralWatt host: %v", err)
		}
		clearOCRWorkerEnv(t)
		t.Setenv("APP_ENV", "production")
		t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
		t.Setenv("KNOWLEDGE_OCR_BASE_URL", "http://127.0.0.1:18082")
		if _, err := LoadKnowledgeOCRWorker(); err == nil || !strings.Contains(err.Error(), "KNOWLEDGE_OCR_BASE_URL") {
			t.Fatalf("production loopback err = %v", err)
		}
		clearOCRWorkerEnv(t)
		t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
		t.Setenv("KNOWLEDGE_OCR_BASE_URL", "http://localhost:18082")
		if _, err := LoadKnowledgeOCRWorker(); err != nil {
			t.Fatalf("local/test loopback rejected: %v", err)
		}
	})

	t.Run("concurrency bounds per provider", func(t *testing.T) {
		clearOCRWorkerEnv(t)
		t.Setenv("KNOWLEDGE_OCR_PROVIDER", "neuralwatt")
		t.Setenv("KNOWLEDGE_OCR_CONCURRENCY", "5")
		if _, err := LoadKnowledgeOCRWorker(); err == nil || !strings.Contains(err.Error(), "KNOWLEDGE_OCR_CONCURRENCY") {
			t.Fatalf("NeuralWatt concurrency 5 err = %v", err)
		}
		clearOCRWorkerEnv(t)
		t.Setenv("KNOWLEDGE_OCR_CONCURRENCY", "2")
		cfg, err := LoadKnowledgeOCRWorker()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.OCRProvider != OCRProviderNameDeepSeek || cfg.OCRConcurrency != 2 ||
			cfg.OCRPageTimeout != 30*time.Second || cfg.OCRJobTimeout != 10*time.Minute ||
			cfg.OCRFlexMultiplier != "" || cfg.OCRMonthlyCostCapUSD != "" {
			t.Fatalf("DeepSeek config = %+v", cfg)
		}
	})
}
