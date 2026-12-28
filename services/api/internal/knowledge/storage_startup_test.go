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
}
