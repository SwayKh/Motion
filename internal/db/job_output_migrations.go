package db

import "database/sql"

// migrateJobOutputSize records the size of a completed job's output so storage
// quotas can account for processed files, not just source uploads. Existing
// completed jobs default to 0; their outputs are still counted once re-rendered.
func migrateJobOutputSize(tx *sql.Tx) error {
	return ensureColumn(tx, "jobs", "output_size", "INTEGER NOT NULL DEFAULT 0")
}
