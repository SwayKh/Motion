// Package quota enforces per-user and global resource limits for uploads and
// processing jobs.
//
// File-count and byte limits are derived from the database. In-flight upload
// reservations are tracked in memory under a mutex so concurrent uploads cannot
// race past the limits or corrupt the counter map. Job concurrency is enforced
// atomically in the database (see db.JobStore.CreateQueuedLimited) so it
// survives restarts and races between requests.
package quota

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"

	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/logger"
)

// ErrExceeded is returned when a quota would be exceeded.
var ErrExceeded = errors.New("quota exceeded")

// Manager tracks live upload reservations and validates storage quotas.
type Manager struct {
	db  *sql.DB
	cfg *config.Config

	mu            sync.Mutex
	activeUploads map[string]int
	reservedBytes map[string]int64
	reservedTotal int64
}

// New builds a quota Manager.
func New(database *sql.DB, cfg *config.Config) *Manager {
	return &Manager{
		db:            database,
		cfg:           cfg,
		activeUploads: make(map[string]int),
		reservedBytes: make(map[string]int64),
	}
}

// AcquireUpload reserves one in-flight upload slot and its byte size for a
// user, then verifies the configured file-count, byte and disk-space limits.
// The reservation is included in concurrent checks, so two uploads cannot both
// pass against the same free capacity. The returned release function must be
// called when the upload finishes.
func (m *Manager) AcquireUpload(userID string, incomingBytes int64) (func(), error) {
	if m == nil {
		return func() {}, nil
	}
	if userID == "" {
		return nil, fmt.Errorf("%w: authentication required", ErrExceeded)
	}
	if incomingBytes < 0 {
		incomingBytes = 0
	}

	m.mu.Lock()
	active := m.activeUploads[userID]
	if m.cfg.MaxActiveUploadsPerUser > 0 && active >= m.cfg.MaxActiveUploadsPerUser {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: too many simultaneous uploads", ErrExceeded)
	}
	m.activeUploads[userID] = active + 1
	m.reservedBytes[userID] += incomingBytes
	m.reservedTotal += incomingBytes
	reservedUser := m.reservedBytes[userID]
	reservedTotal := m.reservedTotal
	m.mu.Unlock()

	release := func() {
		m.mu.Lock()
		m.activeUploads[userID]--
		if m.activeUploads[userID] <= 0 {
			delete(m.activeUploads, userID)
		}
		m.reservedBytes[userID] -= incomingBytes
		if m.reservedBytes[userID] <= 0 {
			delete(m.reservedBytes, userID)
		}
		m.reservedTotal -= incomingBytes
		if m.reservedTotal < 0 {
			m.reservedTotal = 0
		}
		m.mu.Unlock()
	}

	if err := m.checkStorage(userID, active+1, reservedUser, reservedTotal); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// VerifyJob checks the output-count, storage and disk limits before a job is
// queued. Active jobs are counted as future outputs and their source size is
// used as a conservative estimate of the output they will add. The database
// enforces the output count atomically; this check covers the byte and disk
// limits that depend on completed outputs.
func (m *Manager) VerifyJob(userID string) error {
	if m == nil || userID == "" {
		return nil
	}
	m.mu.Lock()
	reservedTotal := m.reservedTotal
	m.mu.Unlock()
	return m.checkJobStorage(userID, reservedTotal)
}

func (m *Manager) checkJobStorage(userID string, reservedTotal int64) error {
	if m.cfg.MaxOutputsPerUser > 0 {
		var count int
		if err := m.db.QueryRow(`
			SELECT COUNT(1) FROM jobs
			WHERE user_id = ? AND status IN ('queued', 'processing', 'cancel_requested', 'completed')
		`, userID).Scan(&count); err != nil {
			return fmt.Errorf("checking output quota: %w", err)
		}
		if count >= m.cfg.MaxOutputsPerUser {
			return fmt.Errorf("%w: output limit reached", ErrExceeded)
		}
	}

	pending, err := m.pendingJobBytes(userID)
	if err != nil {
		return err
	}

	if m.cfg.MaxStoredBytesPerUser > 0 {
		used, err := m.usedBytes(userID)
		if err != nil {
			return err
		}
		if used+pending > m.cfg.MaxStoredBytesPerUser {
			return fmt.Errorf("%w: per-user storage limit reached", ErrExceeded)
		}
	}

	if m.cfg.MaxTotalStorageBytes > 0 {
		used, err := m.usedBytes("")
		if err != nil {
			return err
		}
		if used+pending+reservedTotal > m.cfg.MaxTotalStorageBytes {
			return fmt.Errorf("%w: server storage limit reached", ErrExceeded)
		}
	}

	if m.cfg.MinFreeDiskBytes > 0 {
		free, err := diskFree(m.cfg.OutputDir)
		if err != nil {
			logger.Error.Printf("checking free disk space: %v", err)
		} else {
			pendingAll, err := m.pendingJobBytes("")
			if err != nil {
				return err
			}
			if free < m.cfg.MinFreeDiskBytes+pendingAll+reservedTotal {
				return fmt.Errorf("%w: server is low on disk space", ErrExceeded)
			}
		}
	}
	return nil
}

// pendingJobBytes estimates the output bytes of queued/processing jobs from
// the source file size. Empty userID means all users.
func (m *Manager) pendingJobBytes(userID string) (int64, error) {
	query := `
		SELECT COALESCE(SUM(v.file_size), 0)
		FROM jobs j
		JOIN videos v ON v.id = j.video_id
		WHERE j.status IN ('queued', 'processing', 'cancel_requested')`
	args := []any{}
	if userID != "" {
		query += ` AND j.user_id = ?`
		args = append(args, userID)
	}
	var pending int64
	if err := m.db.QueryRow(query, args...).Scan(&pending); err != nil {
		return 0, fmt.Errorf("checking pending job storage: %w", err)
	}
	return pending, nil
}

// VerifyStorage rechecks the storage limits without making a reservation. It is
// used after a file has been written but before its database row is created, so
// a slow upload cannot exceed a limit that another upload filled in the
// meantime.
func (m *Manager) VerifyStorage(userID string) error {
	if m == nil || userID == "" {
		return nil
	}
	m.mu.Lock()
	active := m.activeUploads[userID]
	reservedUser := m.reservedBytes[userID]
	reservedTotal := m.reservedTotal
	m.mu.Unlock()
	return m.checkStorage(userID, active, reservedUser, reservedTotal)
}

func (m *Manager) checkStorage(userID string, active int, reservedUser, reservedTotal int64) error {
	if m.cfg.MaxSourceFilesPerUser > 0 {
		var count int
		if err := m.db.QueryRow(`SELECT COUNT(1) FROM videos WHERE user_id = ?`, userID).Scan(&count); err != nil {
			return fmt.Errorf("checking source-file quota: %w", err)
		}
		// Count in-flight uploads too: they are about to become rows.
		if count+active > m.cfg.MaxSourceFilesPerUser {
			return fmt.Errorf("%w: source file limit reached", ErrExceeded)
		}
	}

	if m.cfg.MaxOutputsPerUser > 0 {
		var count int
		if err := m.db.QueryRow(
			`SELECT COUNT(1) FROM jobs WHERE user_id = ? AND status = 'completed'`,
			userID,
		).Scan(&count); err != nil {
			return fmt.Errorf("checking output quota: %w", err)
		}
		if count >= m.cfg.MaxOutputsPerUser {
			return fmt.Errorf("%w: output limit reached", ErrExceeded)
		}
	}

	if m.cfg.MaxStoredBytesPerUser > 0 {
		used, err := m.usedBytes(userID)
		if err != nil {
			return err
		}
		if used+reservedUser > m.cfg.MaxStoredBytesPerUser {
			return fmt.Errorf("%w: per-user storage limit reached", ErrExceeded)
		}
	}

	if m.cfg.MaxTotalStorageBytes > 0 {
		used, err := m.usedBytes("")
		if err != nil {
			return err
		}
		if used+reservedTotal > m.cfg.MaxTotalStorageBytes {
			return fmt.Errorf("%w: server storage limit reached", ErrExceeded)
		}
	}

	if m.cfg.MinFreeDiskBytes > 0 {
		free, err := diskFree(m.cfg.OutputDir)
		if err != nil {
			// The disk guard is an availability safeguard, not a security
			// boundary. If it cannot be evaluated, log and allow the upload
			// rather than blocking legitimate work.
			logger.Error.Printf("checking free disk space: %v", err)
		} else if free < m.cfg.MinFreeDiskBytes+reservedTotal {
			return fmt.Errorf("%w: server is low on disk space", ErrExceeded)
		}
	}

	return nil
}

// usedBytes sums stored source files and completed job outputs, optionally for
// one user. Empty userID means all users.
func (m *Manager) usedBytes(userID string) (int64, error) {
	var (
		used int64
		err  error
	)
	if userID == "" {
		err = m.db.QueryRow(`
			SELECT COALESCE((SELECT SUM(file_size) FROM videos), 0) +
			       COALESCE((SELECT SUM(output_size) FROM jobs WHERE status = 'completed'), 0)
		`).Scan(&used)
	} else {
		err = m.db.QueryRow(`
			SELECT COALESCE((SELECT SUM(file_size) FROM videos WHERE user_id = ?), 0) +
			       COALESCE((SELECT SUM(output_size) FROM jobs WHERE user_id = ? AND status = 'completed'), 0)
		`, userID, userID).Scan(&used)
	}
	if err != nil {
		return 0, fmt.Errorf("checking storage quota: %w", err)
	}
	return used, nil
}
