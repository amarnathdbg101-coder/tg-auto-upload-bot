package mwx

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	rateLimitShards    = 64 // Power-of-2 shards: O(1) bitmask (hash & 63) for low lock contention
	rateLimitSweepMax  = 64 // Bounded O(1) eviction per sweep so latency never spikes to O(N)
)

type rateLimitConfig struct {
	rps        float64
	burst      int
	ttl        time.Duration
	keyFunc    func(*http.Request) string
	onRejected func(w http.ResponseWriter, r *http.Request, retryAfter time.Duration)
}

// RateLimitOption RateLimit middleware ko customize karta hai.
type RateLimitOption func(*rateLimitConfig)

// WithRate requests per second (rps) aur burst capacity set karta hai (default: 100 rps, burst 200).
func WithRate(rps float64, burst int) RateLimitOption {
	return func(c *rateLimitConfig) {
		if rps > 0 {
			c.rps = rps
		}
		if burst > 0 {
			c.burst = burst
		}
	}
}

// WithKeyFunc rate-limit bucket key choose karta hai (e.g. API key ya UserID; default: client IP).
func WithKeyFunc(fn func(*http.Request) string) RateLimitOption {
	return func(c *rateLimitConfig) {
		if fn != nil {
			c.keyFunc = fn
		}
	}
}

// WithRateLimitHandler 429 Too Many Requests aane par custom response handler set karta hai.
func WithRateLimitHandler(fn func(w http.ResponseWriter, r *http.Request, retryAfter time.Duration)) RateLimitOption {
	return func(c *rateLimitConfig) {
		if fn != nil {
			c.onRejected = fn
		}
	}
}

// WithBucketTTL inactive client buckets ko memory se saaf karne ka TTL set karta hai (default: 5m).
func WithBucketTTL(ttl time.Duration) RateLimitOption {
	return func(c *rateLimitConfig) {
		if ttl > 0 {
			c.ttl = ttl
		}
	}
}

type tokenBucket struct {
	tokens   float64
	lastSeen time.Time
}

type rateShard struct {
	mu          sync.Mutex
	buckets     map[string]*tokenBucket
	lastCleanup time.Time
}

// RateLimit ek 64-shard Token Bucket rate limiter hai (O(1) lookup, bounded O(1) eviction, zero goroutine leak).
func RateLimit(opts ...RateLimitOption) Middleware {
	cfg := rateLimitConfig{
		rps:   100,
		burst: 200,
		ttl:   5 * time.Minute,
		keyFunc: func(r *http.Request) string {
			if ip := GetRealIP(r.Context()); ip != "" {
				return ip
			}
			return extractRemoteIP(r.RemoteAddr)
		},
		onRejected: func(w http.ResponseWriter, _ *http.Request, retryAfter time.Duration) {
			secs := int(math.Ceil(retryAfter.Seconds()))
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limit exceeded"}`))
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	now := time.Now()
	var shards [rateLimitShards]rateShard
	for i := range shards {
		shards[i].buckets = make(map[string]*tokenBucket)
		shards[i].lastCleanup = now
	}

	burstFloat := float64(cfg.burst)
	limitStr := strconv.Itoa(cfg.burst)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := cfg.keyFunc(r)
			shard := &shards[fnv1a32(key)&(rateLimitShards-1)]
			now := time.Now()

			shard.mu.Lock()
			// Bounded O(1) amortized cleanup: ek sweep me max 64 entries check karta hai
			if now.Sub(shard.lastCleanup) >= cfg.ttl {
				checked := 0
				for k, b := range shard.buckets {
					if now.Sub(b.lastSeen) >= cfg.ttl {
						delete(shard.buckets, k)
					}
					checked++
					if checked >= rateLimitSweepMax {
						break
					}
				}
				shard.lastCleanup = now
			}

			b, ok := shard.buckets[key]
			if !ok {
				b = &tokenBucket{tokens: burstFloat, lastSeen: now}
				shard.buckets[key] = b
			} else {
				elapsed := now.Sub(b.lastSeen).Seconds()
				b.tokens = math.Min(burstFloat, b.tokens+elapsed*cfg.rps)
				b.lastSeen = now
			}

			allowed := b.tokens >= 1
			var remaining int
			var retryAfter time.Duration
			if allowed {
				b.tokens -= 1
				remaining = int(b.tokens)
			} else {
				needed := (1 - b.tokens) / cfg.rps
				retryAfter = time.Duration(needed * float64(time.Second))
			}
			shard.mu.Unlock()

			w.Header().Set("X-RateLimit-Limit", limitStr)
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))

			if !allowed {
				cfg.onRejected(w, r, retryAfter)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// fnv1a32 zero-allocation FNV-1a 32-bit hash hai shard index nikalne ke liye.
func fnv1a32(s string) uint32 {
	const (
		offset32 = 2166136261
		prime32  = 16777619
	)
	var h uint32 = offset32
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= prime32
	}
	return h
}
