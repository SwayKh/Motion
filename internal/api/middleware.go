package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/rate"
)

// limitByIP rejects requests once the per-IP allowance is exhausted. It is used
// for unauthenticated endpoints (verification) and for expensive authenticated
// ones (uploads) so a single client cannot monopolise the server.
func limitByIP(limiter *rate.Limiter, trustedProxies []string, next http.Handler) http.Handler {
	if limiter == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !limiter.Allow(rate.ClientIP(r, trustedProxies)) {
			writeError(w, http.StatusTooManyRequests, "too many requests")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func newCORSMiddleware(cfg *config.Config) func(http.Handler) http.Handler {
	trusted := map[string]bool{}
	for _, t := range cfg.TrustedOrigins {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		// Normalize
		if !strings.Contains(t, "://") {
			// try to be flexible
			trusted[t] = true
			continue
		}
		if u, err := url.Parse(t); err == nil && u.Scheme != "" && u.Host != "" {
			trusted[u.Scheme+"://"+normalizeHost(u.Host)] = true
		} else {
			trusted[t] = true
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" {
				// Same-origin or non-browser requests
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusOK)
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			// Normalize origin
			norm := origin
			if u, err := url.Parse(origin); err == nil && u.Scheme != "" && u.Host != "" {
				norm = u.Scheme + "://" + normalizeHost(u.Host)
			}
			if trusted[norm] || trusted[origin] {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-CSRF-Token")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusOK)
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			// Untrusted origin: do not allow credentials or permissive headers
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
