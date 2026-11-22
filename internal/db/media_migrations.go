package db

import "database/sql"

// migrateMediaMetadata records the kind of stored asset (video or image) and the
// source frame rate. Both columns are additive with defaults so existing rows
// keep working and older uploads are treated as videos at an unknown rate.
func migrateMediaMetadata(tx *sql.Tx) error {
	columns := []struct {
		table  string
		column string
		decl   string
	}{
		{"videos", "media_kind", "TEXT NOT NULL DEFAULT 'video'"},
		{"videos", "fps", "REAL NOT NULL DEFAULT 0"},
	}
	for _, c := range columns {
		if err := ensureColumn(tx, c.table, c.column, c.decl); err != nil {
			return err
		}
	}
	return nil
}
