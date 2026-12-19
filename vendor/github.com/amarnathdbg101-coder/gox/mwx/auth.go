package mwx

import (
	"context"
	"net/http"
	"strings"

	"github.com/amarnathdbg101-coder/gox/authx"
)

// BasicAuth HTTP Basic Authentication enforce karta hai constant-time comparison ke saath (timing-attack safe).
func BasicAuth(realm string, validator func(username, password string) bool) Middleware {
	if realm == "" {
		realm = "Restricted"
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, pass, ok := r.BasicAuth()
			if !ok || validator == nil || !validator(user, pass) {
				w.Header().Set("WWW-Authenticate", `Basic realm="`+realm+`"`)
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ConstantTimeEqual do strings ko timing-attack safe tareeke se compare karta hai (authx.ConstantTimeEqual ko delegate karta hai).
func ConstantTimeEqual(a, b string) bool {
	return authx.ConstantTimeEqual(a, b)
}

// BearerAuth Authorization: Bearer <token> header extract karke validator se verify karta hai.
// Validator updated context (e.g. user ID ke saath) return kar sakta hai.
func BearerAuth(validator func(ctx context.Context, token string) (context.Context, error)) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if len(auth) <= 7 || !strings.EqualFold(auth[:7], "Bearer ") || validator == nil {
				writeUnauthorized(w)
				return
			}
			token := strings.TrimSpace(auth[7:])
			if token == "" {
				writeUnauthorized(w)
				return
			}

			newCtx, err := validator(r.Context(), token)
			if err != nil {
				writeUnauthorized(w)
				return
			}
			if newCtx == nil {
				newCtx = r.Context()
			}
			next.ServeHTTP(w, r.WithContext(newCtx))
		})
	}
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
}
