package mwx

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

type realIPConfig struct {
	trustedProxies []netip.Prefix
	headers        []string
}

// RealIPOption RealIP middleware ko configure karta hai.
type RealIPOption func(*realIPConfig)

// WithTrustedProxies trusted proxy IPs ya CIDRs (e.g. "10.0.0.0/8", "127.0.0.1/32") set karta hai.
// Forwarding headers are trusted only from these peers; proxies should append the observed client IP to X-Forwarded-For.
func WithTrustedProxies(cidrs ...string) RealIPOption {
	return func(c *realIPConfig) {
		for _, raw := range cidrs {
			if p, err := netip.ParsePrefix(raw); err == nil {
				c.trustedProxies = append(c.trustedProxies, p.Masked())
				continue
			}
			if addr, err := netip.ParseAddr(raw); err == nil {
				addr = addr.Unmap()
				c.trustedProxies = append(c.trustedProxies, netip.PrefixFrom(addr, addr.BitLen()))
			}
		}
	}
}

// WithRealIPHeaders custom proxy headers ka check order set karta hai (default: CF-Connecting-IP, X-Real-IP, X-Forwarded-For).
func WithRealIPHeaders(headers ...string) RealIPOption {
	return func(c *realIPConfig) {
		if len(headers) > 0 {
			c.headers = headers
		}
	}
}

// GetRealIP context se verified client IP return karta hai.
func GetRealIP(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	ip, _ := ctx.Value(realIPKey).(string)
	return ip
}

// RealIP spoofing-safe client IP nikal kar context me store karta hai.
func RealIP(opts ...RealIPOption) Middleware {
	cfg := realIPConfig{
		headers: []string{"CF-Connecting-IP", "X-Real-IP", "X-Forwarded-For"},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			clientIP := extractRemoteIP(r.RemoteAddr)

			remoteIP, err := netip.ParseAddr(clientIP)
			if err == nil && len(cfg.trustedProxies) > 0 && isTrustedAddr(remoteIP.Unmap(), cfg.trustedProxies) {
				for _, h := range cfg.headers {
					if val := r.Header.Get(h); val != "" {
						if strings.EqualFold(h, "X-Forwarded-For") {
							if resolved, ok := resolveForwardedFor(val, remoteIP.Unmap(), cfg.trustedProxies); ok {
								clientIP = resolved
								break
							}
							continue
						}
						if addr, err := netip.ParseAddr(strings.TrimSpace(val)); err == nil {
							clientIP = addr.Unmap().String()
							break
						}
					}
				}
			}

			ctx := context.WithValue(r.Context(), realIPKey, clientIP)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func extractRemoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		return host
	}
	return remoteAddr
}

func isTrustedProxy(ipStr string, prefixes []netip.Prefix) bool {
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		return false
	}
	return isTrustedAddr(addr.Unmap(), prefixes)
}

func isTrustedAddr(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func resolveForwardedFor(value string, remoteIP netip.Addr, trustedProxies []netip.Prefix) (string, bool) {
	clientIP := remoteIP
	// Walk from the nearest proxy so untrusted prefixes cannot override a proxy-appended client address.
	for {
		separator := strings.LastIndex(value, ",")
		hop := value
		if separator >= 0 {
			hop = value[separator+1:]
			value = value[:separator]
		}

		addr, err := netip.ParseAddr(strings.TrimSpace(hop))
		if err != nil {
			return "", false
		}
		clientIP = addr.Unmap()
		if !isTrustedAddr(clientIP, trustedProxies) {
			return clientIP.String(), true
		}
		if separator < 0 {
			break
		}
	}
	return clientIP.String(), true
}
