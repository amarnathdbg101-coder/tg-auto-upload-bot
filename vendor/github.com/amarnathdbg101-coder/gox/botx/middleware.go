package botx

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"runtime/debug"
	"sync"
	"time"
)

// Recover handler ke andar aane wale panics ko catch karta hai taaki bot process crash na ho.
func Recover(logger *slog.Logger) Middleware {
	if logger == nil {
		logger = slog.Default()
	}
	return func(next Handler) Handler {
		return func(ctx context.Context, c *Ctx) (err error) {
			defer func() {
				if rec := recover(); rec != nil {
					logger.Error("botx panic recovered",
						"panic", rec,
						"user_id", c.Update.UserID,
						"chat_id", c.Update.ChatID,
						"command", c.Command,
						"stack", string(debug.Stack()),
					)
					err = fmt.Errorf("botx: handler panicked: %v", rec)
				}
			}()
			return next(ctx, c)
		}
	}
}

// Logger har bot update (user_id, command, latency_ms, error) ko structured slog me log karta hai.
func Logger(logger *slog.Logger) Middleware {
	if logger == nil {
		logger = slog.Default()
	}
	return func(next Handler) Handler {
		return func(ctx context.Context, c *Ctx) error {
			start := time.Now()
			err := next(ctx, c)
			attrs := []any{
				"update_id", c.Update.UpdateID,
				"user_id", c.Update.UserID,
				"chat_id", c.Update.ChatID,
				"command", c.Command,
				"is_callback", c.Update.IsCallback,
				"duration_ms", time.Since(start).Milliseconds(),
			}
			if err != nil {
				logger.Error("bot update failed", append(attrs, "err", err)...)
			} else {
				logger.Info("bot update handled", attrs...)
			}
			return err
		}
	}
}

// Deduplicate duplicate UpdateIDs (e.g. webhook retries) ko O(1) me skip karta hai.
func Deduplicate(ttl time.Duration) Middleware {
	dedup := NewDeduplicator(ttl)
	return func(next Handler) Handler {
		return func(ctx context.Context, c *Ctx) error {
			if dedup.SeenOrMark(c.Update.UpdateID) {
				return nil
			}
			return next(ctx, c)
		}
	}
}

// AdminOnly sirf allowed admin user IDs ko handler chalane deta hai; baaki sabko politely reject karta hai.
func AdminOnly(adminIDs ...int64) Middleware {
	allowed := make(map[int64]struct{}, len(adminIDs))
	for _, id := range adminIDs {
		allowed[id] = struct{}{}
	}
	return func(next Handler) Handler {
		return func(ctx context.Context, c *Ctx) error {
			if _, ok := allowed[c.Update.UserID]; !ok {
				_ = c.Reply(ctx, "Unauthorized: admin access required.")
				return nil
			}
			return next(ctx, c)
		}
	}
}

type userBucket struct {
	tokens   float64
	lastSeen time.Time
}

// RateLimit per-UserID Token Bucket anti-spam middleware hai (bounded O(1) cleanup).
func RateLimit(rps float64, burst int, onLimited ...func(ctx context.Context, c *Ctx) error) Middleware {
	if rps <= 0 {
		rps = 2
	}
	if burst <= 0 {
		burst = 5
	}
	burstFloat := float64(burst)
	const ttl = 5 * time.Minute

	var (
		mu          sync.Mutex
		buckets     = make(map[int64]*userBucket)
		lastCleanup = time.Now()
	)

	var limitedFn func(context.Context, *Ctx) error
	if len(onLimited) > 0 && onLimited[0] != nil {
		limitedFn = onLimited[0]
	}

	return func(next Handler) Handler {
		return func(ctx context.Context, c *Ctx) error {
			now := time.Now()
			mu.Lock()
			if now.Sub(lastCleanup) >= ttl {
				checked := 0
				for uid, b := range buckets {
					if now.Sub(b.lastSeen) >= ttl {
						delete(buckets, uid)
					}
					checked++
					if checked >= 64 {
						break
					}
				}
				lastCleanup = now
			}

			b, ok := buckets[c.Update.UserID]
			if !ok {
				b = &userBucket{tokens: burstFloat, lastSeen: now}
				buckets[c.Update.UserID] = b
			} else {
				elapsed := now.Sub(b.lastSeen).Seconds()
				b.tokens = math.Min(burstFloat, b.tokens+elapsed*rps)
				b.lastSeen = now
			}

			allowed := b.tokens >= 1
			if allowed {
				b.tokens -= 1
			}
			mu.Unlock()

			if !allowed {
				if limitedFn != nil {
					return limitedFn(ctx, c)
				}
				_ = c.Reply(ctx, "Too many requests. Please slow down.")
				return nil
			}
			return next(ctx, c)
		}
	}
}
