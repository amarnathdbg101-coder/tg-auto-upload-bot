package mwx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"
)

type ctxKey int

const (
	requestIDKey ctxKey = 1
	realIPKey    ctxKey = 2
)

// --- RequestID ---

type requestIDConfig struct {
	header        string
	trustIncoming bool
	generator     func() string
}

// RequestIDOption RequestID middleware ko customize karta hai.
type RequestIDOption func(*requestIDConfig)

// WithRequestIDHeader custom header name set karta hai (default: "X-Request-ID").
func WithRequestIDHeader(header string) RequestIDOption {
	return func(c *requestIDConfig) {
		if header != "" {
			c.header = header
		}
	}
}

// WithTrustIncomingRequestID control karta hai ki client ka incoming ID reuse ho ya hamesha naya bane (default: true).
func WithTrustIncomingRequestID(trust bool) RequestIDOption {
	return func(c *requestIDConfig) {
		c.trustIncoming = trust
	}
}

// WithRequestIDGenerator custom ID generator function set karta hai.
func WithRequestIDGenerator(fn func() string) RequestIDOption {
	return func(c *requestIDConfig) {
		if fn != nil {
			c.generator = fn
		}
	}
}

// GetRequestID context se current request ka Request ID return karta hai.
func GetRequestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// RequestID har request ko unique correlation ID deta hai (CRLF/log injection safe).
func RequestID(opts ...RequestIDOption) Middleware {
	cfg := requestIDConfig{
		header:        "X-Request-ID",
		trustIncoming: true,
		generator:     defaultRequestID,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var id string
			if cfg.trustIncoming {
				candidate := r.Header.Get(cfg.header)
				if isSafeASCII(candidate) {
					id = candidate
				}
			}
			if id == "" {
				id = cfg.generator()
			}
			w.Header().Set(cfg.header, id)
			ctx := context.WithValue(r.Context(), requestIDKey, id)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func defaultRequestID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func isSafeASCII(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// --- Recover ---

type recoverConfig struct {
	logger     *slog.Logger
	stackTrace bool
	onPanic    func(w http.ResponseWriter, r *http.Request, rec any)
}

// RecoverOption Recover middleware ko customize karta hai.
type RecoverOption func(*recoverConfig)

// WithRecoverLogger panic logs ke liye custom slog.Logger set karta hai.
func WithRecoverLogger(l *slog.Logger) RecoverOption {
	return func(c *recoverConfig) {
		if l != nil {
			c.logger = l
		}
	}
}

// WithStackTrace panic log me stack trace include/exclude karta hai (default: true).
func WithStackTrace(enabled bool) RecoverOption {
	return func(c *recoverConfig) {
		c.stackTrace = enabled
	}
}

// WithPanicHandler panic aane par custom HTTP response handler set karta hai.
func WithPanicHandler(fn func(w http.ResponseWriter, r *http.Request, rec any)) RecoverOption {
	return func(c *recoverConfig) {
		if fn != nil {
			c.onPanic = fn
		}
	}
}

// Recover kisi bhi handler panic ko catch karke server ko crash hone se bachata hai.
func Recover(opts ...RecoverOption) Middleware {
	cfg := recoverConfig{
		logger:     slog.Default(),
		stackTrace: true,
		onPanic: func(w http.ResponseWriter, _ *http.Request, _ any) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"internal server error"}`))
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			recWriter := newResponseRecorder(w)
			defer releaseResponseRecorder(recWriter)
			defer func() {
				if rec := recover(); rec != nil {
					attrs := []any{
						"panic", rec,
						"method", r.Method,
						"path", r.URL.Path,
						"request_id", GetRequestID(r.Context()),
					}
					if cfg.stackTrace {
						attrs = append(attrs, "stack", string(debug.Stack()))
					}
					cfg.logger.Error("http panic recovered", attrs...)
					if !recWriter.wroteHeader {
						cfg.onPanic(recWriter, r, rec)
					}
				}
			}()
			next.ServeHTTP(recWriter, r)
		})
	}
}

// --- Logger ---

type loggerConfig struct {
	logger    *slog.Logger
	skipPaths map[string]struct{}
	skipFunc  func(*http.Request) bool
}

// LoggerOption Logger middleware ko customize karta hai.
type LoggerOption func(*loggerConfig)

// WithLogger custom slog.Logger set karta hai.
func WithLogger(l *slog.Logger) LoggerOption {
	return func(c *loggerConfig) {
		if l != nil {
			c.logger = l
		}
	}
}

// WithSkipPaths aise paths set karta hai jinhe log nahi karna (e.g. "/health", "/metrics").
func WithSkipPaths(paths ...string) LoggerOption {
	return func(c *loggerConfig) {
		for _, p := range paths {
			c.skipPaths[p] = struct{}{}
		}
	}
}

// WithSkipFunc custom condition par request logging skip karta hai.
func WithSkipFunc(fn func(*http.Request) bool) LoggerOption {
	return func(c *loggerConfig) {
		c.skipFunc = fn
	}
}

// Logger har request ki status, latency, bytes, IP, aur request_id ko structured slog me log karta hai.
// 5xx -> Error, 4xx -> Warn, 2xx/3xx -> Info level automatically choose hota hai.
func Logger(opts ...LoggerOption) Middleware {
	cfg := loggerConfig{
		logger:    slog.Default(),
		skipPaths: make(map[string]struct{}),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, skip := cfg.skipPaths[r.URL.Path]; skip {
				next.ServeHTTP(w, r)
				return
			}
			if cfg.skipFunc != nil && cfg.skipFunc(r) {
				next.ServeHTTP(w, r)
				return
			}

			start := time.Now()
			rw := newResponseRecorder(w)
			defer releaseResponseRecorder(rw)
			next.ServeHTTP(rw, r)

			ip := GetRealIP(r.Context())
			if ip == "" {
				ip = extractRemoteIP(r.RemoteAddr)
			}

			attrs := []any{
				"method", r.Method,
				"path", r.URL.Path,
				"status", rw.status,
				"bytes", rw.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
				"ip", ip,
				"request_id", GetRequestID(r.Context()),
			}

			switch {
			case rw.status >= 500:
				cfg.logger.Error("http request", attrs...)
			case rw.status >= 400:
				cfg.logger.Warn("http request", attrs...)
			default:
				cfg.logger.Info("http request", attrs...)
			}
		})
	}
}
