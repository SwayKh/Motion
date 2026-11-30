package api

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"

	"github.com/SwayKh/Motion/internal/config"
)

const csrfCookieName = "motion_csrf"
const csrfHeaderName = "X-CSRF-Token"

func ensureCSRFToken(w http.ResponseWriter, secure bool) (string, error) {
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return "", err
	}
	t := base64.RawURLEncoding.EncodeToString(token)
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    t,
		Path:     "/",
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
	return t, nil
}

func getCSRFCookie(r *http.Request) string {
	c, err := r.Cookie(csrfCookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// validateCSRF compares the double-submit token. Only the header is accepted:
// reading a form field here would parse an arbitrary multipart body before the
// upload size and rate limits run.
func validateCSRF(r *http.Request) bool {
	cookie := getCSRFCookie(r)
	if cookie == "" {
		return false
	}
	header := r.Header.Get(csrfHeaderName)
	return header != "" && header == cookie
}

// requestOriginAllowed rejects browser requests whose Origin is neither this
// host nor a configured trusted origin. This protects unauthenticated unsafe
// endpoints (login/register) where the double-submit cookie alone would allow
// login CSRF. Non-browser clients (no Origin header) are unaffected.
func requestOriginAllowed(r *http.Request, cfg *config.Config) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if sameHost(u.Host, r.Host) {
		return true
	}
	if cfg != nil {
		for _, trusted := range cfg.TrustedOrigins {
			t, err := url.Parse(trusted)
			if err == nil && strings.EqualFold(t.Scheme, u.Scheme) && sameHost(t.Host, u.Host) {
				return true
			}
		}
	}
	return false
}

func CSRFMiddleware(cfg *config.Config) func(http.Handler) http.Handler {
	secure := cfg != nil && cfg.SecureCookies
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
				// Ensure CSRF cookie exists
				if _, err := r.Cookie(csrfCookieName); err != nil {
					if _, tokenErr := ensureCSRFToken(w, secure); tokenErr != nil {
						writeError(w, http.StatusInternalServerError, "failed to issue csrf token")
						return
					}
				}
				next.ServeHTTP(w, r)
				return
			}

			if !requestOriginAllowed(r, cfg) {
				writeError(w, http.StatusForbidden, "origin not allowed")
				return
			}

			// For state changing requests that use cookie auth, require the
			// double-submit token. Login and registration are also protected
			// from cross-site browser posts by the origin check above.
			if _, err := r.Cookie(sessionCookieName); err == nil {
				if !validateCSRF(r) {
					writeError(w, http.StatusForbidden, "invalid csrf token")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// sameHost compares host:port pairs, ignoring default ports so a proxy that
// rewrites :443 does not reject a same-origin request.
func sameHost(a, b string) bool {
	return normalizeHost(a) == normalizeHost(b)
}

func normalizeHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ":443")
	host = strings.TrimSuffix(host, ":80")
	return host
}
