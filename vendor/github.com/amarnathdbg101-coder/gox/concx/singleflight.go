package concx

import (
	"context"
	"runtime/debug"
	"sync"
)

type flightCall[V any] struct {
	done chan struct{}
	val  V
	err  error
	dups int
}

// Flight ek generic Singleflight deduplicator hai (Cache Stampede / Thundering Herd protection).
// DSA/DAA: Hash Map + closed-channel broadcast ke saath O(1) lookup — zero extra waiter goroutines!
type Flight[K comparable, V any] struct {
	mu    sync.Mutex
	calls map[K]*flightCall[V]
}

// Do key ke liye fn(ctx) execute karta hai. Agar same key par pehle se execution chal rahi hai,
// toh caller bina naya goroutine banaye c.done par wait karke wahi result share karta hai.
func (f *Flight[K, V]) Do(ctx context.Context, key K, fn func(context.Context) (V, error)) (val V, shared bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}

	f.mu.Lock()
	if f.calls == nil {
		f.calls = make(map[K]*flightCall[V])
	}
	if c, exists := f.calls[key]; exists {
		c.dups++
		f.mu.Unlock()

		select {
		case <-ctx.Done():
			var zero V
			return zero, true, ctx.Err()
		case <-c.done:
			return c.val, true, c.err
		}
	}

	c := &flightCall[V]{done: make(chan struct{})}
	f.calls[key] = c
	f.mu.Unlock()

	defer func() {
		if r := recover(); r != nil {
			c.err = &PanicError{Value: r, Stack: debug.Stack()}
		}
		close(c.done) // Saare waiting callers ko ek saath O(1) signal

		f.mu.Lock()
		delete(f.calls, key)
		dups := c.dups
		f.mu.Unlock()

		val = c.val
		err = c.err
		shared = dups > 0
	}()

	c.val, c.err = fn(ctx)
	return
}
