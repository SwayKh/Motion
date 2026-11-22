package db

import (
	"database/sql"
	"errors"
	"time"
)

func (s *ResetTokenStore) ConsumeTokenAndResetPassword(userID, tokenHash, newPasswordHash string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Compare the expiry in Go. Reset rows are written with a Go time value,
	// which carries a local timezone offset; comparing that text against
	// SQLite's UTC CURRENT_TIMESTAMP is wrong on non-UTC hosts.
	var expiresAt time.Time
	var usedAt sql.NullTime
	err = tx.QueryRow(`
		SELECT expires_at, used_at
		FROM password_reset_tokens
		WHERE token_hash = ?
	`, tokenHash).Scan(&expiresAt, &usedAt)
	if errors.Is(err, sql.ErrNoRows) || usedAt.Valid || time.Now().After(expiresAt) {
		return errors.New("invalid or expired token")
	}
	if err != nil {
		return err
	}

	// Consume the token atomically. The used_at guard makes two concurrent
	// resets race safely: only one can update the row.
	res, err := tx.Exec(`UPDATE password_reset_tokens SET used_at = CURRENT_TIMESTAMP WHERE token_hash = ? AND used_at IS NULL`, tokenHash)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return errors.New("invalid or expired token")
	}

	// Update password
	res, err = tx.Exec(`UPDATE users SET password_hash = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, newPasswordHash, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrUserNotFound
	}

	// Revoke sessions and invalidate every other outstanding reset link.
	if _, err := tx.Exec(`UPDATE sessions SET revoked_at = CURRENT_TIMESTAMP WHERE user_id = ? AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM password_reset_tokens WHERE user_id = ?`, userID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}
