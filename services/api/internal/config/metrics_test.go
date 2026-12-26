package config

import (
	"strings"
	"testing"
)

func TestMetricsAddrConfigurationDefaultsParsingAndBounds(t *testing.T) {
	loaders := []struct {
		name  string
		load  func() (string, error)
		setup func(*testing.T)
	}{
		{
			name: "api worker",
			setup: func(t *testing.T) {
				baseWorkerEnv(t)
			},
			load: func() (string, error) {
				cfg, err := LoadWorker()
				return cfg.MetricsAddr, err
			},
		},
		{
			name: "knowledge worker",
			setup: func(t *testing.T) {
				clearWorkerRelatedEnv(t)
				t.Setenv("APP_ENV", "production")
				t.Setenv("DATABASE_URL", "postgres://worker:worker-pass@db.internal:5432/alulum")
			},
			load: func() (string, error) {
				cfg, err := LoadKnowledgeWorker()
				return cfg.MetricsAddr, err
			},
		},
		{
			name: "embedding worker",
			setup: func(t *testing.T) {
				clearWorkerRelatedEnv(t)
				t.Setenv("APP_ENV", "production")
				t.Setenv("DATABASE_URL", "postgres://embed:embed-pass@db.internal:5432/alulum")
			},
			load: func() (string, error) {
				cfg, err := LoadKnowledgeEmbeddingWorker()
				return cfg.MetricsAddr, err
			},
		},
	}
	for _, loader := range loaders {
		t.Run(loader.name, func(t *testing.T) {
			loader.setup(t)
			addr, err := loader.load()
			if err != nil {
				t.Fatal(err)
			}
			if addr != "" {
				t.Fatalf("default METRICS_ADDR = %q, want empty (disabled)", addr)
			}

			t.Setenv("METRICS_ADDR", " 127.0.0.1:9090 ")
			addr, err = loader.load()
			if err != nil {
				t.Fatal(err)
			}
			if addr != "127.0.0.1:9090" {
				t.Fatalf("parsed METRICS_ADDR = %q", addr)
			}

			for _, value := range []string{"9090", ":0", ":65536", ":abc", "localhost"} {
				t.Run("invalid "+value, func(t *testing.T) {
					loader.setup(t)
					t.Setenv("METRICS_ADDR", value)
					_, err := loader.load()
					if err == nil || !strings.Contains(err.Error(), "METRICS_ADDR") {
						t.Fatalf("expected METRICS_ADDR error for %q, got %v", value, err)
					}
				})
			}
		})
	}
}
