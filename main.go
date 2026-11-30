package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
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

	"github.com/google/uuid"
)

func main() {
	// Keep newly created databases, media, backups and temp files private.
	// The service is single-user-owned in normal deployments; group/world
	// readability of password hashes or encrypted media is never desirable.
	syscall.Umask(0o077)
	logger.Init()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("configuration error: %v", err)
	}
	warnInsecureProductionConfig(cfg)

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
			if err := ensureDataDir(cfg); err != nil {
				log.Fatalf("preparing data directory: %v", err)
			}
			dbPath := filepath.Join(cfg.DataDir, "app.db")
			info, err := os.Stat(dbPath)
			if err != nil {
				log.Fatalf("database not found at %s: %v", dbPath, err)
			}
			if info.Size() == 0 {
				log.Fatalf("database at %s is empty; refusing to create a new schema", dbPath)
			}
			database, err := db.Open(dbPath)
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
	warnIfEncryptionKeyMismatch(database, st)
	warnIfUnownedMedia(database)
	manager := job.NewManager(jobStore, videoStore, st, cfg.MaxGlobalConcurrentJobs, cfg.JobTimeout)

	// Remove Motion-created scratch entries left behind by a previous crash
	// before workers start. Some of them can be decrypted media, so clear them
	// unconditionally rather than waiting for the retention window.
	clearTempFiles(st)
	clearMigrationArtifacts(database, st)
	clearOutputParts(st)

	if err := manager.Recover(); err != nil {
		_ = database.Close()
		log.Fatalf("recovering interrupted jobs: %v", err)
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

	if _, err := os.Stat("./web/index.html"); err != nil {
		logger.Error.Printf("WARNING: static frontend not found at ./web/index.html; API routes will still work: %v", err)
	}

	logger.Info.Printf("Starting server on %s (encryption=%v)...", port, st.EncryptionEnabled())

	serverErr := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	var runErr error
	select {
	case runErr = <-serverErr:
		logger.Error.Printf("server failed: %v", runErr)
		stop()
	case <-ctx.Done():
		logger.Info.Println("shutdown requested")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error.Printf("server shutdown failed: %v", err)
		if runErr == nil {
			runErr = err
		}
	}

	manager.Stop()
	logger.Info.Println("server stopped")
	if runErr != nil {
		// A bind failure or an incomplete graceful shutdown must be visible to
		// Docker/systemd as a failed process, not as a successful exit.
		_ = database.Close()
		os.Exit(1)
	}
}

// warnInsecureProductionConfig highlights settings that are legal but usually
// wrong for a public deployment. It does not fail startup because a local
// production-mode instance behind plain HTTP can be intentional.
func warnInsecureProductionConfig(cfg *config.Config) {
	if !strings.EqualFold(cfg.Env, "production") {
		return
	}
	if u, err := url.Parse(cfg.BaseURL); err == nil {
		switch strings.ToLower(u.Hostname()) {
		case "localhost", "127.0.0.1", "::1":
			logger.Error.Printf("WARNING: BASE_URL is %q; verification and password-reset links will point at localhost", cfg.BaseURL)
		}
		if u.Scheme != "https" {
			logger.Error.Printf("WARNING: BASE_URL uses %s while APP_ENV=production; public links should use https", u.Scheme)
		}
	}
	if !cfg.SecureCookies {
		logger.Error.Printf("WARNING: SECURE_COOKIES is disabled while APP_ENV=production")
	}
}

// warnIfEncryptedWithoutKey makes a missing key visible at startup instead of
// only when a user tries to open encrypted media.
func warnIfEncryptedWithoutKey(database *sql.DB, st *storage.Manager) {
	if st.EncryptionEnabled() {
		return
	}
	count, err := db.CountEncryptedMedia(database)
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

// warnIfEncryptionKeyMismatch detects a valid base64 key that cannot unwrap
// existing media keys. Readiness also checks this; the startup log makes the
// cause obvious without requiring a failed request.
func warnIfEncryptionKeyMismatch(database *sql.DB, st *storage.Manager) {
	if !st.EncryptionEnabled() {
		return
	}
	wrapped, ok, err := db.FirstEncryptedKey(database)
	if err != nil {
		logger.Error.Printf("checking encryption key against existing media: %v", err)
		return
	}
	if ok {
		if err := st.ValidateWrappedKey(wrapped); err != nil {
			logger.Error.Printf("MOTION_ENCRYPTION_KEY cannot unwrap existing encrypted media: %v", err)
		}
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

func ensureDataDir(cfg *config.Config) error {
	if cfg.DataDir == "" {
		return nil
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	return os.Chmod(cfg.DataDir, 0o700)
}

func ensureDirectories(cfg *config.Config, st *storage.Manager) error {
	if err := ensureDataDir(cfg); err != nil {
		return err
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

// clearTempFiles removes every Motion-created scratch entry at startup. Workers have not
// started yet, so nothing in this directory is in use. Some scratch files are
// decrypted media, so leaving recent ones around would weaken encryption at
// rest after a crash.
func clearTempFiles(st *storage.Manager) {
	dir := st.TempDir()
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logger.Error.Printf("reading temp directory %s for startup cleanup: %v", dir, err)
		}
		return
	}
	removed := 0
	for _, entry := range entries {
		if !isManagedTempName(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err := os.RemoveAll(path); err != nil {
			logger.Error.Printf("removing stale scratch entry %s: %v", path, err)
		} else {
			removed++
		}
	}
	if removed > 0 {
		logger.Info.Printf("removed %d stale scratch entr(ies) from %s", removed, dir)
	}
}

// clearOutputParts removes partial render files and stale readiness probes left
// by a crash. No worker is running at this point, so every hidden .part file in
// outputs is an orphan.
func clearOutputParts(st *storage.Manager) {
	entries, err := os.ReadDir(st.OutputDir())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logger.Error.Printf("reading output directory %s for partial cleanup: %v", st.OutputDir(), err)
		}
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		isPart := strings.HasPrefix(name, ".") && strings.Contains(name, ".part")
		if !isPart && !strings.HasPrefix(name, "motion-ready-") {
			continue
		}
		path := filepath.Join(st.OutputDir(), name)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Error.Printf("removing orphaned partial output %s: %v", path, err)
		}
	}
}

// isManagedTempName limits startup cleanup to names Motion creates. This keeps
// a misconfigured temp directory from deleting unrelated files or the database.
func isManagedTempName(name string) bool {
	return strings.HasPrefix(name, "motion-")
}

// clearMigrationArtifacts removes temporary plaintext/ciphertext files left by
// an interrupted encrypt-media or decrypt-media run. It only touches paths that
// are referenced by the database and contained by managed storage, so a custom
// upload/output directory cannot lose unrelated .dec/.enc files. The wrapped-key
// sidecars are deliberately retained: they are needed to recover a file that
// was encrypted before its database row was updated.
func clearMigrationArtifacts(database *sql.DB, st *storage.Manager) {
	videos, err := db.NewVideoStore(database).ListAll()
	if err != nil {
		logger.Error.Printf("listing media for migration cleanup: %v", err)
		return
	}
	jobs, err := db.NewJobStore(database).ListAll()
	if err != nil {
		logger.Error.Printf("listing jobs for migration cleanup: %v", err)
		return
	}
	paths := make(map[string]struct{})
	for _, video := range videos {
		if video.OriginalPath != "" {
			paths[video.OriginalPath] = struct{}{}
		}
		if video.OutputPath != "" {
			paths[video.OutputPath] = struct{}{}
		}
	}
	for _, job := range jobs {
		if job.OutputPath != "" {
			paths[job.OutputPath] = struct{}{}
		}
	}
	for path := range paths {
		for _, suffix := range []string{".dec", ".enc"} {
			artifact := path + suffix
			if !st.Contains(artifact) {
				continue
			}
			if err := os.Remove(artifact); err != nil && !errors.Is(err, os.ErrNotExist) {
				logger.Error.Printf("removing migration artifact %s: %v", artifact, err)
			}
		}
	}
}

// runMediaMigration walks every stored file and encrypts or decrypts it in
// place, updating the database keys. It is idempotent and safe to re-run.
func runMediaMigration(cfg *config.Config, st *storage.Manager, encrypt bool) error {
	if !st.EncryptionEnabled() {
		return errors.New("MOTION_ENCRYPTION_KEY must be set to migrate media")
	}
	if err := ensureDataDir(cfg); err != nil {
		return err
	}
	if err := st.EnsureDirs(); err != nil {
		return err
	}

	dbPath := filepath.Join(cfg.DataDir, "app.db")
	info, err := os.Stat(dbPath)
	if err != nil {
		return fmt.Errorf("database not found at %s: %w", dbPath, err)
	}
	if info.Size() == 0 {
		return fmt.Errorf("database at %s is empty; refusing to create a new schema", dbPath)
	}
	database, err := db.Open(dbPath)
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
	removeSidecar := func(path string) {
		if path != "" {
			_ = os.Remove(st.KeySidecarPath(path))
		}
	}
	// keyWorks verifies that a wrapped key actually decrypts the file's first
	// chunk, not merely that the master key can unwrap it.
	keyWorks := func(path, key string) bool {
		reader, err := st.OpenReader(path, key, true)
		if err != nil {
			return false
		}
		defer reader.Close()
		var probe [1]byte
		_, err = reader.Read(probe[:])
		return err == nil || errors.Is(err, io.EOF)
	}

	processEncrypt := func(path, dbKey string) (string, bool) {
		if path == "" {
			return "", false
		}
		if key, ok := keys[path]; ok {
			return key, true
		}
		if _, err := os.Stat(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				fail("file %s is missing", path)
			} else {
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
			// Prefer the key already recorded in the database. A previous run
			// may instead have left the wrapped key in the sidecar before the
			// database update; use it only when the recorded key is absent or
			// does not match the master key.
			if dbKey != "" && st.ValidateWrappedKey(dbKey) == nil && keyWorks(path, dbKey) {
				keys[path] = dbKey
				return dbKey, true
			}
			if data, err := os.ReadFile(st.KeySidecarPath(path)); err == nil && len(data) > 0 {
				key := strings.TrimSpace(string(data))
				if err := st.ValidateWrappedKey(key); err != nil {
					fail("file %s has a wrapped key that does not match MOTION_ENCRYPTION_KEY: %v", path, err)
					return "", false
				}
				if !keyWorks(path, key) {
					fail("file %s has a wrapped key that cannot decrypt the file", path)
					return "", false
				}
				keys[path] = key
				return key, true
			}
			fail("file %s is already encrypted but no usable wrapped key is available; refusing to double-encrypt", path)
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
			if errors.Is(err, os.ErrNotExist) {
				fail("file %s is missing", path)
			} else {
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
		if video.Encrypted && video.OriginalPath == "" {
			fail("video %s has an encrypted original but no path", video.ID)
			continue
		}
		if video.OutputEncrypted && video.OutputPath == "" {
			fail("video %s has an encrypted output but no path", video.ID)
			continue
		}
		if encrypt {
			if key, ok := processEncrypt(video.OriginalPath, video.EncKey); ok {
				if !video.Encrypted || video.EncKey != key {
					if err := videos.SetOriginalEncryption(video.ID, true, key); err != nil {
						fail("recording original encryption for %s: %v", video.ID, err)
					} else {
						processed++
						removeSidecar(video.OriginalPath)
					}
				} else {
					removeSidecar(video.OriginalPath)
				}
			}
			if key, ok := processEncrypt(video.OutputPath, video.OutputEncKey); ok {
				if !video.OutputEncrypted || video.OutputEncKey != key {
					if err := videos.SetOutputEncryption(video.ID, true, key); err != nil {
						fail("recording output encryption for %s: %v", video.ID, err)
					} else {
						processed++
						removeSidecar(video.OutputPath)
					}
				} else {
					removeSidecar(video.OutputPath)
				}
			}
			continue
		}

		if decrypt(video.OriginalPath, video.EncKey) && video.Encrypted {
			if err := videos.SetOriginalEncryption(video.ID, false, ""); err != nil {
				fail("recording original decryption for %s: %v", video.ID, err)
			} else {
				processed++
				removeSidecar(video.OriginalPath)
			}
		}
		if decrypt(video.OutputPath, video.OutputEncKey) && video.OutputEncrypted {
			if err := videos.SetOutputEncryption(video.ID, false, ""); err != nil {
				fail("recording output decryption for %s: %v", video.ID, err)
			} else {
				processed++
				removeSidecar(video.OutputPath)
			}
		}
	}

	allJobs, err := jobs.ListAll()
	if err != nil {
		return err
	}
	for i := range allJobs {
		jobRecord := &allJobs[i]
		if jobRecord.Encrypted && jobRecord.OutputPath == "" {
			fail("job %s has an encrypted output but no path", jobRecord.ID)
			continue
		}
		if encrypt {
			if key, ok := processEncrypt(jobRecord.OutputPath, jobRecord.EncKey); ok {
				if !jobRecord.Encrypted || jobRecord.EncKey != key {
					if err := jobs.SetOutputEncryption(jobRecord.ID, true, key); err != nil {
						fail("recording job encryption for %s: %v", jobRecord.ID, err)
					} else {
						processed++
						removeSidecar(jobRecord.OutputPath)
					}
				} else {
					removeSidecar(jobRecord.OutputPath)
				}
			}
			continue
		}
		// A completed job and its video normally share the same output path.
		// The video loop decrypts it once; the decrypted map makes this call a
		// no-op, and this loop still repairs a stale job flag if needed.
		if decrypt(jobRecord.OutputPath, jobRecord.EncKey) && jobRecord.Encrypted {
			if err := jobs.SetOutputEncryption(jobRecord.ID, false, ""); err != nil {
				fail("recording job decryption for %s: %v", jobRecord.ID, err)
			} else {
				processed++
				removeSidecar(jobRecord.OutputPath)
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

// previewCacheBelongsToMotion recognizes the cache filenames written by the
// preview package (strip_<video-uuid>_... and wave_<video-uuid>_...). This keeps
// encryption cleanup from deleting unrelated strip_/wave_ files in a shared
// custom preview directory.
func previewCacheBelongsToMotion(name string) bool {
	rest := ""
	switch {
	case strings.HasPrefix(name, "strip_"):
		rest = strings.TrimPrefix(name, "strip_")
	case strings.HasPrefix(name, "wave_"):
		rest = strings.TrimPrefix(name, "wave_")
	default:
		return false
	}
	parts := strings.Split(rest, "_")
	if len(parts) < 2 {
		return false
	}
	_, err := uuid.Parse(parts[0])
	return err == nil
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
		if !errors.Is(err, os.ErrNotExist) {
			logger.Error.Printf("reading preview cache %s for encryption cleanup: %v", dir, err)
		}
		return
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !previewCacheBelongsToMotion(name) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err == nil {
			removed++
		} else if !errors.Is(err, os.ErrNotExist) {
			logger.Error.Printf("removing preview cache file %s: %v", filepath.Join(dir, name), err)
		}
	}
	if removed > 0 {
		logger.Info.Printf("removed %d plaintext preview cache file(s) because encryption is enabled", removed)
	}
}
