// Package events owns Redis: the scheduler event queue and pub/sub for websocket
// fanout (BACKEND_SPEC §1, SYSTEM_ARCHITECTURE §6). Redis holds only transient
// state — it is always safe to flush; durable truth lives in Postgres.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Bus wraps the Redis client. Queue/pub-sub methods land here in Phase 2
// (sim scheduler events) — Phase 0 only needs connect + ping.
type Bus struct {
	client *redis.Client
}

// Connect dials Redis with retries (compose start-order race, same as Postgres).
func Connect(ctx context.Context, url string) (*Bus, error) {
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	client := redis.NewClient(opt)

	deadline := time.Now().Add(60 * time.Second)
	for {
		if err = client.Ping(ctx).Err(); err == nil {
			return &Bus{client: client}, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("connect redis: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// Ping reports Redis liveness (used by /api/health).
func (b *Bus) Ping(ctx context.Context) error { return b.client.Ping(ctx).Err() }

// PublishEvent publishes a sim event onto the session's channel
// (SIMULATION_ENGINE §2.4: events flow through Redis so controller execution
// and WS fanout are observable/decoupled). Transient only — safe to lose.
func (b *Bus) PublishEvent(ctx context.Context, sessionID string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return b.client.Publish(ctx, "opsim:events:"+sessionID, raw).Err()
}

// Close releases the client.
func (b *Bus) Close() error { return b.client.Close() }
