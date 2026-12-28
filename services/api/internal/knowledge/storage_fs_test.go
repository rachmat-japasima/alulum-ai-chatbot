package knowledge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	apiconfig "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
)

func TestFSObjectStoreLifecycleAndAtomicVisibility(t *testing.T) {
	root := filepath.Join(t.TempDir(), "knowledge-root")
	store, err := NewFSObjectStore(root)
	if err != nil {
		t.Fatal(err)
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if rootInfo.Mode().Perm() != 0o750 {
		t.Fatalf("root mode = %o, want 750", rootInfo.Mode().Perm())
	}

	key := validStorageKey("txt")
	content := []byte("source content")
	if err := store.Put(context.Background(), key, bytes.NewReader(content), int64(len(content)), "text/plain"); err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Stat(store.pathForTest(t, key))
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o640 {
		t.Fatalf("object mode = %o, want 640", fileInfo.Mode().Perm())
	}

	stat, err := store.Stat(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Key != key || stat.Size != int64(len(content)) || !stat.Mode.IsRegular() {
		t.Fatalf("unexpected stat: %+v", stat)
	}
	reader, size, err := store.Open(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil || size != int64(len(content)) || !bytes.Equal(opened, content) {
		t.Fatalf("opened object = %q size=%d err=%v", opened, size, err)
	}

	if err := store.Put(context.Background(), key, bytes.NewReader(content), int64(len(content)), "text/plain"); err == nil {
		t.Fatal("immutable key overwrite was accepted")
	} else {
		assertErrorCode(t, err, CodeStorageIntegrityError)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	atomicKey := validStorageKey("txt")
	result := make(chan error, 1)
	go func() {
		result <- store.Put(context.Background(), atomicKey, &blockingReader{started: started, release: release}, 1, "text/plain")
	}()
	<-started
	if _, err := store.Stat(context.Background(), atomicKey); err == nil {
		t.Fatal("temporary object became visible before atomic commit")
	} else {
		assertErrorCode(t, err, CodeSourceObjectNotFound)
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(context.Background(), atomicKey); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(context.Background(), atomicKey); err == nil {
		t.Fatal("missing delete was accepted")
	} else {
		assertErrorCode(t, err, CodeSourceObjectNotFound)
		if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), atomicKey) {
			t.Fatalf("storage error exposed a path or key: %v", err)
		}
	}
}

func TestFSObjectStoreRejectsTraversalAndCleansPartialUpload(t *testing.T) {
	root := t.TempDir()
	store, err := NewFSObjectStore(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"",
		"knowledge/../escape.txt",
		"knowledge/not-a-uuid/not-a-uuid/v1/not-a-uuid.txt",
		"knowledge/" + uuid.NewString() + "/" + uuid.NewString() + "/v1/" + uuid.NewString() + "/extra.txt",
		"knowledge/" + uuid.NewString() + "/" + uuid.NewString() + "/v1/" + uuid.NewString() + ".TXT",
	} {
		t.Run(key, func(t *testing.T) {
			if err := ValidateObjectKey(key); err == nil {
				t.Fatal("invalid key was accepted")
			} else {
				assertErrorCode(t, err, CodeInvalidStorageKey)
			}
		})
	}

	key := validStorageKey("txt")
	err = store.Put(context.Background(), key, strings.NewReader("short"), 10, "text/plain")
	if err == nil {
		t.Fatal("short source was accepted")
	}
	assertErrorCode(t, err, CodeStorageIntegrityError)
	var files []string
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("partial upload or temporary file survived: %v", files)
	}
}

func TestFSObjectStoreConcurrentPublicationHasOneWinner(t *testing.T) {
	store, err := NewFSObjectStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := validStorageKey("txt")
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, content := range []string{"first", "other"} {
		go func(content string) {
			<-start
			results <- store.Put(context.Background(), key, strings.NewReader(content), int64(len(content)), "text/plain")
		}(content)
	}
	close(start)
	var successes, conflicts int
	for index := 0; index < 2; index++ {
		err := <-results
		if err == nil {
			successes++
			continue
		}
		if code, ok := ErrorCodeOf(err); ok && code == CodeStorageIntegrityError {
			conflicts++
			continue
		}
		t.Fatalf("unexpected concurrent put error: %v", err)
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent publication successes=%d conflicts=%d, want 1/1", successes, conflicts)
	}
}

func TestFSObjectStoreCancellationAndMissingObjects(t *testing.T) {
	store, err := NewFSObjectStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	key := validStorageKey("pdf")
	if err := store.Put(cancelled, key, strings.NewReader("x"), 1, "application/pdf"); err == nil {
		t.Fatal("cancelled put was accepted")
	} else {
		assertErrorCode(t, err, CodeStorageUnavailable)
	}
	if _, _, err := store.Open(context.Background(), key); err == nil {
		t.Fatal("missing open was accepted")
	} else {
		assertErrorCode(t, err, CodeSourceObjectNotFound)
	}
	if _, err := store.Stat(context.Background(), key); err == nil {
		t.Fatal("missing stat was accepted")
	} else {
		assertErrorCode(t, err, CodeSourceObjectNotFound)
	}
}

func TestIntakePolicyExactBoundaries(t *testing.T) {
	policy := DefaultIntakePolicy()
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	if policy.MaxFileBytes != 25_000_000 || policy.MaxMultipartRequestBytes != 27_000_000 {
		t.Fatalf("unexpected upload policy: %+v", policy)
	}
	if policy.MaxExtractionBytes != 5_242_880 || policy.MaxExtractionRunes != 1_200_000 {
		t.Fatalf("unexpected extraction policy: %+v", policy)
	}
	if policy.MaxExtractionJSONBytes != 12_582_912 || policy.MaxChunkRunes != 1200 || policy.MaxChunks != 1000 {
		t.Fatalf("unexpected extraction and chunk policy: %+v", policy)
	}
	if policy.MaxUploadAttempts != 3 || policy.BodyReadTimeout != 120*time.Second || policy.IdempotencyInProgressTTL != 130*time.Second {
		t.Fatalf("unexpected intake timeout policy: %+v", policy)
	}
	if err := policy.ValidateUploadFileSize(25_000_000); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, policy.ValidateUploadFileSize(25_000_001), CodeFileTooLarge)
	if err := policy.ValidateMultipartSize(27_000_000); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, policy.ValidateMultipartSize(27_000_001), CodeRequestTooLarge)
}

func TestKnowledgeConfigDefaultsAndValidation(t *testing.T) {
	setKnowledgeConfigBase(t)
	for _, key := range []string{
		"KNOWLEDGE_STORAGE_DRIVER", "KNOWLEDGE_STORAGE_LOCAL_ROOT",
		"KNOWLEDGE_R2_ENDPOINT", "KNOWLEDGE_R2_BUCKET", "KNOWLEDGE_R2_PREFIX", "KNOWLEDGE_R2_REGION",
		"KNOWLEDGE_R2_ACCESS_KEY_ID", "KNOWLEDGE_R2_SECRET_ACCESS_KEY",
		"KNOWLEDGE_MAX_FILE_BYTES", "KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES",
		"KNOWLEDGE_MAX_EXTRACTION_BYTES", "KNOWLEDGE_MAX_EXTRACTION_RUNES",
		"KNOWLEDGE_MAX_EXTRACTION_JSON_BYTES", "KNOWLEDGE_MAX_UPLOAD_ATTEMPTS",
		"KNOWLEDGE_MAX_CHUNK_RUNES", "KNOWLEDGE_MAX_CHUNKS",
		"KNOWLEDGE_MAX_DOCX_ENTRIES", "KNOWLEDGE_MAX_DOCX_ENTRY_BYTES",
		"KNOWLEDGE_MAX_DOCX_TOTAL_BYTES", "KNOWLEDGE_BODY_READ_TIMEOUT",
		"KNOWLEDGE_JOB_ATTENTION_AFTER", "KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL",
	} {
		t.Setenv(key, "")
	}
	cfg, err := apiconfig.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.KnowledgeStorageDriver != "fs" || cfg.KnowledgeStorageLocalRoot != "/var/lib/alulum/knowledge" {
		t.Fatalf("unexpected storage defaults: %+v", cfg)
	}
	if cfg.KnowledgeMaxFileBytes != 25_000_000 || cfg.KnowledgeMaxMultipartRequestBytes != 27_000_000 {
		t.Fatalf("unexpected upload defaults: %+v", cfg)
	}
	if cfg.KnowledgeMaxExtractionBytes != 5_242_880 || cfg.KnowledgeMaxExtractionRunes != 1_200_000 {
		t.Fatalf("unexpected extraction defaults: %+v", cfg)
	}
	if cfg.KnowledgeMaxExtractionJSONBytes != 12_582_912 || cfg.KnowledgeMaxChunkRunes != 1200 || cfg.KnowledgeMaxChunks != 1000 {
		t.Fatalf("unexpected extraction and chunk defaults: %+v", cfg)
	}
	if cfg.KnowledgeBodyReadTimeout != 120*time.Second || cfg.KnowledgeIdempotencyInProgressTTL != 130*time.Second {
		t.Fatalf("unexpected timeout defaults: %+v", cfg)
	}

	for _, test := range []struct {
		name  string
		key   string
		value string
	}{
		{"unknown driver", "KNOWLEDGE_STORAGE_DRIVER", "s3"},
		{"relative root", "KNOWLEDGE_STORAGE_LOCAL_ROOT", "relative/path"},
		{"invalid cap", "KNOWLEDGE_MAX_FILE_BYTES", "0"},
		{"multipart not larger", "KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES", "25000000"},
		{"too many attempts", "KNOWLEDGE_MAX_UPLOAD_ATTEMPTS", "4"},
		{"TTL has no commit allowance", "KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL", "129s"},
	} {
		t.Run(test.name, func(t *testing.T) {
			setKnowledgeConfigBase(t)
			t.Setenv(test.key, test.value)
			if _, err := apiconfig.Load(); err == nil {
				t.Fatal("invalid knowledge configuration was accepted")
			}
		})
	}
}

func setKnowledgeConfigBase(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AUTH_MODE", "disabled")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "")
	t.Setenv("AUTH_DEV_USER_ID", "")
	t.Setenv("AGENT_RUNTIME_URL", "")
	t.Setenv("AGENT_RUNTIME_SERVICE_TOKEN", "")
	t.Setenv("AGENT_GO_INTERNAL_TOKEN", "")
	t.Setenv("LOG_LEVEL", "info")
}

func validStorageKey(extension string) string {
	return "knowledge/" + uuid.NewString() + "/" + uuid.NewString() + "/v1/" + uuid.NewString() + "." + extension
}

func (s *FSObjectStore) pathForTest(t *testing.T, key string) string {
	t.Helper()
	value, err := s.path(key)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func assertErrorCode(t *testing.T, err error, want ErrorCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("error is nil, want %s", want)
	}
	got, ok := ErrorCodeOf(err)
	if !ok || got != want {
		t.Fatalf("error code = %q ok=%t, want %q: %v", got, ok, want, err)
	}
}

type blockingReader struct {
	started chan<- struct{}
	release <-chan struct{}
	reads   int
	mu      sync.Mutex
}

func (r *blockingReader) Read(buffer []byte) (int, error) {
	r.mu.Lock()
	if r.reads > 0 {
		r.mu.Unlock()
		return 0, io.EOF
	}
	r.reads++
	r.mu.Unlock()
	close(r.started)
	<-r.release
	if len(buffer) == 0 {
		return 0, nil
	}
	buffer[0] = 'x'
	return 1, nil
}

func TestStorageErrorDoesNotExposeFilesystemCause(t *testing.T) {
	store, err := NewFSObjectStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.Open(context.Background(), validStorageKey("txt"))
	if err == nil {
		t.Fatal("expected missing object error")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing-object cause should remain available internally")
	}
}
