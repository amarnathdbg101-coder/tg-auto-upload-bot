package mwx

import (
	"net/http"
	"strings"
)

// Middleware standard net/http aur chi router dono ke saath compatible signature hai.
type Middleware func(http.Handler) http.Handler

// Chain middlewares ko left-to-right order me handler par apply karta hai.
// Example: Chain(mux, Recover(), RequestID(), Logger()) -> pehle Recover chalega, phir RequestID, phir Logger.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] != nil {
			h = mws[i](h)
		}
	}
	return h
}

// Use multiple middlewares ko ek reusable group me combine karta hai.
func Use(mws ...Middleware) Middleware {
	return func(next http.Handler) http.Handler {
		return Chain(next, mws...)
	}
}

// Conditional kisi middleware ko sirf tab apply karta hai jab predicate(r) true return kare.
// Example: Conditional(func(r *http.Request) bool { return r.URL.Path != "/health" }, Logger())
func Conditional(predicate func(*http.Request) bool, mw Middleware) Middleware {
	if predicate == nil || mw == nil {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		wrapped := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if predicate(r) {
				wrapped.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// NoCache sets headers to disable browser and proxy caching on sensitive endpoints.
func NoCache() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
			next.ServeHTTP(w, r)
		})
	}
}

// StripSlashes removes trailing slashes from URL paths (e.g., "/users/" -> "/users").
func StripSlashes() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			if len(path) > 1 && strings.HasSuffix(path, "/") {
				r.URL.Path = strings.TrimRight(path, "/")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SetHeader sets a custom HTTP response header in 1 line.
func SetHeader(key, value string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if key != "" {
				w.Header().Set(key, value)
			}
			next.ServeHTTP(w, r)
		})
	}
}
