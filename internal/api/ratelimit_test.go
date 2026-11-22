package api

import (
	"net/http"
	"testing"

	"github.com/SwayKh/Motion/internal/config"
)

func TestVerifyEmailRateLimited(t *testing.T) {
	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.RateLimitVerify = 2
	})

	// The endpoint is unauthenticated; no session cookie means no CSRF header
	// is required by the double-submit middleware.
	for i := 0; i < 2; i++ {
		response, body := doRequest(t, http.MethodPost, env.url("/api/auth/verify"), `{"token":"bogus"}`, "application/json")
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("verify attempt %d = %d, body=%s, want 400", i+1, response.StatusCode, body)
		}
	}

	response, body := doRequest(t, http.MethodPost, env.url("/api/auth/verify"), `{"token":"bogus"}`, "application/json")
	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("verify after limit = %d, body=%s, want 429", response.StatusCode, body)
	}
}

func TestUploadRateLimited(t *testing.T) {
	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.RateLimitUpload = 1
	})
	registerUser(t, env, "upload-limit@example.com", "Sup3rSecret1")

	response, body := postMultipart(t, env.url("/api/upload"), "video", "clip.mp4", []byte("not a video"))
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("first upload = %d, body=%s, want 400", response.StatusCode, body)
	}

	response, body = postMultipart(t, env.url("/api/upload"), "video", "clip.mp4", []byte("not a video"))
	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second upload = %d, body=%s, want 429", response.StatusCode, body)
	}
}
