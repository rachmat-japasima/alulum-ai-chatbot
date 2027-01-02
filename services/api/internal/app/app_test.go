package app

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	redisplatform "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/redis"
)

func closedLoopbackAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	return addr
}

func r2ConfigForTest(endpoint string) config.Config {
	return config.Config{
		KnowledgeStorageDriver:     "r2",
		KnowledgeR2Endpoint:        endpoint,
		KnowledgeR2Bucket:          "alulum-knowledge",
		KnowledgeR2Prefix:          "prod",
		KnowledgeR2Region:          "auto",
		KnowledgeR2AccessKeyID:     "access-key-id",
		KnowledgeR2SecretAccessKey: "secret-access-value",
		KnowledgeMaxFileBytes:      knowledge.DefaultMaxFileBytes,
	}
}

func TestNewFailsClosedWhenR2UnavailableAndCleansUp(t *testing.T) {
	sqlDB, err := sql.Open("postgres", "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	redisClient, err := redisplatform.Open(context.Background(), "redis://127.0.0.1:1/0")
	if err != nil {
		t.Fatal(err)
	}
	originalDatabase, originalRedis := openAppDatabase, openAppRedis
	t.Cleanup(func() {
		openAppDatabase, openAppRedis = originalDatabase, originalRedis
	})
	openAppDatabase = func(context.Context, string) (*database.Client, error) {
		return &database.Client{SQL: sqlDB}, nil
	}
	openAppRedis = func(context.Context, string) (*redisplatform.Client, error) {
		return redisClient, nil
	}

	cfg := r2ConfigForTest("http://" + closedLoopbackAddress(t))
	_, err = New(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if code, ok := knowledge.ErrorCodeOf(err); !ok || code != knowledge.CodeStorageUnavailable {
		t.Fatalf("expected storage unavailable startup error, got %v", err)
	}
	for _, secret := range []string{"alulum-knowledge", "access-key-id", "secret-access-value", "prod"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("startup error leaked %q: %v", secret, err)
		}
	}
	if pingErr := sqlDB.Ping(); pingErr == nil || !strings.Contains(pingErr.Error(), "closed") {
		t.Fatalf("database client was not closed: %v", pingErr)
	}
	if pingErr := redisClient.Client.Ping(context.Background()).Err(); pingErr == nil || !strings.Contains(pingErr.Error(), "closed") {
		t.Fatalf("redis client was not closed: %v", pingErr)
	}
}

func TestPrepareObjectStoreFSUnchangedAndR2CancelledFailsClosed(t *testing.T) {
	fsCfg := config.Config{KnowledgeStorageDriver: "fs", KnowledgeStorageLocalRoot: t.TempDir()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := prepareObjectStore(ctx, fsCfg); err != nil {
		t.Fatalf("fs startup must remain unchanged and not probe R2 check: %v", err)
	}

	_, err := prepareObjectStore(ctx, r2ConfigForTest("https://example.r2.cloudflarestorage.com"))
	if code, ok := knowledge.ErrorCodeOf(err); !ok || code != knowledge.CodeStorageUnavailable {
		t.Fatalf("expected cancelled r2 startup to fail closed, got %v", err)
	}
}

func TestIntakePolicyExposesConfiguredOCRPolicyTimeouts(t *testing.T) {
	cases := []struct {
		name        string
		provider    string
		tier        string
		pageTimeout time.Duration
		jobTimeout  time.Duration
		wantPageMS  int64
		wantJobMS   int64
	}{
		{"neuralwatt flex-35", config.OCRProviderNameNeuralwatt, config.OCRServiceTierFlex35, 6 * time.Minute, 60 * time.Minute, 360_000, 3_600_000},
		{"neuralwatt flex-10", config.OCRProviderNameNeuralwatt, config.OCRServiceTierFlex10, 2 * time.Minute, 60 * time.Minute, 120_000, 3_600_000},
		{"deepseek", config.OCRProviderNameDeepSeek, config.OCRServiceTierFlex35, 30 * time.Second, 10 * time.Minute, 30_000, 600_000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Config{
				KnowledgeMaxFileBytes:   knowledge.DefaultMaxFileBytes,
				KnowledgeOCREnabled:     false,
				KnowledgeOCRProvider:    tc.provider,
				KnowledgeOCRServiceTier: tc.tier,
				KnowledgeOCRPageTimeout: tc.pageTimeout,
				KnowledgeOCRJobTimeout:  tc.jobTimeout,
			}
			internalPolicy := intakePolicy(cfg)
			if internalPolicy.OCREnabled ||
				internalPolicy.OCRPageTimeout != tc.pageTimeout ||
				internalPolicy.OCRJobTimeout != tc.jobTimeout {
				t.Fatalf("intakePolicy = %+v", internalPolicy)
			}
			view := knowledge.NewIntakeService(nil, nil, internalPolicy).Policy()
			if view.OCREnabled || view.OCRPageTimeoutMS != tc.wantPageMS || view.OCRJobTimeoutMS != tc.wantJobMS {
				t.Fatalf("policy view = %+v, want page=%d job=%d", view, tc.wantPageMS, tc.wantJobMS)
			}
			if len(view.SupportedFormats) != 4 {
				t.Fatalf("disabled formats = %v", view.SupportedFormats)
			}
		})
	}
}
