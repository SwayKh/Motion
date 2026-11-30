package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/SwayKh/Motion/internal/config"
)

func TestUnsafeRequestsRejectForeignOrigin(t *testing.T) {
	env := newTestEnv(t)

	body := `{"email":"nobody@example.com","password":"Sup3rSecret1"}`
	req, err := http.NewRequest(http.MethodPost, env.url("/api/auth/login"), strings.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign-origin login = %d, want 403", resp.StatusCode)
	}

	// A same-origin browser request reaches the handler and fails normally.
	req, _ = http.NewRequest(http.MethodPost, env.url("/api/auth/login"), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", env.server.URL)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("same-origin request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("same-origin login = %d, want 401", resp.StatusCode)
	}
}

func TestTrustedOriginRequiresMatchingScheme(t *testing.T) {
	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.TrustedOrigins = []string{"https://trusted.example"}
	})
	body := `{"email":"nobody@example.com","password":"Sup3rSecret1"}`
	for _, tc := range []struct {
		origin string
		want   int
	}{
		{"http://trusted.example", http.StatusForbidden},
		{"https://trusted.example", http.StatusUnauthorized},
	} {
		req, _ := http.NewRequest(http.MethodPost, env.url("/api/auth/login"), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", tc.origin)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", tc.origin, err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("origin %s = %d, want %d", tc.origin, resp.StatusCode, tc.want)
		}
	}
}
