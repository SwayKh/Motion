package api

import (
	"net/http"
	"strings"
	"testing"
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
