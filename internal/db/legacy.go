package db

import (
	"database/sql"
	"fmt"
)

// CountUnownedMedia returns legacy video and job rows created before accounts
// existed. They are intentionally excluded from retention cleanup until an
// operator assigns them to a user with ClaimUnownedMedia.
func CountUnownedMedia(database *sql.DB) (videos, jobs int, err error) {
	if err := database.QueryRow(`SELECT COUNT(1) FROM videos WHERE user_id IS NULL`).Scan(&videos); err != nil {
		return 0, 0, fmt.Errorf("counting unowned videos: %w", err)
	}
	if err := database.QueryRow(`SELECT COUNT(1) FROM jobs WHERE user_id IS NULL`).Scan(&jobs); err != nil {
		return 0, 0, fmt.Errorf("counting unowned jobs: %w", err)
	}
	return videos, jobs, nil
}

// ClaimUnownedMedia assigns every ownerless video and job to userID. It is used
// by the claim-legacy command so media from a pre-auth installation remains
// reachable after an upgrade.
func ClaimUnownedMedia(database *sql.DB, userID string) (videos, jobs int64, err error) {
	tx, err := database.Begin()
	if err != nil {
		return 0, 0, fmt.Errorf("starting legacy media claim: %w", err)
	}
	defer tx.Rollback()

	result, err := tx.Exec(`UPDATE videos SET user_id = ? WHERE user_id IS NULL`, userID)
	if err != nil {
		return 0, 0, fmt.Errorf("claiming unowned videos: %w", err)
	}
	videos, _ = result.RowsAffected()

	result, err = tx.Exec(`UPDATE jobs SET user_id = ? WHERE user_id IS NULL`, userID)
	if err != nil {
		return 0, 0, fmt.Errorf("claiming unowned jobs: %w", err)
	}
	jobs, _ = result.RowsAffected()

	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("committing legacy media claim: %w", err)
	}
	return videos, jobs, nil
}

// CountEncryptedMedia reports rows whose files require the master encryption
// key. It is used at startup and by readiness checks so a missing key is not
// silently reported as healthy.
func CountEncryptedMedia(database *sql.DB) (int, error) {
	var count int
	err := database.QueryRow(`
		SELECT
			(SELECT COUNT(1) FROM videos WHERE encrypted = 1 OR output_encrypted = 1) +
			(SELECT COUNT(1) FROM jobs WHERE encrypted = 1)
	`).Scan(&count)
	return count, err
}

// FirstEncryptedKey returns one wrapped per-file key from an encrypted media
// row (possibly an empty string when the row is inconsistent). Readiness uses it
// to check that the configured master key can actually unwrap existing media
// keys.
func FirstEncryptedKey(database *sql.DB) (string, bool, error) {
	var key string
	err := database.QueryRow(`
		SELECT CASE
			WHEN encrypted = 1 AND COALESCE(enc_key, '') <> '' THEN enc_key
			WHEN output_encrypted = 1 THEN COALESCE(output_enc_key, '')
			ELSE ''
		END
		FROM videos
		WHERE encrypted = 1 OR output_encrypted = 1
		LIMIT 1
	`).Scan(&key)
	if err == nil {
		return key, true, nil
	}
	if err != sql.ErrNoRows {
		return "", false, err
	}
	err = database.QueryRow(`
		SELECT COALESCE(enc_key, '') FROM jobs
		WHERE encrypted = 1
		LIMIT 1
	`).Scan(&key)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return key, true, nil
}
