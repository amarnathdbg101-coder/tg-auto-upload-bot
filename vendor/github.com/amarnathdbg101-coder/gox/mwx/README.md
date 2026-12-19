# `mwx` — Complete, Zero-Dependency Go HTTP Middleware Suite

A flexible, lightweight, production-grade middleware library for Go's `net/http` and `chi` routers — **zero external dependencies** (`github.com/amarnathdbg101-coder/gox/mwx`).

---

## Features & Highlights

- **100% `net/http` & `chi` Compatible:** Standard `func(http.Handler) http.Handler` signatures.
- **High-Performance Buffer Pooling:** `sync.Pool` for `responseRecorder` and `gzip.Writer` for zero heap allocations under heavy concurrency.
- **16 Composable Middlewares:**
  - **Composition:** `Chain`, `Use`, `Conditional`
  - **Security:** `CORS` (preflight handling), `SecurityHeaders` (OWASP protection), `NoCache()`, `SetHeader()`
  - **URL Routing & Formatting:** `StripSlashes()` (trailing slash normalization), `Heartbeat("/health")`
  - **Traffic Control:** `RateLimit` (64-shard Token Bucket with `Retry-After`), `Timeout`, `MaxBodyBytes`
  - **Auth:** `BasicAuth`, `BearerAuth`, timing-safe `ConstantTimeEqual`
  - **Observability:** `Recover` (panic shield), `RequestID` (CRLF-safe correlation ID), `Logger` (structured `slog`), `RealIP` (spoofing-safe IP extraction)
  - **Performance:** `Compress` (pooled gzip)

---

## Recommended Production Stack (Outside → Inside)

```go
handler := mwx.Chain(
	mux,
	mwx.Heartbeat("/health"),                         // 1. Fast health check
	mwx.Recover(mwx.WithRecoverLogger(logger)),       // 2. Outermost panic shield
	mwx.RequestID(),                                  // 3. Correlation ID (CRLF-safe)
	mwx.RealIP(mwx.WithTrustedProxies("10.0.0.0/8")), // 4. Spoofing-safe client IP
	mwx.Logger(mwx.WithLogger(logger)),               // 5. Structured slog (5xx=Error, 4xx=Warn)
	mwx.StripSlashes(),                               // 6. Trailing slash normalization
	mwx.NoCache(),                                    // 7. Disable browser/CDN caching on API
	mwx.SecurityHeaders(mwx.WithCSP("default-src 'self'")), // 8. OWASP security headers
	mwx.CORS(mwx.WithAllowedOrigins("https://app.example.com"), mwx.WithAllowCredentials()), // 9. CORS
	mwx.RateLimit(mwx.WithRate(50, 100)),             // 10. Token-bucket rate limiter
	mwx.Timeout(15*time.Second),                      // 11. Per-request context deadline
	mwx.MaxBodyBytes(1<<20),                          // 12. 1 MB request body cap
	mwx.Compress(),                                   // 13. Pooled gzip compression
)
```
