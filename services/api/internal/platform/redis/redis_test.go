package redis

import (
	"context"
	"testing"
	"time"
)

func TestOpenDoesNotRequireReachableRedis(t *testing.T) {
	client, err := Open(context.Background(), "redis://127.0.0.1:1/0")
	if err != nil {
		t.Fatalf("Open with unavailable Redis = %v, want lazy client", err)
	}
	if client == nil || client.Client == nil {
		t.Fatal("Open returned nil client")
	}
	defer client.Close()

	pingCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := client.Ping(pingCtx); err == nil {
		t.Fatal("Ping to closed port unexpectedly succeeded")
	}
}

func TestOpenRejectsUnparseableURL(t *testing.T) {
	if _, err := Open(context.Background(), "://not-a-url"); err == nil {
		t.Fatal("Open accepted malformed Redis URL")
	}
}
