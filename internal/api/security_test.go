package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SwayKh/Motion/internal/auth"
	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/db"
	"github.com/SwayKh/Motion/internal/models"
)

func TestSessionCookieAttributes(t *testing.T) {
	recorder := httptest.NewRecorder()
	setSessionCookie(recorder, "session-token", true, 3600)
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %d, want 1", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != sessionCookieName || cookie.Value != "session-token" {
		t.Fatalf("cookie = %s=%s", cookie.Name, cookie.Value)
	}
	if !cookie.HttpOnly || !cookie.Secure {
		t.Fatalf("cookie HttpOnly/Secure = %v/%v", cookie.HttpOnly, cookie.Secure)
	}
	if cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.MaxAge != 3600 {
		t.Fatalf("cookie policy = sameSite=%v path=%q maxAge=%d", cookie.SameSite, cookie.Path, cookie.MaxAge)
	}
	if cookie.Domain != "" {
		t.Fatalf("session cookie unexpectedly scoped to domain %q", cookie.Domain)
	}

	recorder = httptest.NewRecorder()
	clearSessionCookie(recorder, true)
	cookies = recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].MaxAge >= 0 || cookies[0].Value != "" {
		t.Fatalf("clear cookie = %+v", cookies)
	}
}

func TestCookieAuthenticatedMutationRequiresCSRF(t *testing.T) {
	env := newTestEnv(t)
	video := env.seedVideo(t, models.StatusUploaded)
	body := timelineProjectBody("CSRF test", video.ID, 0, 1, 3)

	request, err := http.NewRequest(http.MethodPost, env.url("/api/timeline-projects"), strings.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	// env.client has the session and CSRF cookies but we deliberately omit the
	// X-CSRF-Token header.
	response, err := env.client.Do(request)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("mutation without CSRF = %d, want 403", response.StatusCode)
	}

	var projects int
	if err := env.db.QueryRow(`SELECT COUNT(1) FROM timeline_projects`).Scan(&projects); err != nil {
		t.Fatalf("count projects: %v", err)
	}
	if projects != 0 {
		t.Fatalf("rejected request created %d project(s)", projects)
	}

	// The normal helper supplies the matching header and succeeds.
	response, responseBody := doRequest(t, http.MethodPost, env.url("/api/timeline-projects"), body, "application/json")
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("mutation with CSRF = %d, body=%s", response.StatusCode, responseBody)
	}
}

func TestCrossUserMediaJobAndProjectAccess(t *testing.T) {
	env := newTestEnv(t)
	owner := globalTestClient
	video := env.seedVideo(t, models.StatusUploaded)

	outputPath := filepath.Join("outputs", "cross-user-output.mp4")
	if err := os.WriteFile(outputPath, []byte("processed output"), 0o644); err != nil {
		t.Fatalf("write output: %v", err)
	}
	job, err := env.jobs.CreateQueued(video.ID, `{"operations":[{"type":"flip","orientation":1}]}`)
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if _, err := env.jobs.ClaimNext(); err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if _, _, err := env.jobs.CompleteWithOutput(job.ID, outputPath, 16, false, ""); err != nil {
		t.Fatalf("complete job: %v", err)
	}

	projectBody := fmt.Sprintf(
		`{"videoId":%q,"name":"Owner project","request":{"operations":[{"type":"flip","orientation":1}]}}`,
		video.ID,
	)
	response, body := doRequest(t, http.MethodPost, env.url("/api/edit-projects"), projectBody, "application/json")
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create edit project = %d, body=%s", response.StatusCode, body)
	}
	created := decodeJSON[map[string]any](t, body)
	projectID, _ := created["id"].(string)
	if projectID == "" {
		t.Fatal("created project has no id")
	}

	registerUser(t, env, "cross-user@example.com", "password123")
	defer func() { globalTestClient = owner }()

	checks := []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/videos/" + video.ID, "", http.StatusNotFound},
		{http.MethodGet, "/videos/" + video.ID + "/original", "", http.StatusNotFound},
		{http.MethodGet, "/videos/" + video.ID + "/output", "", http.StatusNotFound},
		{http.MethodGet, "/videos/" + video.ID + "/download", "", http.StatusNotFound},
		{http.MethodPost, "/videos/" + video.ID + "/process", `{"operations":[{"type":"flip","orientation":1}]}`, http.StatusNotFound},
		{http.MethodDelete, "/videos/" + video.ID, "", http.StatusNotFound},
		{http.MethodGet, "/jobs?videoId=" + video.ID, "", http.StatusNotFound},
		{http.MethodGet, "/jobs/" + job.ID, "", http.StatusNotFound},
		{http.MethodPost, "/jobs/" + job.ID + "/cancel", "", http.StatusNotFound},
		{http.MethodDelete, "/jobs/" + job.ID, "", http.StatusNotFound},
		{http.MethodGet, "/jobs/" + job.ID + "/output", "", http.StatusNotFound},
		{http.MethodGet, "/jobs/" + job.ID + "/download", "", http.StatusNotFound},
		{http.MethodGet, "/api/videos/" + video.ID + "/thumbnails", "", http.StatusNotFound},
		{http.MethodGet, "/api/videos/" + video.ID + "/thumbnails/sprite", "", http.StatusNotFound},
		{http.MethodGet, "/api/videos/" + video.ID + "/waveform", "", http.StatusNotFound},
		{http.MethodGet, "/api/edit-projects/" + projectID, "", http.StatusNotFound},
		{http.MethodPut, "/api/edit-projects/" + projectID, `{"name":"Stolen"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/edit-projects/" + projectID, "", http.StatusNotFound},
		{http.MethodPost, "/api/edit-projects", projectBody, http.StatusNotFound},
		{http.MethodPost, "/api/timeline/render", fmt.Sprintf(`{"project": %s}`, timelineProjectBody("Stolen", video.ID, 0, 1, 3)), http.StatusBadRequest},
	}
	for _, check := range checks {
		response, responseBody := doRequest(t, check.method, env.url(check.path), check.body, "application/json")
		if response.StatusCode != check.want {
			t.Fatalf("%s %s = %d, want %d, body=%s", check.method, check.path, response.StatusCode, check.want, responseBody)
		}
	}

	// The owner's resources must remain untouched after all rejected attempts.
	globalTestClient = owner
	response, body = doRequest(t, http.MethodGet, env.url("/videos/"+video.ID), "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("owner video after cross-user attempts = %d, body=%s", response.StatusCode, body)
	}
	response, body = doRequest(t, http.MethodGet, env.url("/jobs/"+job.ID), "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("owner job after cross-user attempts = %d, body=%s", response.StatusCode, body)
	}
	response, body = doRequest(t, http.MethodGet, env.url("/api/edit-projects/"+projectID), "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("owner project after cross-user attempts = %d, body=%s", response.StatusCode, body)
	}
}

func TestCORSAllowsOnlyTrustedOrigins(t *testing.T) {
	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.TrustedOrigins = []string{"https://trusted.example"}
	})

	request, _ := http.NewRequest(http.MethodGet, env.url("/health"), nil)
	request.Header.Set("Origin", "https://trusted.example")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("trusted CORS request: %v", err)
	}
	response.Body.Close()
	if got := response.Header.Get("Access-Control-Allow-Origin"); got != "https://trusted.example" {
		t.Fatalf("trusted ACAO = %q", got)
	}
	if response.Header.Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("trusted CORS response did not allow credentials")
	}

	request, _ = http.NewRequest(http.MethodGet, env.url("/health"), nil)
	request.Header.Set("Origin", "https://evil.example")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("untrusted CORS request: %v", err)
	}
	response.Body.Close()
	if got := response.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("untrusted ACAO = %q, want empty", got)
	}
	if response.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("untrusted CORS response allowed credentials")
	}

	request, _ = http.NewRequest(http.MethodOptions, env.url("/api/videos"), nil)
	request.Header.Set("Origin", "https://evil.example")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("untrusted preflight: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("untrusted preflight = %d, want 403", response.StatusCode)
	}
}

func TestAPICacheControlPreventsAuthenticatedCaching(t *testing.T) {
	env := newTestEnv(t)
	response, body := doRequest(t, http.MethodGet, env.url("/videos"), "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("list videos = %d, body=%s", response.StatusCode, body)
	}
	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("API Cache-Control = %q, want no-store", got)
	}
}

func TestPasswordChangeRevokesOtherSessions(t *testing.T) {
	env := newTestEnv(t)
	var userID string
	if err := env.db.QueryRow(`SELECT id FROM users LIMIT 1`).Scan(&userID); err != nil {
		t.Fatalf("load user id: %v", err)
	}
	token, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("generate session token: %v", err)
	}
	other := &models.Session{
		ID:        "other-session",
		TokenHash: auth.HashToken(token),
		UserID:    userID,
		ExpiresAt: time.Now().Add(time.Hour),
		CreatedAt: time.Now(),
	}
	if err := db.NewSessionStore(env.db).Create(other); err != nil {
		t.Fatalf("create other session: %v", err)
	}
	checkOtherSession := func(want int) {
		t.Helper()
		request, _ := http.NewRequest(http.MethodGet, env.url("/api/auth/me"), nil)
		request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("other session request: %v", err)
		}
		response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("other session status = %d, want %d", response.StatusCode, want)
		}
	}
	checkOtherSession(http.StatusOK)

	body := `{"currentPassword":"password123","newPassword":"NewPassword1","newPasswordConfirm":"NewPassword1"}`
	response, responseBody := doRequest(t, http.MethodPost, env.url("/api/auth/password/change"), body, "application/json")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("change password = %d, body=%s", response.StatusCode, responseBody)
	}
	checkOtherSession(http.StatusUnauthorized)

	// The session that performed the change stays usable.
	response, responseBody = doRequest(t, http.MethodGet, env.url("/api/auth/me"), "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("current session after password change = %d, body=%s", response.StatusCode, responseBody)
	}
}

func TestPasswordChangeInvalidatesResetTokens(t *testing.T) {
	env := newTestEnv(t)
	var userID string
	if err := env.db.QueryRow(`SELECT id FROM users LIMIT 1`).Scan(&userID); err != nil {
		t.Fatalf("load user id: %v", err)
	}
	store := db.NewResetTokenStore(env.db)
	if err := store.Create(&models.PasswordResetToken{
		ID:        "reset-before-change",
		TokenHash: "reset-before-change-hash",
		UserID:    userID,
		ExpiresAt: time.Now().Add(time.Hour),
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("create reset token: %v", err)
	}
	body := `{"currentPassword":"password123","newPassword":"NewPassword1","newPasswordConfirm":"NewPassword1"}`
	response, responseBody := doRequest(t, http.MethodPost, env.url("/api/auth/password/change"), body, "application/json")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("change password = %d, body=%s", response.StatusCode, responseBody)
	}
	if _, err := store.GetValidByTokenHash("reset-before-change-hash"); !errors.Is(err, db.ErrResetTokenNotFound) {
		t.Fatalf("reset token after password change = %v, want ErrResetTokenNotFound", err)
	}
}
