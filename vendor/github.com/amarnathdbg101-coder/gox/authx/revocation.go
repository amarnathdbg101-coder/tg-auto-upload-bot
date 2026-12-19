package authx

import (
	"sync"
	"time"
)

const (
	revocationShardCount = 64
	defaultMaxPerShard   = 4096
)

type revokedEntry struct {
	expiresAt time.Time
}

type revocationShard struct {
	mu      sync.RWMutex
	entries map[string]revokedEntry
}

// RevocationStore is a 64-shard, O(1) in-memory TTL store for revoked token IDs (jti).
// Sharding eliminates global lock contention under high concurrency, and per-shard capacity
// bounds prevent unbounded memory growth.
type RevocationStore struct {
	shards      [revocationShardCount]revocationShard
	maxPerShard int
	stopCh      chan struct{}
	closeOnce   sync.Once
}

// RevocationOption configures a RevocationStore.
type RevocationOption func(*RevocationStore)

// WithRevocationSweepInterval sets the background cleanup interval for expired entries.
// Pass 0 or negative to disable background sweeping (lazy expiry on lookup still applies).
func WithRevocationSweepInterval(interval time.Duration) RevocationOption {
	return func(s *RevocationStore) {
		if interval > 0 {
			go s.sweepLoop(interval)
		}
	}
}

// WithRevocationMaxEntries sets the approximate maximum total entries across all 64 shards.
func WithRevocationMaxEntries(maxEntries int) RevocationOption {
	return func(s *RevocationStore) {
		if maxEntries > 0 {
			perShard := maxEntries / revocationShardCount
			if perShard < 1 {
				perShard = 1
			}
			s.maxPerShard = perShard
		}
	}
}

// NewRevocationStore creates a 64-shard revocation store.
// Expired entries are evicted lazily on lookup; pass WithRevocationSweepInterval to also run periodic background cleanup.
func NewRevocationStore(opts ...RevocationOption) *RevocationStore {
	s := &RevocationStore{
		maxPerShard: defaultMaxPerShard,
		stopCh:      make(chan struct{}),
	}
	for i := range s.shards {
		s.shards[i].entries = make(map[string]revokedEntry)
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// fnv1aShard returns the shard index [0, 63] using inline FNV-1a (zero heap allocations).
func fnv1aShard(key string) uint32 {
	const (
		offset32 = 2166136261
		prime32  = 16777619
	)
	var h uint32 = offset32
	for i := 0; i < len(key); i++ {
		h ^= uint32(key[i])
		h *= prime32
	}
	return h & (revocationShardCount - 1)
}

// Revoke marks a token ID (jti) as revoked until expiresAt.
// If expiresAt is zero, a default 24-hour TTL is used.
func (s *RevocationStore) Revoke(jti string, expiresAt time.Time) {
	if jti == "" {
		return
	}
	now := time.Now()
	if expiresAt.IsZero() {
		expiresAt = now.Add(24 * time.Hour)
	}
	if !expiresAt.After(now) {
		return
	}

	sh := &s.shards[fnv1aShard(jti)]
	sh.mu.Lock()
	defer sh.mu.Unlock()

	if len(sh.entries) >= s.maxPerShard {
		// Evict expired entries first; if still full, evict one arbitrary entry to bound memory.
		for k, v := range sh.entries {
			if !v.expiresAt.After(now) {
				delete(sh.entries, k)
			}
		}
		if len(sh.entries) >= s.maxPerShard {
			for k := range sh.entries {
				delete(sh.entries, k)
				break
			}
		}
	}
	sh.entries[jti] = revokedEntry{expiresAt: expiresAt}
}

// IsRevoked reports whether jti is currently revoked and not yet expired.
func (s *RevocationStore) IsRevoked(jti string) bool {
	if jti == "" {
		return false
	}
	sh := &s.shards[fnv1aShard(jti)]
	sh.mu.RLock()
	entry, ok := sh.entries[jti]
	sh.mu.RUnlock()
	if !ok {
		return false
	}
	if !entry.expiresAt.After(time.Now()) {
		sh.mu.Lock()
		if cur, exists := sh.entries[jti]; exists && !cur.expiresAt.After(time.Now()) {
			delete(sh.entries, jti)
		}
		sh.mu.Unlock()
		return false
	}
	return true
}

// Len returns the current number of entries across all shards.
func (s *RevocationStore) Len() int {
	total := 0
	for i := range s.shards {
		sh := &s.shards[i]
		sh.mu.RLock()
		total += len(sh.entries)
		sh.mu.RUnlock()
	}
	return total
}

// Close stops any background sweep goroutine started by WithRevocationSweepInterval.
func (s *RevocationStore) Close() {
	s.closeOnce.Do(func() {
		close(s.stopCh)
	})
}

func (s *RevocationStore) sweepLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case now := <-ticker.C:
			for i := range s.shards {
				sh := &s.shards[i]
				sh.mu.Lock()
				for k, v := range sh.entries {
					if !v.expiresAt.After(now) {
						delete(sh.entries, k)
					}
				}
				sh.mu.Unlock()
			}
		}
	}
}
