package redis

import (
	"context"
	"fmt"

	redisclient "github.com/redis/go-redis/v9"
)

// Client wraps go-redis so callers depend on a small ping/close surface.
type Client struct {
	Client *redisclient.Client
}

// Open constructs the Redis client lazily. It deliberately does not ping at
// startup: under D11 an API process must still start and serve auth-first
// routes while Redis is temporarily unavailable. Monitoring reports the live
// Redis outage; readiness covers PostgreSQL and the required schema only.
func Open(ctx context.Context, redisURL string) (*Client, error) {
	options, err := redisclient.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse redis URL: %w", err)
	}
	return &Client{Client: redisclient.NewClient(options)}, nil
}

func (c *Client) Ping(ctx context.Context) error {
	return c.Client.Ping(ctx).Err()
}

func (c *Client) Close() error {
	return c.Client.Close()
}
