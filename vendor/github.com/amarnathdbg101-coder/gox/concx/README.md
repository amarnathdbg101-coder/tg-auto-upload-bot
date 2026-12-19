# `concx` — High-Throughput, Leak-Free Go Concurrency Toolkit

A zero-dependency concurrency library built with **DSA/DAA principles** for high throughput, bounded resource usage, and panic-safe goroutines (`github.com/amarnathdbg101-coder/gox/concx`).

---

## Features & Highlights

- **`Map` & `ForEach` (Lock-Free Atomic Work-Stealing):** Parallel slice mapping using an `atomic.Int64` cursor + index-partitioned writes for zero mutex/channel lock overhead. Includes an $O(1)$ fast path for single-item processing.
- **`Stream[In, Out]` Parallel Channel Worker Pool:** Processes incoming items from channel `<-chan In` using $W$ parallel workers and yields non-error results onto `<-chan Out`.
- **`Group` (Structured Concurrency):** Bounded `WithLimit(n)` semaphore, `WithCollectAllErrors()`, `GoSimple(fn)` ergonomics, and automatic `*PanicError` recovery.
- **`Flight[K, V]` (Singleflight Deduplication):** $O(1)$ hash map + closed-channel broadcast to prevent cache stampedes without extra waiter goroutines.
- **`Batch[T]` (Streaming Size + Timer Batcher):** Groups streaming items by `maxSize` or `maxWait` for DB bulk inserts.
- **`Semaphore` & `Shutdown` (LIFO Stack):** Context-aware `Acquire(ctx)` semaphore and reverse-order (`LIFO`) graceful shutdown hooks.

---

## Quick Start

### 1. Parallel Slice Processing & Stream Processing

```go
// Parallel slice mapping with exact index ordering
results, err := concx.Map(ctx, userIDs, 8, func(ctx context.Context, id int64) (User, error) {
	return fetchUser(ctx, id)
})

// Parallel channel stream processing with W workers
outCh := concx.Stream(ctx, inCh, 4, func(ctx context.Context, id int) (User, error) {
	return fetchUser(ctx, int64(id))
})
```

### 2. Structured `Group` & Singleflight

```go
g, gctx := concx.NewGroup(ctx, concx.WithLimit(5))
g.GoSimple(func() error {
	return syncSystem()
})

var flight concx.Flight[string, User]
user, shared, err := flight.Do(ctx, "user:42", func(ctx context.Context) (User, error) {
	return loadUserFromDB(ctx, 42) // Executed ONCE even under 500 concurrent callers
})
```

### 3. Streaming `Batch` & LIFO `Shutdown`

```go
for batch := range concx.Batch(ctx, eventsCh, 100, 200*time.Millisecond) {
	insertBatch(ctx, batch)
}

sd := concx.NewShutdown()
sd.Register("db", func(ctx context.Context) error { return db.Close() })
sd.Register("http", func(ctx context.Context) error { return srv.Shutdown(ctx) })
_ = sd.WaitForSignal(ctx, 10*time.Second)
```
