package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenUpgradesLegacyUsersTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-users.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open raw database: %v", err)
	}
	if _, err := raw.Exec(`
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		INSERT INTO schema_migrations (version) VALUES (1), (2);
	`); err != nil {
		t.Fatalf("prepare migration table: %v", err)
	}
	tx, err := raw.Begin()
	if err != nil {
		t.Fatalf("begin setup: %v", err)
	}
	if err := migrateVideos(tx); err != nil {
		t.Fatalf("create videos schema: %v", err)
	}
	if err := migrateJobs(tx); err != nil {
		t.Fatalf("create jobs schema: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit setup: %v", err)
	}
	if _, err := raw.Exec(`
		CREATE TABLE users (
			id TEXT PRIMARY KEY,
			email TEXT NOT NULL,
			normalized_email TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL
		);
		INSERT INTO users (id, email, normalized_email, password_hash)
		VALUES ('legacy-user', 'legacy@example.com', 'legacy@example.com', 'hash');
	`); err != nil {
		t.Fatalf("create legacy users table: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw database: %v", err)
	}

	database, err := Open(path)
	if err != nil {
		t.Fatalf("open upgraded database: %v", err)
	}
	defer database.Close()

	user, err := NewUserStore(database).GetByID("legacy-user")
	if err != nil {
		t.Fatalf("load upgraded user: %v", err)
	}
	if user.Role != "user" || user.Status != "active" || !user.EmailVerified {
		t.Fatalf("upgraded user = role=%q status=%q verified=%v", user.Role, user.Status, user.EmailVerified)
	}
	if user.EmailVerifiedAt == nil {
		t.Fatal("upgraded user has no verification timestamp")
	}
}
