package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSensitiveModelFieldsAreNotSerialized(t *testing.T) {
	user := User{PasswordHash: "password-hash", NormalizedEmail: "normalized@example.com"}
	payload, err := json.Marshal(user)
	if err != nil {
		t.Fatalf("marshal user: %v", err)
	}
	for _, secret := range []string{"password-hash", "normalized@example.com", "PasswordHash", "NormalizedEmail"} {
		if strings.Contains(string(payload), secret) {
			t.Fatalf("user JSON exposed %q: %s", secret, payload)
		}
	}

	video := Video{
		OriginalPath: "uploads/secret.mp4",
		OutputPath:   "outputs/secret.mp4",
		EncKey:       "wrapped-key",
		OutputEncKey: "output-key",
		Operations:   `{"operations":[]}`,
	}
	payload, err = json.Marshal(video)
	if err != nil {
		t.Fatalf("marshal video: %v", err)
	}
	for _, secret := range []string{"uploads/secret.mp4", "outputs/secret.mp4", "wrapped-key", "output-key", `"operations":[]`} {
		if strings.Contains(string(payload), secret) {
			t.Fatalf("video JSON exposed %q: %s", secret, payload)
		}
	}

	job := Job{SourcePath: "uploads/secret.mp4", OutputPath: "outputs/secret.mp4", EncKey: "wrapped-key", Operations: `{"operations":[]}`}
	payload, err = json.Marshal(job)
	if err != nil {
		t.Fatalf("marshal job: %v", err)
	}
	for _, secret := range []string{"uploads/secret.mp4", "outputs/secret.mp4", "wrapped-key", `"operations":[]`} {
		if strings.Contains(string(payload), secret) {
			t.Fatalf("job JSON exposed %q: %s", secret, payload)
		}
	}

	session := Session{TokenHash: "token-hash"}
	payload, _ = json.Marshal(session)
	if strings.Contains(string(payload), "token-hash") {
		t.Fatalf("session JSON exposed token hash: %s", payload)
	}
	reset := PasswordResetToken{TokenHash: "reset-hash"}
	payload, _ = json.Marshal(reset)
	if strings.Contains(string(payload), "reset-hash") {
		t.Fatalf("reset token JSON exposed hash: %s", payload)
	}
	verification := EmailVerificationToken{TokenHash: "verify-hash"}
	payload, _ = json.Marshal(verification)
	if strings.Contains(string(payload), "verify-hash") {
		t.Fatalf("verification token JSON exposed hash: %s", payload)
	}
}
