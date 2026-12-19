package mwx

import "net/http"

type securityConfig struct {
	contentTypeOptions string
	frameOptions       string
	referrerPolicy     string
	csp                string
	hsts               string
	permissionsPolicy  string
}

// SecurityOption SecurityHeaders middleware ko customize karta hai.
type SecurityOption func(*securityConfig)

// WithFrameOptions X-Frame-Options header set karta hai (default: "DENY", empty string se disable).
func WithFrameOptions(val string) SecurityOption {
	return func(c *securityConfig) { c.frameOptions = val }
}

// WithCSP Content-Security-Policy header set karta hai (e.g. "default-src 'self'").
func WithCSP(policy string) SecurityOption {
	return func(c *securityConfig) { c.csp = policy }
}

// WithHSTS Strict-Transport-Security header set karta hai (e.g. "max-age=63072000; includeSubDomains").
func WithHSTS(val string) SecurityOption {
	return func(c *securityConfig) { c.hsts = val }
}

// WithReferrerPolicy Referrer-Policy header set karta hai (default: "strict-origin-when-cross-origin").
func WithReferrerPolicy(val string) SecurityOption {
	return func(c *securityConfig) { c.referrerPolicy = val }
}

// WithPermissionsPolicy Permissions-Policy header set karta hai.
func WithPermissionsPolicy(val string) SecurityOption {
	return func(c *securityConfig) { c.permissionsPolicy = val }
}

// SecurityHeaders standard browser security headers (XSS, clickjacking, MIME-sniffing protection) lagata hai.
func SecurityHeaders(opts ...SecurityOption) Middleware {
	cfg := securityConfig{
		contentTypeOptions: "nosniff",
		frameOptions:       "DENY",
		referrerPolicy:     "strict-origin-when-cross-origin",
		permissionsPolicy:  "geolocation=(), microphone=(), camera=()",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			if cfg.contentTypeOptions != "" {
				h.Set("X-Content-Type-Options", cfg.contentTypeOptions)
			}
			if cfg.frameOptions != "" {
				h.Set("X-Frame-Options", cfg.frameOptions)
			}
			if cfg.referrerPolicy != "" {
				h.Set("Referrer-Policy", cfg.referrerPolicy)
			}
			if cfg.permissionsPolicy != "" {
				h.Set("Permissions-Policy", cfg.permissionsPolicy)
			}
			if cfg.csp != "" {
				h.Set("Content-Security-Policy", cfg.csp)
			}
			if cfg.hsts != "" && (r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https") {
				h.Set("Strict-Transport-Security", cfg.hsts)
			}
			next.ServeHTTP(w, r)
		})
	}
}
