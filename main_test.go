package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/db"
	"github.com/SwayKh/Motion/internal/logger"
	"github.com/SwayKh/Motion/internal/mediacrypt"
	"github.com/SwayKh/Motion/internal/models"
	"github.com/SwayKh/Motion/internal/storage"

	"github.com/google/uuid"
)

func testStorage(t *testing.T) *storage.Manager {
	t.Helper()
	logger.Init()
	dir := t.TempDir()
	st, err := storage.New(&config.Config{
		UploadDir:  filepath.Join(dir, "uploads"),
		OutputDir:  filepath.Join(dir, "outputs"),
		TempDir:    filepath.Join(dir, "tmp"),
		PreviewDir: filepath.Join(dir, "previews"),
	})
	if err != nil {
		t.Fatalf("new storage: %v", err)
	}
	if err := st.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	return st
}

func TestClearTempFilesRemovesOnlyManagedScratch(t *testing.T) {
	st := testStorage(t)
	if err := os.WriteFile(filepath.Join(st.TempDir(), "motion-dec-recent-media.mp4"), []byte("plaintext"), 0o600); err != nil {
		t.Fatalf("write scratch file: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(st.TempDir(), "motion-concat-nested"), 0o700); err != nil {
		t.Fatalf("create nested scratch dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(st.TempDir(), "unrelated.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatalf("write unrelated file: %v", err)
	}
	clearTempFiles(st)
	for _, name := range []string{"motion-dec-recent-media.mp4", "motion-concat-nested"} {
		if _, err := os.Stat(filepath.Join(st.TempDir(), name)); !os.IsNotExist(err) {
			t.Fatalf("managed scratch entry still exists: %s", name)
		}
	}
	if _, err := os.Stat(filepath.Join(st.TempDir(), "unrelated.txt")); err != nil {
		t.Fatalf("unrelated file was removed: %v", err)
	}
}

func TestClearMigrationArtifactsKeepsSidecarsAndRealMedia(t *testing.T) {
	st := testStorage(t)
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	write(filepath.Join(st.UploadDir(), "clip.mp4"), "media")
	write(filepath.Join(st.UploadDir(), "clip.mp4.dec"), "plaintext")
	write(filepath.Join(st.UploadDir(), "clip.mp4.enc"), "ciphertext")
	write(filepath.Join(st.UploadDir(), "clip.mp4.enckey"), "wrapped-key")
	write(filepath.Join(st.OutputDir(), "job.mp4"), "media")
	write(filepath.Join(st.OutputDir(), "job.mp4.dec"), "plaintext")
	write(filepath.Join(st.UploadDir(), "unrelated.mp4.dec"), "keep")

	database, err := db.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()
	videos := db.NewVideoStore(database)
	for _, video := range []*models.Video{
		{ID: "clip", OriginalPath: filepath.Join(st.UploadDir(), "clip.mp4"), OriginalName: "clip.mp4", Status: models.StatusUploaded},
		{ID: "job", OriginalPath: filepath.Join(st.OutputDir(), "job.mp4"), OriginalName: "job.mp4", Status: models.StatusUploaded},
	} {
		if err := videos.Create(video); err != nil {
			t.Fatalf("create video %s: %v", video.ID, err)
		}
	}
	clearMigrationArtifacts(database, st)

	for _, path := range []string{
		filepath.Join(st.UploadDir(), "clip.mp4.dec"),
		filepath.Join(st.UploadDir(), "clip.mp4.enc"),
		filepath.Join(st.OutputDir(), "job.mp4.dec"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("migration artifact still exists: %s", path)
		}
	}
	for _, path := range []string{
		filepath.Join(st.UploadDir(), "clip.mp4"),
		filepath.Join(st.UploadDir(), "clip.mp4.enckey"),
		filepath.Join(st.UploadDir(), "unrelated.mp4.dec"),
		filepath.Join(st.OutputDir(), "job.mp4"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("real/unrelated file was removed: %s: %v", path, err)
		}
	}
}

func TestMainExitsNonZeroWhenListenFails(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the binary")
	}

	repoRoot, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "motion-test")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = repoRoot
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build binary: %v\n%s", err, output)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	dir := t.TempDir()
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"APP_ENV=development",
		"PORT=" + strconv.Itoa(port),
		"BASE_URL=http://127.0.0.1:" + strconv.Itoa(port),
		"MOTION_DATA_DIR=" + filepath.Join(dir, "data"),
		"MOTION_UPLOAD_DIR=" + filepath.Join(dir, "uploads"),
		"MOTION_OUTPUT_DIR=" + filepath.Join(dir, "outputs"),
		"MOTION_TEMP_DIR=" + filepath.Join(dir, "tmp"),
		"MOTION_PREVIEW_DIR=" + filepath.Join(dir, "previews"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Dir = repoRoot
	cmd.Env = env
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("binary did not exit after bind failure: %v\n%s", ctx.Err(), output)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("bind failure exit = %v, want non-zero exit; output:\n%s", err, output)
	}
	if exitErr.ExitCode() == 0 {
		t.Fatalf("bind failure exited successfully; output:\n%s", output)
	}
}

func TestMediaMigrationFailsWhenDatabaseReferencesMissingFile(t *testing.T) {
	logger.Init()
	dir := t.TempDir()
	cfg := &config.Config{
		DataDir:       filepath.Join(dir, "data"),
		UploadDir:     filepath.Join(dir, "uploads"),
		OutputDir:     filepath.Join(dir, "outputs"),
		TempDir:       filepath.Join(dir, "tmp"),
		PreviewDir:    filepath.Join(dir, "previews"),
		EncryptionKey: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
	}
	st, err := storage.New(cfg)
	if err != nil {
		t.Fatalf("new storage: %v", err)
	}
	if err := st.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		t.Fatalf("create data dir: %v", err)
	}
	database, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	video := &models.Video{
		ID:           "missing-media",
		OriginalPath: "uploads/does-not-exist.mp4",
		OriginalName: "does-not-exist.mp4",
		Status:       models.StatusUploaded,
	}
	if err := db.NewVideoStore(database).Create(video); err != nil {
		t.Fatalf("create video: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	if err := runMediaMigration(cfg, st, true); err == nil {
		t.Fatal("media migration succeeded with a missing database-referenced file")
	}
}

func TestMediaMigrationDoesNotRemoveSidecarForEmptyPath(t *testing.T) {
	logger.Init()
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".enckey", []byte("keep"), 0o600); err != nil {
		t.Fatalf("write sentinel sidecar: %v", err)
	}
	dir := t.TempDir()
	cfg := &config.Config{
		DataDir:       filepath.Join(dir, "data"),
		UploadDir:     filepath.Join(dir, "uploads"),
		OutputDir:     filepath.Join(dir, "outputs"),
		TempDir:       filepath.Join(dir, "tmp"),
		PreviewDir:    filepath.Join(dir, "previews"),
		EncryptionKey: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
	}
	st, err := storage.New(cfg)
	if err != nil {
		t.Fatalf("new storage: %v", err)
	}
	if err := st.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		t.Fatalf("create data dir: %v", err)
	}
	database, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	video := &models.Video{
		ID:           "empty-path",
		OriginalPath: "",
		Status:       models.StatusUploaded,
		Encrypted:    true,
		EncKey:       "unused",
	}
	if err := db.NewVideoStore(database).Create(video); err != nil {
		t.Fatalf("create video: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	if err := runMediaMigration(cfg, st, true); err == nil {
		t.Fatal("media migration accepted an encrypted row with an empty path")
	}
	if _, err := os.Stat(".enckey"); err != nil {
		t.Fatalf("sidecar for an empty path was removed: %v", err)
	}
}

func TestPreviewCacheCleanupMatchesOnlyMotionFilenames(t *testing.T) {
	id := uuid.NewString()
	for _, name := range []string{
		"strip_" + id + "_24_72.jpg",
		"wave_" + id + "_200.json",
	} {
		if !previewCacheBelongsToMotion(name) {
			t.Fatalf("%q was not recognized as a Motion preview", name)
		}
	}
	for _, name := range []string{
		"strip_unrelated_24_72.jpg",
		"wave_not-a-uuid_200.json",
		"other_" + id + ".jpg",
	} {
		if previewCacheBelongsToMotion(name) {
			t.Fatalf("%q was incorrectly recognized as a Motion preview", name)
		}
	}
}

func TestEncryptMediaRepairsPlaintextFileWithStaleEncryptedFlag(t *testing.T) {
	logger.Init()
	dir := t.TempDir()
	key, err := mediacrypt.GenerateMasterKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	cfg := &config.Config{
		DataDir:       filepath.Join(dir, "data"),
		UploadDir:     filepath.Join(dir, "uploads"),
		OutputDir:     filepath.Join(dir, "outputs"),
		TempDir:       filepath.Join(dir, "tmp"),
		PreviewDir:    filepath.Join(dir, "previews"),
		EncryptionKey: key,
	}
	st, err := storage.New(cfg)
	if err != nil {
		t.Fatalf("new storage: %v", err)
	}
	if err := st.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		t.Fatalf("create data dir: %v", err)
	}
	path := st.UploadPath("stale-flag.mp4")
	plain := []byte("plaintext media that should become ciphertext")
	if err := os.WriteFile(path, plain, 0o600); err != nil {
		t.Fatalf("write media: %v", err)
	}
	km, err := mediacrypt.NewKeyManager(key)
	if err != nil {
		t.Fatalf("key manager: %v", err)
	}
	staleKey, err := km.Wrap(make([]byte, 32))
	if err != nil {
		t.Fatalf("wrap stale key: %v", err)
	}
	database, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	video := &models.Video{
		ID:           "stale-flag",
		OriginalPath: path,
		OriginalName: "stale-flag.mp4",
		Status:       models.StatusUploaded,
		Encrypted:    true,
		EncKey:       staleKey,
	}
	if err := db.NewVideoStore(database).Create(video); err != nil {
		t.Fatalf("create video: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	if err := runMediaMigration(cfg, st, true); err != nil {
		t.Fatalf("encrypt migration: %v", err)
	}
	encrypted, err := mediacrypt.IsEncryptedFile(path)
	if err != nil || !encrypted {
		t.Fatalf("file was not encrypted: encrypted=%v err=%v", encrypted, err)
	}
	database, err = db.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	defer database.Close()
	reloaded, err := db.NewVideoStore(database).Get(video.ID)
	if err != nil {
		t.Fatalf("reload video: %v", err)
	}
	if !reloaded.Encrypted || reloaded.EncKey == "" || reloaded.EncKey == staleKey {
		t.Fatalf("stale encryption key was not repaired: %+v", reloaded)
	}
	reader, err := st.OpenReader(reloaded.OriginalPath, reloaded.EncKey, reloaded.Encrypted)
	if err != nil {
		t.Fatalf("open migrated media: %v", err)
	}
	defer reader.Close()
	got, err := io.ReadAll(reader)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("migrated media content = %q err=%v", got, err)
	}
}

func TestClearOutputPartsRemovesOnlyPartialFiles(t *testing.T) {
	st := testStorage(t)
	part := filepath.Join(st.OutputDir(), ".job.part.mp4")
	final := filepath.Join(st.OutputDir(), "job.mp4")
	if err := os.WriteFile(part, []byte("partial"), 0o600); err != nil {
		t.Fatalf("write partial output: %v", err)
	}
	if err := os.WriteFile(final, []byte("final"), 0o600); err != nil {
		t.Fatalf("write final output: %v", err)
	}
	clearOutputParts(st)
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("partial output was not removed: %v", err)
	}
	if _, err := os.Stat(final); err != nil {
		t.Fatalf("final output was removed: %v", err)
	}
}
