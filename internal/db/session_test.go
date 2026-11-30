package db

import (
	"errors"
	"testing"
	"time"

	"github.com/SwayKh/Motion/internal/models"
)

func TestSessionLifecycleEnforcesAbsoluteIdleAndRevocation(t *testing.T) {
	database := openTestDB(t)
	insertTestUser(t, database, "session-user")
	store := NewSessionStoreWithConfig(database, time.Hour, 2*time.Hour)
	now := time.Now()

	create := func(id, hash string, expiresAt time.Time, createdAt time.Time) *models.Session {
		t.Helper()
		session := &models.Session{
			ID:        id,
			TokenHash: hash,
			UserID:    "session-user",
			ExpiresAt: expiresAt,
			CreatedAt: createdAt,
		}
		if err := store.Create(session); err != nil {
			t.Fatalf("create session %s: %v", id, err)
		}
		return session
	}

	active := create("active", "active-hash", now.Add(2*time.Hour), now)
	if _, err := store.GetValidByTokenHash(active.TokenHash); err != nil {
		t.Fatalf("active session: %v", err)
	}
	if err := store.Touch(active.ID); err != nil {
		t.Fatalf("touch session: %v", err)
	}

	idle := create("idle", "idle-hash", now.Add(2*time.Hour), now)
	if _, err := database.Exec(`UPDATE sessions SET last_activity_at = ? WHERE id = ?`, now.Add(-2*time.Hour), idle.ID); err != nil {
		t.Fatalf("age idle session: %v", err)
	}
	if _, err := store.GetValidByTokenHash(idle.TokenHash); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("idle session error = %v, want ErrSessionExpired", err)
	}

	expired := create("expired", "expired-hash", now.Add(-time.Minute), now.Add(-3*time.Hour))
	if _, err := store.GetValidByTokenHash(expired.TokenHash); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("absolute-expired session error = %v, want ErrSessionExpired", err)
	}

	revoked := create("revoked", "revoked-hash", now.Add(2*time.Hour), now)
	if err := store.Revoke(revoked.ID); err != nil {
		t.Fatalf("revoke session: %v", err)
	}
	if _, err := store.GetValidByTokenHash(revoked.TokenHash); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("revoked session error = %v, want ErrSessionRevoked", err)
	}

	if _, err := store.GetValidByTokenHash("missing-hash"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("missing session error = %v, want ErrSessionNotFound", err)
	}

	removed, err := store.DeleteExpired(now)
	if err != nil {
		t.Fatalf("delete expired sessions: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed sessions = %d, want absolute-expired + revoked", removed)
	}
	if _, err := store.GetValidByTokenHash(active.TokenHash); err != nil {
		t.Fatalf("cleanup removed active session: %v", err)
	}
}
