package knowledge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
)

type fakeR2Object struct {
	store *fakeR2Client
	key   string
	data  []byte
	read  bool
}

func (o *fakeR2Object) Read(p []byte) (int, error) {
	if !o.read {
		o.read = true
		if o.store.objectReadErr != nil {
			return 0, o.store.objectReadErr
		}
	}
	if len(o.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, o.data)
	o.data = o.data[n:]
	return n, nil
}

func (o *fakeR2Object) Close() error { return nil }

func (o *fakeR2Object) Stat() (minio.ObjectInfo, error) {
	o.store.mu.Lock()
	defer o.store.mu.Unlock()
	o.store.statObjectCalls++
	if o.store.statObjectErr != nil {
		return minio.ObjectInfo{}, o.store.statObjectErr
	}
	obj, ok := o.store.objects[o.key]
	if !ok {
		return minio.ObjectInfo{}, minio.ErrorResponse{Code: minio.NoSuchKey, StatusCode: 404}
	}
	return minio.ObjectInfo{Key: o.key, Size: int64(len(obj)), LastModified: o.store.modified}, nil
}

type fakeR2Client struct {
	mu                sync.Mutex
	bucketExists      bool
	bucketExistsErr   error
	putErr            error
	statObjectErr     error
	getObjectErr      error
	removeErr         error
	objectReadErr     error
	objects           map[string][]byte
	lastPutOpts       minio.PutObjectOptions
	lastPutKey        string
	bucketExistsCalls int
	statObjectCalls   int
	removeCalls       int
	modified          time.Time
}

func newFakeR2Client() *fakeR2Client {
	return &fakeR2Client{
		bucketExists: true,
		objects:      map[string][]byte{},
		modified:     time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
	}
}

func (c *fakeR2Client) BucketExists(ctx context.Context, bucketName string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bucketExistsCalls++
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if c.bucketExistsErr != nil {
		return false, c.bucketExistsErr
	}
	return c.bucketExists, nil
}

func (c *fakeR2Client) PutObject(ctx context.Context, bucketName, objectName string, reader io.Reader, objectSize int64, opts minio.PutObjectOptions) (minio.UploadInfo, error) {
	data, readErr := io.ReadAll(reader)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastPutOpts = opts
	c.lastPutKey = objectName
	if err := ctx.Err(); err != nil {
		return minio.UploadInfo{}, err
	}
	if c.putErr != nil {
		return minio.UploadInfo{}, c.putErr
	}
	if readErr != nil {
		return minio.UploadInfo{}, readErr
	}
	if int64(len(data)) != objectSize {
		return minio.UploadInfo{}, io.ErrUnexpectedEOF
	}
	if _, exists := c.objects[objectName]; exists {
		return minio.UploadInfo{}, minio.ErrorResponse{Code: minio.PreconditionFailed, StatusCode: 412}
	}
	c.objects[objectName] = append([]byte(nil), data...)
	return minio.UploadInfo{Size: int64(len(data))}, nil
}

func (c *fakeR2Client) StatObject(ctx context.Context, bucketName, objectName string, opts minio.StatObjectOptions) (minio.ObjectInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.statObjectCalls++
	if err := ctx.Err(); err != nil {
		return minio.ObjectInfo{}, err
	}
	if c.statObjectErr != nil {
		return minio.ObjectInfo{}, c.statObjectErr
	}
	obj, ok := c.objects[objectName]
	if !ok {
		return minio.ObjectInfo{}, minio.ErrorResponse{Code: minio.NoSuchKey, StatusCode: 404}
	}
	return minio.ObjectInfo{Key: objectName, Size: int64(len(obj)), LastModified: c.modified}, nil
}

func (c *fakeR2Client) GetObject(ctx context.Context, bucketName, objectName string, opts minio.GetObjectOptions) (r2Object, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.getObjectErr != nil {
		return nil, c.getObjectErr
	}
	obj := c.objects[objectName]
	return &fakeR2Object{store: c, key: objectName, data: append([]byte(nil), obj...)}, nil
}

func (c *fakeR2Client) RemoveObject(ctx context.Context, bucketName, objectName string, opts minio.RemoveObjectOptions) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removeCalls++
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.removeErr != nil {
		return c.removeErr
	}
	delete(c.objects, objectName)
	return nil
}

func TestR2ObjectStoreLifecyclePrefixAndMissing(t *testing.T) {
	client := newFakeR2Client()
	store := newR2ObjectStore(client, "bucket", "tenant/knowledge", DefaultMaxFileBytes)
	ctx := context.Background()
	key := validStorageKey("txt")
	content := []byte("r2 source content")
	contentType := "text/plain"

	if err := store.Put(ctx, key, bytes.NewReader(content), int64(len(content)), contentType); err != nil {
		t.Fatal(err)
	}
	if client.lastPutKey != "tenant/knowledge/"+key {
		t.Fatalf("remote key = %q", client.lastPutKey)
	}
	if !client.lastPutOpts.DisableMultipart || !client.lastPutOpts.DisableContentSha256 {
		t.Fatalf("unexpected put options: %+v", client.lastPutOpts)
	}
	if got := client.lastPutOpts.Header().Get("If-None-Match"); got != "*" {
		t.Fatalf("If-None-Match = %q, want *", got)
	}
	if got := client.lastPutOpts.ContentType; got != contentType {
		t.Fatalf("content type = %q", got)
	}

	stat, err := store.Stat(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Key != key || stat.Size != int64(len(content)) || !stat.ModifiedTime.Equal(client.modified) {
		t.Fatalf("unexpected stat: %+v", stat)
	}

	reader, size, err := store.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if size != int64(len(content)) || !bytes.Equal(got, content) {
		t.Fatalf("read size=%d data=%q", size, got)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, store.Delete(ctx, key), CodeSourceObjectNotFound)
	_, _, err = store.Open(ctx, key)
	assertErrorCode(t, err, CodeSourceObjectNotFound)
	_, err = store.Stat(ctx, key)
	assertErrorCode(t, err, CodeSourceObjectNotFound)
}

func TestR2ObjectStoreConcurrentNoOverwrite(t *testing.T) {
	client := newFakeR2Client()
	store := newR2ObjectStore(client, "bucket", "", DefaultMaxFileBytes)
	key := validStorageKey("txt")
	content := []byte("first")
	const workers = 8
	var wg sync.WaitGroup
	results := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = store.Put(context.Background(), key, bytes.NewReader(content), int64(len(content)), "text/plain")
		}(i)
	}
	wg.Wait()
	successes := 0
	for _, err := range results {
		if err == nil {
			successes++
			continue
		}
		assertErrorCode(t, err, CodeStorageIntegrityError)
	}
	if successes != 1 {
		t.Fatalf("successful puts = %d, want 1", successes)
	}
}

func TestR2ObjectStoreSizeAndIntegrityErrors(t *testing.T) {
	client := newFakeR2Client()
	store := newR2ObjectStore(client, "bucket", "", DefaultMaxFileBytes)
	ctx := context.Background()
	key := validStorageKey("bin")

	short := []byte("short")
	for _, tc := range []struct {
		name string
		data []byte
		size int64
	}{
		{"short source", short, int64(len(short) + 1)},
		{"long source", short, int64(len(short) - 1)},
		{"zero size with bytes", short, 0},
		{"too large", short, DefaultMaxFileBytes + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := store.Put(ctx, key, bytes.NewReader(tc.data), tc.size, "application/octet-stream")
			assertErrorCode(t, err, CodeStorageIntegrityError)
		})
	}
	if _, exists := client.objects[key]; exists {
		t.Fatal("failed put stored an object")
	}

	if err := store.Put(ctx, key, bytes.NewReader(nil), 0, "application/octet-stream"); err != nil {
		t.Fatalf("zero-byte put failed: %v", err)
	}
	err := store.Put(ctx, key, bytes.NewReader(short), int64(len(short)), "application/octet-stream")
	assertErrorCode(t, err, CodeStorageIntegrityError)

	client.putErr = minio.ErrorResponse{Code: minio.Conflict, StatusCode: 409}
	assertErrorCode(t, store.Put(ctx, validStorageKey("bin"), bytes.NewReader(short), int64(len(short)), "application/octet-stream"), CodeStorageIntegrityError)
	client.putErr = minio.ErrorResponse{Code: minio.InvalidArgument, StatusCode: 400}
	assertErrorCode(t, store.Put(ctx, validStorageKey("bin"), bytes.NewReader(short), int64(len(short)), "application/octet-stream"), CodeStorageIntegrityError)
}

func TestR2ObjectStoreErrorMappingRedactionAndCancellation(t *testing.T) {
	client := newFakeR2Client()
	store := newR2ObjectStore(client, "secret-bucket", "secret-prefix", DefaultMaxFileBytes)
	ctx := context.Background()
	key := validStorageKey("txt")
	const raw = "raw secret endpoint https://r2.example.test secret-bucket secret-prefix access-key"
	networkErr := errors.New(raw)

	client.statObjectErr = minio.ErrorResponse{Code: minio.AccessDenied, StatusCode: 403}
	for _, op := range []func() error{
		func() error { _, err := store.Stat(ctx, key); return err },
		func() error { _, _, err := store.Open(ctx, key); return err },
		func() error { return store.Delete(ctx, key) },
	} {
		err := op()
		assertErrorCode(t, err, CodeStorageUnavailable)
		assertRedacted(t, err, raw, "secret-bucket", "secret-prefix", "access-key")
	}

	client.putErr = minio.ErrorResponse{Code: minio.InternalError, StatusCode: 500, Message: raw}
	err := store.Put(ctx, key, bytes.NewReader([]byte("data")), 4, "text/plain")
	assertErrorCode(t, err, CodeStorageUnavailable)
	assertRedacted(t, err, raw, "secret-bucket", "secret-prefix", "access-key")

	client.putErr = networkErr
	err = store.Put(ctx, key, bytes.NewReader([]byte("data")), 4, "text/plain")
	assertErrorCode(t, err, CodeStorageUnavailable)
	assertRedacted(t, err, raw, "secret-bucket", "secret-prefix", "access-key")

	client.putErr = nil
	client.statObjectErr = nil
	if err := store.Put(ctx, key, bytes.NewReader([]byte("data")), 4, "text/plain"); err != nil {
		t.Fatal(err)
	}
	client.objectReadErr = networkErr
	reader, _, err := store.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(reader)
	assertErrorCode(t, err, CodeStorageUnavailable)
	assertRedacted(t, err, raw, "secret-bucket", "secret-prefix", "access-key")

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	assertErrorCode(t, store.Put(canceled, key, bytes.NewReader([]byte("x")), 1, "text/plain"), CodeStorageUnavailable)
	_, _, err = store.Open(canceled, key)
	assertErrorCode(t, err, CodeStorageUnavailable)
	_, err = store.Stat(canceled, key)
	assertErrorCode(t, err, CodeStorageUnavailable)
	assertErrorCode(t, store.Delete(canceled, key), CodeStorageUnavailable)

	blockedCtx, blockedCancel := context.WithCancel(ctx)
	blockedCancel()
	assertErrorCode(t, store.Check(blockedCtx), CodeStorageUnavailable)
}

func TestR2ObjectStoreNoSuchBucketIsUnavailable(t *testing.T) {
	client := newFakeR2Client()
	store := newR2ObjectStore(client, "bucket", "", DefaultMaxFileBytes)
	client.statObjectErr = minio.ErrorResponse{Code: minio.NoSuchBucket, StatusCode: http.StatusNotFound}
	ctx := context.Background()
	key := validStorageKey("txt")
	_, err := store.Stat(ctx, key)
	assertErrorCode(t, err, CodeStorageUnavailable)
	_, _, err = store.Open(ctx, key)
	assertErrorCode(t, err, CodeStorageUnavailable)
	assertErrorCode(t, store.Delete(ctx, key), CodeStorageUnavailable)
	assertErrorCode(t, mapR2ReadError(minio.ErrorResponse{Code: minio.NoSuchBucket, StatusCode: http.StatusNotFound}, true), CodeStorageUnavailable)
	assertErrorCode(t, mapR2ReadError(minio.ErrorResponse{Code: "NoSuchObject", StatusCode: http.StatusNotFound}, true), CodeSourceObjectNotFound)
	assertErrorCode(t, mapR2ReadError(minio.ErrorResponse{StatusCode: http.StatusNotFound}, true), CodeSourceObjectNotFound)
}

func TestR2ObjectStoreReadOnlyHealthcheck(t *testing.T) {
	client := newFakeR2Client()
	store := newR2ObjectStore(client, "bucket", "", DefaultMaxFileBytes)
	if err := store.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if client.bucketExistsCalls != 1 || client.statObjectCalls != 0 || client.removeCalls != 0 || len(client.objects) != 0 {
		t.Fatalf("healthcheck was not read-only: exists=%d stat=%d remove=%d objects=%d",
			client.bucketExistsCalls, client.statObjectCalls, client.removeCalls, len(client.objects))
	}

	client.bucketExists = false
	assertErrorCode(t, store.Check(context.Background()), CodeStorageUnavailable)

	client.bucketExists = true
	client.bucketExistsErr = errors.New("secret endpoint unreachable")
	err := store.Check(context.Background())
	assertErrorCode(t, err, CodeStorageUnavailable)
	assertRedacted(t, err, "secret endpoint unreachable")
}

func TestR2StoreConfigValidation(t *testing.T) {
	base := R2StoreConfig{
		Endpoint: "https://acct.r2.cloudflarestorage.com", Bucket: "alulum-knowledge",
		Prefix: "prod/knowledge", Region: "auto", AccessKeyID: "access", SecretAccessKey: "secret",
	}
	if _, err := NewR2ObjectStore(base); err != nil {
		t.Fatalf("valid R2 config rejected: %v", err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*R2StoreConfig)
	}{
		{"missing endpoint", func(c *R2StoreConfig) { c.Endpoint = "" }},
		{"insecure remote endpoint", func(c *R2StoreConfig) { c.Endpoint = "http://r2.example.com" }},
		{"endpoint path", func(c *R2StoreConfig) { c.Endpoint = "https://r2.example.com/path" }},
		{"endpoint credentials", func(c *R2StoreConfig) { c.Endpoint = "https://user:pass@r2.example.com" }},
		{"invalid bucket", func(c *R2StoreConfig) { c.Bucket = "Bad_Bucket" }},
		{"traversal prefix", func(c *R2StoreConfig) { c.Prefix = "../other" }},
		{"absolute prefix", func(c *R2StoreConfig) { c.Prefix = "/prod" }},
		{"invalid region", func(c *R2StoreConfig) { c.Region = "auto/us" }},
		{"missing access key", func(c *R2StoreConfig) { c.AccessKeyID = "" }},
		{"missing secret", func(c *R2StoreConfig) { c.SecretAccessKey = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.mutate(&cfg)
			_, err := NewR2ObjectStore(cfg)
			if err == nil {
				t.Fatal("invalid R2 config accepted")
			}
			assertRedacted(t, err, "secret", "access", cfg.Endpoint)
		})
	}
}

func TestR2ObjectStoreRealClientConditionalPutAndHealthcheck(t *testing.T) {
	const conflictKey = "knowledge/11111111-1111-4111-8111-111111111111/22222222-2222-4222-8222-222222222222/v1/33333333-3333-4333-8333-333333333333.txt"
	var mu sync.Mutex
	var requests []string
	var body []byte
	var ifNoneMatch string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPut:
			ifNoneMatch = r.Header.Get("If-None-Match")
			body, _ = io.ReadAll(r.Body)
			if r.URL.Path == "/alulum-knowledge/prod/"+conflictKey {
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = w.Write([]byte(`<Error><Code>PreconditionFailed</Code><Message>secret-bucket-existing</Message></Error>`))
				return
			}
			w.Header().Set("ETag", `"abc123"`)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	store, err := NewR2ObjectStore(R2StoreConfig{
		Endpoint: server.URL, Bucket: "alulum-knowledge", Prefix: "prod",
		Region: "auto", AccessKeyID: "access-key-id", SecretAccessKey: "secret-access-value",
	})
	if err != nil {
		t.Fatal(err)
	}
	key := validStorageKey("txt")
	content := []byte("exact streamed bytes")
	if err := store.Put(context.Background(), key, bytes.NewReader(content), int64(len(content)), "text/plain"); err != nil {
		t.Fatalf("real client put failed: %v", err)
	}

	mu.Lock()
	if len(requests) == 0 || requests[0] != "PUT /alulum-knowledge/prod/"+key {
		mu.Unlock()
		t.Fatalf("requests = %v", requests)
	}
	if ifNoneMatch != "*" || !bytes.Equal(body, content) {
		mu.Unlock()
		t.Fatalf("If-None-Match=%q body=%q", ifNoneMatch, body)
	}
	mu.Unlock()

	if err := store.Check(context.Background()); err != nil {
		t.Fatalf("read-only check failed: %v", err)
	}
	mu.Lock()
	last := requests[len(requests)-1]
	mu.Unlock()
	if strings.TrimSuffix(last, "/") != "HEAD /alulum-knowledge" {
		t.Fatalf("healthcheck request = %q", last)
	}

	err = store.Put(context.Background(), conflictKey, bytes.NewReader(content), int64(len(content)), "text/plain")
	assertErrorCode(t, err, CodeStorageIntegrityError)
	assertRedacted(t, err, "secret-bucket-existing", "alulum-knowledge", "access-key-id", "secret-access-value")
}

func assertRedacted(t *testing.T, err error, values ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error")
	}
	message := err.Error()
	for _, value := range values {
		if value != "" && strings.Contains(message, value) {
			t.Fatalf("error %q leaked %q", message, value)
		}
	}
}
