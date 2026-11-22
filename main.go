package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/SwayKh/Motion/internal/api"
	"github.com/SwayKh/Motion/internal/auth"
	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/db"
	"github.com/SwayKh/Motion/internal/job"
	"github.com/SwayKh/Motion/internal/logger"
	"github.com/SwayKh/Motion/internal/mediacrypt"
	"github.com/SwayKh/Motion/internal/preview"
	"github.com/SwayKh/Motion/internal/storage"
)

func main() {
	// Keep newly created databases, media, backups and temp files private.
	// The service is single-user-owned in normal deployments; group/world
	// readability of password hashes or encrypted media is never desirable.
	syscall.Umask(0o077)
	logger.Init()

	cfg := config.Load()

	st, err := storage.New(cfg)
	if err != nil {
		log.Fatalf("initialising storage: %v", err)
	}

	// Migration subcommands operate on existing data and exit.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "encrypt-media":
			if err := runMediaMigration(cfg, st, true); err != nil {
				log.Fatalf("encrypt-media failed: %v", err)
			}
			return
		case "decrypt-media":
			if err := runMediaMigration(cfg, st, false); err != nil {
				log.Fatalf("decrypt-media failed: %v", err)
			}
			return
		case "claim-legacy":
			if len(os.Args) < 3 {
				log.Fatal("usage: motion claim-legacy <email>")
			}
			database, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
			if err != nil {
				log.Fatalf("opening database: %v", err)
			}
			defer database.Close()
			user, err := db.NewUserStore(database).GetByNormalizedEmail(auth.NormalizeEmail(os.Args[2]))
			if errors.Is(err, db.ErrUserNotFound) {
				log.Fatalf("no account found for %s", os.Args[2])
			}
			if err != nil {
				log.Fatalf("loading account: %v", err)
			}
			videos, jobs, err := db.ClaimUnownedMedia(database, user.ID)
			if err != nil {
				log.Fatalf("claiming legacy media: %v", err)
			}
			fmt.Printf("claimed %d video(s) and %d job(s) for %s\n", videos, jobs, user.Email)
			return
		default:
			log.Fatalf("unknown command %q", os.Args[1])
		}
	}

	if err := ensureDirectories(cfg, st); err != nil {
		log.Fatalf("failed creating directories: %v", err)
	}
	if st.EncryptionEnabled() {
		purgePreviewCache(cfg.PreviewDir)
	}

	database, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		log.Fatalf("opening database: %v", err)
	}
	defer database.Close()

	videoStore := db.NewVideoStore(database)
	jobStore := db.NewJobStore(database)
	warnIfEncryptedWithoutKey(database, st)
	warnIfUnownedMedia(database)
	manager := job.NewManager(jobStore, videoStore, st, cfg.MaxGlobalConcurrentJobs, cfg.JobTimeout)

	// Remove scratch files left behind by a previous crash before workers start.
	sweepTempFiles(cfg, st)

	if err := manager.Recover(); err != nil {
		logger.Error.Printf("failed to recover jobs: %v", err)
	}

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	manager.Start(ctx)
	go job.StartCleaner(videoStore, st, cfg.Retention, cfg.CleanupInterval, preview.New(cfg.PreviewDir))
	go startTokenCleaner(ctx, database, cfg)

	port := cfg.Port
	if port == "" {
		port = "8080"
	}
	if !strings.HasPrefix(port, ":") {
		port = ":" + port
	}

	server := &http.Server{
		Addr:              port,
		Handler:           api.NewRouterWithConfig(database, manager, "./web", cfg, st),
		ReadHeaderTimeout: 10 * time.Second,
		// Uploads and synchronous preview generation can be slow; these caps
		// still stop slow-body/slow-read clients from holding connections open.
		ReadTimeout:  10 * time.Minute,
		WriteTimeout: 10 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}

	logger.Info.Printf("Starting server on %s (encryption=%v)...", port, st.EncryptionEnabled())

	serverErr := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		logger.Error.Printf("server failed: %v", err)
		stop()
	case <-ctx.Done():
		logger.Info.Println("shutdown requested")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error.Printf("server shutdown failed: %v", err)
	}

	manager.Stop()
	logger.Info.Println("server stopped")
}

// warnIfEncryptedWithoutKey makes a missing key visible at startup instead of
// only when a user tries to open encrypted media.
func warnIfEncryptedWithoutKey(database *sql.DB, st *storage.Manager) {
	if st.EncryptionEnabled() {
		return
	}
	var count int
	err := database.QueryRow(`
		SELECT
			(SELECT COUNT(1) FROM videos WHERE encrypted = 1 OR output_encrypted = 1) +
			(SELECT COUNT(1) FROM jobs WHERE encrypted = 1)
	`).Scan(&count)
	if err != nil {
		logger.Error.Printf("checking encrypted media at startup: %v", err)
		return
	}
	if count > 0 {
		logger.Error.Printf(
			"MOTION_ENCRYPTION_KEY is not set but %d encrypted file record(s) exist; encrypted media cannot be read until the key is restored",
			count,
		)
	}
}

// warnIfUnownedMedia points operators at the claim-legacy command. Rows
// created before accounts existed are excluded from retention cleanup, so they
// stay on disk until they are deliberately assigned to an account.
func warnIfUnownedMedia(database *sql.DB) {
	videos, jobs, err := db.CountUnownedMedia(database)
	if err != nil {
		logger.Error.Printf("checking unowned media at startup: %v", err)
		return
	}
	if videos+jobs > 0 {
		logger.Error.Printf(
			"%d video(s) and %d job(s) have no owner and are hidden from every account; run `motion claim-legacy <email>` to assign them (cleanup skips them until claimed)",
			videos, jobs,
		)
	}
}

func ensureDirectories(cfg *config.Config, st *storage.Manager) error {
	if cfg.DataDir != "" {
		if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(cfg.DataDir, 0o700); err != nil {
			return err
		}
	}
	return st.EnsureDirs()
}

// startTokenCleaner periodically removes expired sessions, password-reset tokens
// and email-verification tokens so the auth tables do not grow without bound.
func startTokenCleaner(ctx context.Context, database *sql.DB, cfg *config.Config) {
	interval := cfg.CleanupInterval
	if interval <= 0 {
		interval = time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	sessions := db.NewSessionStoreWithConfig(database, cfg.SessionIdleTTL, cfg.SessionTTL)
	resets := db.NewResetTokenStore(database)
	verifications := db.NewVerificationTokenStore(database)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			if _, err := sessions.DeleteExpired(now); err != nil {
				logger.Error.Printf("session cleanup failed err=%v", err)
			}
			if _, err := resets.DeleteExpired(now); err != nil {
				logger.Error.Printf("reset token cleanup failed err=%v", err)
			}
			if _, err := verifications.DeleteExpired(now); err != nil {
				logger.Error.Printf("verification token cleanup failed err=%v", err)
			}
		}
	}
}

// sweepTempFiles deletes scratch files older than the retention window. It is
// best effort and only ever touches the configured temp directory.
func sweepTempFiles(cfg *config.Config, st *storage.Manager) {
	dir := st.TempDir()
	if dir == "" {
		return
	}
	cutoff := time.Now().Add(-cfg.Retention)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.IsDir() {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// runMediaMigration walks every stored file and encrypts or decrypts it in
// place, updating the database keys. It is idempotent and safe to re-run.
func runMediaMigration(cfg *config.Config, st *storage.Manager, encrypt bool) error {
	if !st.EncryptionEnabled() {
		return errors.New("MOTION_ENCRYPTION_KEY must be set to migrate media")
	}
	if err := st.EnsureDirs(); err != nil {
		return err
	}

	database, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		return err
	}
	defer database.Close()

	videos := db.NewVideoStore(database)
	jobs := db.NewJobStore(database)

	var (
		errs      []error
		processed int
	)
	fail := func(format string, args ...any) {
		logger.Error.Printf(format, args...)
		errs = append(errs, fmt.Errorf(format, args...))
	}

	// A file can be referenced by both a video row and a job row. Remember the
	// wrapped key and whether a path was already processed so the same file is
	// never encrypted or decrypted twice.
	keys := make(map[string]string)
	decrypted := make(map[string]bool)

	processEncrypt := func(path string) (string, bool) {
		if path == "" {
			return "", false
		}
		if key, ok := keys[path]; ok {
			return key, true
		}
		if _, err := os.Stat(path); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				fail("checking %s: %v", path, err)
			}
			return "", false
		}
		already, err := mediacrypt.IsEncryptedFile(path)
		if err != nil {
			fail("checking encryption header for %s: %v", path, err)
			return "", false
		}
		if already {
			// A previous run may have replaced the file before the database
			// update. The sidecar holds the wrapped key for exactly this case.
			if data, err := os.ReadFile(st.KeySidecarPath(path)); err == nil && len(data) > 0 {
				key := strings.TrimSpace(string(data))
				keys[path] = key
				return key, true
			}
			fail("file %s is already encrypted but its wrapped key is missing; refusing to double-encrypt", path)
			return "", false
		}
		key, err := st.EncryptInPlace(path)
		if err != nil {
			fail("encrypting %s: %v", path, err)
			return "", false
		}
		keys[path] = key
		return key, true
	}

	decrypt := func(path, wrappedKey string) bool {
		if path == "" {
			return false
		}
		if decrypted[path] {
			return true
		}
		if _, err := os.Stat(path); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				fail("checking %s: %v", path, err)
			}
			return false
		}
		already, err := mediacrypt.IsEncryptedFile(path)
		if err != nil {
			fail("checking encryption header for %s: %v", path, err)
			return false
		}
		if !already {
			// The database flag is stale; the file is already plaintext.
			decrypted[path] = true
			return true
		}
		if wrappedKey == "" {
			if data, err := os.ReadFile(st.KeySidecarPath(path)); err == nil && len(data) > 0 {
				wrappedKey = strings.TrimSpace(string(data))
			}
		}
		if wrappedKey == "" {
			fail("file %s is encrypted but no wrapped key is available", path)
			return false
		}
		if err := st.DecryptInPlace(path, wrappedKey); err != nil {
			fail("decrypting %s: %v", path, err)
			return false
		}
		decrypted[path] = true
		return true
	}

	allVideos, err := videos.ListAll()
	if err != nil {
		return err
	}
	for i := range allVideos {
		video := &allVideos[i]
		if encrypt {
			if !video.Encrypted {
				if key, ok := processEncrypt(video.OriginalPath); ok {
					if err := videos.SetOriginalEncryption(video.ID, true, key); err != nil {
						fail("recording original encryption for %s: %v", video.ID, err)
					} else {
						processed++
						_ = os.Remove(st.KeySidecarPath(video.OriginalPath))
					}
				}
			} else {
				_ = os.Remove(st.KeySidecarPath(video.OriginalPath))
			}
			if !video.OutputEncrypted {
				if key, ok := processEncrypt(video.OutputPath); ok {
					if err := videos.SetOutputEncryption(video.ID, true, key); err != nil {
						fail("recording output encryption for %s: %v", video.ID, err)
					} else {
						processed++
						_ = os.Remove(st.KeySidecarPath(video.OutputPath))
					}
				}
			} else {
				_ = os.Remove(st.KeySidecarPath(video.OutputPath))
			}
			continue
		}

		if video.Encrypted {
			if decrypt(video.OriginalPath, video.EncKey) {
				if err := videos.SetOriginalEncryption(video.ID, false, ""); err != nil {
					fail("recording original decryption for %s: %v", video.ID, err)
				} else {
					processed++
					_ = os.Remove(st.KeySidecarPath(video.OriginalPath))
				}
			}
		}
		if video.OutputEncrypted {
			if decrypt(video.OutputPath, video.OutputEncKey) {
				if err := videos.SetOutputEncryption(video.ID, false, ""); err != nil {
					fail("recording output decryption for %s: %v", video.ID, err)
				} else {
					processed++
					_ = os.Remove(st.KeySidecarPath(video.OutputPath))
				}
			}
		}
	}

	allJobs, err := jobs.ListAll()
	if err != nil {
		return err
	}
	for i := range allJobs {
		jobRecord := &allJobs[i]
		if encrypt {
			if !jobRecord.Encrypted {
				if key, ok := processEncrypt(jobRecord.OutputPath); ok {
					if err := jobs.SetOutputEncryption(jobRecord.ID, true, key); err != nil {
						fail("recording job encryption for %s: %v", jobRecord.ID, err)
					} else {
						processed++
						_ = os.Remove(st.KeySidecarPath(jobRecord.OutputPath))
					}
				}
			} else {
				_ = os.Remove(st.KeySidecarPath(jobRecord.OutputPath))
			}
			continue
		}
		if jobRecord.Encrypted {
			// A completed job and its video normally share the same output
			// path. The video loop decrypts it once; this loop only clears the
			// job's flag instead of decrypting the same file again.
			if decrypt(jobRecord.OutputPath, jobRecord.EncKey) {
				if err := jobs.SetOutputEncryption(jobRecord.ID, false, ""); err != nil {
					fail("recording job decryption for %s: %v", jobRecord.ID, err)
				} else {
					processed++
					_ = os.Remove(st.KeySidecarPath(jobRecord.OutputPath))
				}
			}
		}
	}

	action := "encrypted"
	if !encrypt {
		action = "decrypted"
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d media migration error(s) after %d file(s): %w", len(errs), processed, errors.Join(errs...))
	}
	fmt.Printf("%s media migration complete (%d file(s))\n", action, processed)
	return nil
}

// purgePreviewCache removes derived plaintext previews when encryption at rest
// is enabled. Previews are regenerated on demand and never written to disk in
// that mode, so leftovers from before encryption was enabled must not remain.
func purgePreviewCache(dir string) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "strip_") && !strings.HasPrefix(name, "wave_") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err == nil {
			removed++
		}
	}
	if removed > 0 {
		logger.Info.Printf("removed %d plaintext preview cache file(s) because encryption is enabled", removed)
	}
}
