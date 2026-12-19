package mwx

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// Timeout har request ke context par deadline lagata hai taaki slow DB/API calls hang na hon.
// Note: Yeh http.TimeoutHandler ki tarah response buffer nahi karta, isliye streaming/SSE safe rehta hai.
func Timeout(d time.Duration) Middleware {
	if d <= 0 {
		d = 30 * time.Second
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// MaxBodyBytes incoming request body par size limit (http.MaxBytesReader) lagata hai (DoS/OOM protection).
func MaxBodyBytes(limit int64) Middleware {
	if limit <= 0 {
		limit = 1 << 20 // Default 1MB
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Heartbeat ultra-fast health check endpoint (e.g. "/health") provide karta hai
// jo downstream heavy middlewares (auth, rate-limit, DB) ko bypass karta hai.
func Heartbeat(endpoint string) Middleware {
	if endpoint == "" {
		endpoint = "/health"
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
				strings.EqualFold(r.URL.Path, endpoint) {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte("ok"))
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
