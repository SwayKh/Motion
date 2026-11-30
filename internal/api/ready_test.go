package api

import (
	"net/http"
	"os"
	"testing"

	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/mediacrypt"
)

func TestReadinessRequiresDatabaseAndWritableStorage(t *testing.T) {
	env := newTestEnv(t)
	if err := os.MkdirAll("data/tmp", 0o700); err != nil {
		t.Fatalf("create readiness temp dir: %v", err)
	}

	for _, path := range []string{"/ready", "/api/ready"} {
		response, body := doRequest(t, http.MethodGet, env.url(path), "", "")
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d, body=%s, want 200", path, response.StatusCode, body)
		}
	}

	// A closed database must make the process not-ready while liveness still
	// succeeds. This is what prevents a container with a broken database from
	// being reported healthy.
	if err := env.db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	response, body := doRequest(t, http.MethodGet, env.url("/ready"), "", "")
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("ready with closed database = %d, body=%s, want 503", response.StatusCode, body)
	}
	response, body = doRequest(t, http.MethodGet, env.url("/health"), "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("liveness with closed database = %d, body=%s, want 200", response.StatusCode, body)
	}
}

func TestReadinessFailsWithoutKeyForEncryptedMedia(t *testing.T) {
	env := newTestEnv(t)
	if err := os.MkdirAll("data/tmp", 0o700); err != nil {
		t.Fatalf("create readiness temp dir: %v", err)
	}
	if _, err := env.db.Exec(`
		INSERT INTO videos (id, original_path, status, encrypted)
		VALUES ('encrypted-without-key', 'uploads/missing.mp4', 'uploaded', 1)
	`); err != nil {
		t.Fatalf("insert encrypted video: %v", err)
	}
	response, body := doRequest(t, http.MethodGet, env.url("/ready"), "", "")
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("ready without key = %d, body=%s, want 503", response.StatusCode, body)
	}
}

func TestReadinessFailsWithWrongEncryptionKey(t *testing.T) {
	key, err := mediacrypt.GenerateMasterKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	otherKey, err := mediacrypt.GenerateMasterKey()
	if err != nil {
		t.Fatalf("generate other key: %v", err)
	}
	km, err := mediacrypt.NewKeyManager(otherKey)
	if err != nil {
		t.Fatalf("other key manager: %v", err)
	}
	wrapped, err := km.Wrap(make([]byte, 32))
	if err != nil {
		t.Fatalf("wrap key: %v", err)
	}

	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.EncryptionKey = key
	})
	if _, err := env.db.Exec(`
		INSERT INTO videos (id, original_path, status, encrypted, enc_key)
		VALUES ('wrong-key', 'uploads/missing.mp4', 'uploaded', 1, ?)
	`, wrapped); err != nil {
		t.Fatalf("insert encrypted video: %v", err)
	}
	response, body := doRequest(t, http.MethodGet, env.url("/ready"), "", "")
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("ready with wrong key = %d, body=%s, want 503", response.StatusCode, body)
	}
}

func TestReadinessFailsWhenEncryptedRowHasNoWrappedKey(t *testing.T) {
	key, err := mediacrypt.GenerateMasterKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.EncryptionKey = key
	})
	if _, err := env.db.Exec(`
		INSERT INTO videos (id, original_path, status, encrypted)
		VALUES ('missing-wrapped-key', 'uploads/missing.mp4', 'uploaded', 1)
	`); err != nil {
		t.Fatalf("insert encrypted video: %v", err)
	}
	response, body := doRequest(t, http.MethodGet, env.url("/ready"), "", "")
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("ready with missing wrapped key = %d, body=%s, want 503", response.StatusCode, body)
	}
}
