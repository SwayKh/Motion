package db

import (
	"errors"
	"testing"
	"time"

	"github.com/SwayKh/Motion/internal/models"
)

func TestResetTokenWorksWithNonUTCLocalTimezone(t *testing.T) {
	database := openTestDB(t)
	insertTestUser(t, database, "reset-user")

	oldLocal := time.Local
	time.Local = time.FixedZone("TEST", -8*60*60)
	t.Cleanup(func() { time.Local = oldLocal })

	store := NewResetTokenStore(database)
	now := time.Now()
	token := &models.PasswordResetToken{
		ID:        "reset-token",
		TokenHash: "reset-hash",
		UserID:    "reset-user",
		ExpiresAt: now.Add(15 * time.Minute),
		CreatedAt: now,
	}
	if err := store.Create(token); err != nil {
		t.Fatalf("create reset token: %v", err)
	}

	if _, err := store.GetValidByTokenHash("reset-hash"); err != nil {
		t.Fatalf("get valid reset token: %v", err)
	}
	if err := store.ConsumeTokenAndResetPassword("reset-user", "reset-hash", "new-hash"); err != nil {
		t.Fatalf("consume reset token: %v", err)
	}
	if _, err := store.GetValidByTokenHash("reset-hash"); !errors.Is(err, ErrResetTokenNotFound) {
		t.Fatalf("consumed token error = %v, want ErrResetTokenNotFound", err)
	}
}

func TestReplaceForUserInvalidatesEarlierTokens(t *testing.T) {
	database := openTestDB(t)
	insertTestUser(t, database, "reset-user-2")

	store := NewResetTokenStore(database)
	now := time.Now()
	if err := store.Create(&models.PasswordResetToken{
		ID: "old", TokenHash: "old-hash", UserID: "reset-user-2",
		ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create old token: %v", err)
	}
	if err := store.ReplaceForUser(&models.PasswordResetToken{
		ID: "new", TokenHash: "new-hash", UserID: "reset-user-2",
		ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}); err != nil {
		t.Fatalf("replace token: %v", err)
	}
	if _, err := store.GetValidByTokenHash("old-hash"); !errors.Is(err, ErrResetTokenNotFound) {
		t.Fatalf("old token error = %v, want ErrResetTokenNotFound", err)
	}
	if _, err := store.GetValidByTokenHash("new-hash"); err != nil {
		t.Fatalf("new token should be valid: %v", err)
	}
}
