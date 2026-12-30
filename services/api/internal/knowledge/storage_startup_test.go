package knowledge

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type startupCheckStore struct {
	check func(context.Context) error
}

func (s startupCheckStore) Put(context.Context, string, io.Reader, int64, string) error {
	return nil
}

func (s startupCheckStore) Open(context.Context, string) (io.ReadCloser, int64, error) {
	return io.NopCloser(strings.NewReader("")), 0, nil
}

func (s startupCheckStore) Stat(context.Context, string) (ObjectStat, error) {
	return ObjectStat{}, nil
}

func (s startupCheckStore) Check(ctx context.Context) error {
	if s.check == nil {
		return nil
	}
	return s.check(ctx)
}

type uncheckableStore struct{}

func (uncheckableStore) Put(context.Context, string, io.Reader, int64, string) error { return nil }

func (uncheckableStore) Open(context.Context, string) (io.ReadCloser, int64, error) {
	return io.NopCloser(strings.NewReader("")), 0, nil
}

func (uncheckableStore) Stat(context.Context, string) (ObjectStat, error) {
	return ObjectStat{}, nil
}

func TestCheckObjectStoreStartupFailsClosed(t *testing.T) {
	t.Run("unavailable storage is redacted", func(t *testing.T) {
		err := CheckObjectStoreStartup(context.Background(), startupCheckStore{check: func(context.Context) error {
			return errors.New("secret-endpoint-bucket-access-key")
		}}, time.Second)
		assertErrorCode(t, err, CodeStorageUnavailable)
		assertRedacted(t, err, "secret-endpoint-bucket-access-key")
	})

	t.Run("store without health check fails closed", func(t *testing.T) {
		err := CheckObjectStoreStartup(context.Background(), uncheckableStore{}, time.Second)
		assertErrorCode(t, err, CodeStorageUnavailable)
	})

	t.Run("already cancelled context fails closed without probing", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		called := false
		err := CheckObjectStoreStartup(ctx, startupCheckStore{check: func(context.Context) error {
			called = true
			return nil
		}}, time.Second)
		assertErrorCode(t, err, CodeStorageUnavailable)
		if called {
			t.Fatal("check ran with a cancelled startup context")
		}
	})

	t.Run("hanging check is bounded by timeout", func(t *testing.T) {
		var deadlineSet bool
		start := time.Now()
		err := CheckObjectStoreStartup(context.Background(), startupCheckStore{check: func(ctx context.Context) error {
			_, deadlineSet = ctx.Deadline()
			<-ctx.Done()
			return ctx.Err()
		}}, 25*time.Millisecond)
		assertErrorCode(t, err, CodeStorageUnavailable)
		if !deadlineSet {
			t.Fatal("startup check context had no deadline")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("startup check was not bounded: %s", elapsed)
		}
	})

	t.Run("successful check passes", func(t *testing.T) {
		var deadline time.Time
		err := CheckObjectStoreStartup(context.Background(), startupCheckStore{check: func(ctx context.Context) error {
			deadline, _ = ctx.Deadline()
			return nil
		}}, time.Second)
		if err != nil || deadline.IsZero() {
			t.Fatalf("expected bounded successful check, err=%v deadline=%v", err, deadline)
		}
	})

	t.Run("transient failure retries then succeeds within budget", func(t *testing.T) {
		calls := 0
		start := time.Now()
		err := CheckObjectStoreStartup(context.Background(), startupCheckStore{check: func(ctx context.Context) error {
			calls++
			if err := ctx.Err(); err != nil {
				return err
			}
			if calls < 2 {
				return errors.New("transient cold-start failure")
			}
			return nil
		}}, 2*time.Second)
		if err != nil {
			t.Fatalf("transient failure did not recover: %v", err)
		}
		if calls != 2 {
			t.Fatalf("check calls = %d want 2", calls)
		}
		if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
			t.Fatalf("transient recovery exceeded bounded budget: %s", elapsed)
		}
	})

	t.Run("persistent failure retries boundedly and fails closed redacted", func(t *testing.T) {
		calls := 0
		start := time.Now()
		err := CheckObjectStoreStartup(context.Background(), startupCheckStore{check: func(context.Context) error {
			calls++
			return errors.New("endpoint=https://secret.r2.example bucket=secret-bucket access-key=secret-key")
		}}, 2*time.Second)
		assertErrorCode(t, err, CodeStorageUnavailable)
		assertRedacted(t, err, "secret.r2.example", "secret-bucket", "secret-key")
		if calls != objectStoreStartupAttempts {
			t.Fatalf("persistent failure calls = %d want %d", calls, objectStoreStartupAttempts)
		}
		if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
			t.Fatalf("persistent failure exceeded bounded budget: %s", elapsed)
		}
	})

	t.Run("cancellation stops retries promptly", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		start := time.Now()
		err := CheckObjectStoreStartup(ctx, startupCheckStore{check: func(context.Context) error {
			calls++
			cancel()
			return errors.New("transient failure")
		}}, 5*time.Second)
		assertErrorCode(t, err, CodeStorageUnavailable)
		if calls != 1 {
			t.Fatalf("check calls after cancellation = %d want 1", calls)
		}
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Fatalf("cancellation was not prompt: %s", elapsed)
		}
	})
}
