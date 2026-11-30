package scripts

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/SwayKh/Motion/internal/auth"
	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/db"
	"github.com/SwayKh/Motion/internal/logger"
	"github.com/SwayKh/Motion/internal/mediacrypt"
	"github.com/SwayKh/Motion/internal/models"
	"github.com/SwayKh/Motion/internal/storage"
)

type installation struct {
	dir         string
	key         string
	videoID     string
	jobID       string
	original    []byte
	output      []byte
	originalRel string
	outputRel   string
}

func createEncryptedInstallation(t *testing.T) *installation {
	t.Helper()
	logger.Init()

	appDir := t.TempDir()
	t.Chdir(appDir)
	for _, dir := range []string{"data", "data/tmp", "uploads", "outputs"} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}

	key, err := mediacrypt.GenerateMasterKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	cfg := &config.Config{
		UploadDir:     "uploads",
		OutputDir:     "outputs",
		TempDir:       "data/tmp",
		PreviewDir:    "data/previews",
		EncryptionKey: key,
	}
	st, err := storage.New(cfg)
	if err != nil {
		t.Fatalf("new storage: %v", err)
	}
	if err := st.EnsureDirs(); err != nil {
		t.Fatalf("ensure storage dirs: %v", err)
	}

	original := []byte("original encrypted media payload")
	src := filepath.Join("data", "tmp", "source.mp4")
	if err := os.WriteFile(src, original, 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
	originalRel, encrypted, encKey, err := st.StoreUpload(src, "clip.mp4")
	if err != nil || !encrypted {
		t.Fatalf("store encrypted upload: encrypted=%v err=%v", encrypted, err)
	}

	output := []byte("rendered encrypted output payload")
	outSrc := filepath.Join("data", "tmp", "output.mp4")
	if err := os.WriteFile(outSrc, output, 0o600); err != nil {
		t.Fatalf("write output: %v", err)
	}
	outputRel, outputEncrypted, outputKey, err := st.EncryptOutput(outSrc, "job-output.mp4")
	if err != nil || !outputEncrypted {
		t.Fatalf("store encrypted output: encrypted=%v err=%v", outputEncrypted, err)
	}

	database, err := db.Open(filepath.Join("data", "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	now := time.Now()
	passwordHash, err := auth.HashPassword("password123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user := &models.User{
		ID:              "backup-user",
		Email:           "backup@example.com",
		NormalizedEmail: "backup@example.com",
		PasswordHash:    passwordHash,
		Role:            models.UserRoleUser,
		Status:          models.UserStatusActive,
		EmailVerified:   true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.NewUserStore(database).Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	videoStore := db.NewVideoStore(database)
	jobStore := db.NewJobStore(database)
	video := &models.Video{
		ID:           "backup-video",
		UserID:       &user.ID,
		OriginalPath: originalRel,
		OriginalName: "clip.mp4",
		FileSize:     int64(len(original)),
		Status:       models.StatusUploaded,
		Duration:     1,
		Width:        320,
		Height:       240,
		MediaKind:    models.MediaKindVideo,
		Encrypted:    true,
		EncKey:       encKey,
	}
	if err := videoStore.Create(video); err != nil {
		t.Fatalf("create video: %v", err)
	}
	job, err := jobStore.CreateQueued(video.ID, `{"operations":[{"type":"flip","orientation":1}]}`)
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if _, err := jobStore.ClaimNext(); err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if _, _, err := jobStore.CompleteWithOutput(job.ID, outputRel, int64(len(output)), true, outputKey); err != nil {
		t.Fatalf("complete job: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	envFile := "MOTION_ENCRYPTION_KEY=" + key + "\nBASE_URL=http://localhost:8080\n"
	if err := os.WriteFile(".env", []byte(envFile), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	return &installation{
		dir:         appDir,
		key:         key,
		videoID:     video.ID,
		jobID:       job.ID,
		original:    original,
		output:      output,
		originalRel: originalRel,
		outputRel:   outputRel,
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate repository root")
	}
	return filepath.Dir(filepath.Dir(file))
}

type lockedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String()
}

func runScript(t *testing.T, dir, script string, args ...string) ([]byte, error) {
	t.Helper()
	// The backup/restore scripts refuse to run while a process named "motion"
	// exists. A developer or another test run may legitimately have one, so use
	// a local pgrep shim that reports "not running" for these isolated tests.
	shim := t.TempDir()
	if err := os.WriteFile(filepath.Join(shim, "pgrep"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write pgrep shim: %v", err)
	}
	cmd := exec.Command("bash", append([]string{filepath.Join(repoRoot(t), "scripts", script)}, args...)...)
	cmd.Dir = dir
	var env []string
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "PATH=") || strings.HasPrefix(entry, "MOTION_HOME=") {
			continue
		}
		env = append(env, entry)
	}
	cmd.Env = append(env, "PATH="+shim+":"+os.Getenv("PATH"), "MOTION_HOME="+dir)
	return cmd.CombinedOutput()
}

func backupInstallation(t *testing.T, inst *installation) string {
	t.Helper()
	backupDir := filepath.Join(t.TempDir(), "backup")
	output, err := runScript(t, inst.dir, "backup.sh", "--host-dir", inst.dir, "-o", backupDir)
	if err != nil {
		t.Fatalf("backup failed: %v\n%s", err, output)
	}
	return backupDir
}

func TestBackupRestorePreservesEncryptedMediaAndLogin(t *testing.T) {
	inst := createEncryptedInstallation(t)
	backupDir := backupInstallation(t, inst)

	for _, path := range []string{
		"data/app.db",
		inst.originalRel,
		inst.outputRel,
		"env",
		"SHA256SUMS",
	} {
		if _, err := os.Stat(filepath.Join(backupDir, path)); err != nil {
			t.Fatalf("backup missing %s: %v", path, err)
		}
	}

	restoreDir := t.TempDir()
	output, err := runScript(t, restoreDir, "restore.sh", backupDir, "--host-dir", restoreDir)
	if err != nil {
		t.Fatalf("restore failed: %v\n%s", err, output)
	}

	t.Chdir(restoreDir)
	database, err := db.Open(filepath.Join("data", "app.db"))
	if err != nil {
		t.Fatalf("open restored database: %v", err)
	}
	user, err := db.NewUserStore(database).GetByNormalizedEmail("backup@example.com")
	if err != nil {
		t.Fatalf("restored user: %v", err)
	}
	if err := auth.CheckPassword("password123", user.PasswordHash); err != nil {
		t.Fatalf("restored password does not authenticate: %v", err)
	}
	video, err := db.NewVideoStore(database).Get(inst.videoID)
	if err != nil {
		t.Fatalf("restored video: %v", err)
	}
	job, err := db.NewJobStore(database).Get(inst.jobID)
	if err != nil {
		t.Fatalf("restored job: %v", err)
	}
	if video.Status != models.StatusCompleted || !video.OutputEncrypted {
		t.Fatalf("restored video state = %s/%v", video.Status, video.OutputEncrypted)
	}
	if job.Status != models.StatusCompleted || !job.Encrypted {
		t.Fatalf("restored job state = %s/%v", job.Status, job.Encrypted)
	}

	envPayload, err := os.ReadFile(".env")
	if err != nil {
		t.Fatalf("read restored env: %v", err)
	}
	if !strings.Contains(string(envPayload), "MOTION_ENCRYPTION_KEY="+inst.key) {
		t.Fatal("restored .env lost the encryption key")
	}
	st, err := storage.New(&config.Config{
		UploadDir:     "uploads",
		OutputDir:     "outputs",
		TempDir:       "data/tmp",
		PreviewDir:    "data/previews",
		EncryptionKey: inst.key,
	})
	if err != nil {
		t.Fatalf("new restored storage: %v", err)
	}
	assertStoredFile := func(path, key string, encrypted bool, want []byte) {
		t.Helper()
		reader, err := st.OpenReader(path, key, encrypted)
		if err != nil {
			t.Fatalf("open restored file %s: %v", path, err)
		}
		defer reader.Close()
		got, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read restored file %s: %v", path, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("restored file %s content = %q, want %q", path, got, want)
		}
	}
	assertStoredFile(video.OriginalPath, video.EncKey, video.Encrypted, inst.original)
	assertStoredFile(job.OutputPath, job.EncKey, job.Encrypted, inst.output)
	if err := database.Close(); err != nil {
		t.Fatalf("close restored database: %v", err)
	}

	// Start the real server against the restored directory, log in with the
	// restored account, and fetch the restored encrypted original.
	bin := filepath.Join(t.TempDir(), "motion-restored")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = repoRoot(t)
	if buildOutput, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build restored binary: %v\n%s", err, buildOutput)
	}
	port := freePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := exec.CommandContext(ctx, bin)
	server.Dir = restoreDir
	server.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"APP_ENV=development",
		"PORT=" + strconv.Itoa(port),
		"BASE_URL=http://127.0.0.1:" + strconv.Itoa(port),
		"MOTION_DATA_DIR=data",
		"MOTION_UPLOAD_DIR=uploads",
		"MOTION_OUTPUT_DIR=outputs",
		"MOTION_TEMP_DIR=data/tmp",
		"MOTION_PREVIEW_DIR=data/previews",
		"MOTION_ENCRYPTION_KEY=" + inst.key,
	}
	var logs lockedBuffer
	server.Stdout = &logs
	server.Stderr = &logs
	if err := server.Start(); err != nil {
		t.Fatalf("start restored server: %v", err)
	}
	defer func() {
		_ = server.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func() {
			_ = server.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = server.Process.Kill()
			<-done
		}
	}()

	baseURL := "http://127.0.0.1:" + strconv.Itoa(port)
	waitForReady(t, baseURL, &logs)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	loginBody := `{"email":"backup@example.com","password":"password123"}`
	response, err := client.Post(baseURL+"/api/auth/login", "application/json", strings.NewReader(loginBody))
	if err != nil {
		t.Fatalf("restored login: %v", err)
	}
	loginPayload, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("restored login = %d, body=%s\nlogs:\n%s", response.StatusCode, loginPayload, logs.String())
	}
	response, err = client.Get(baseURL + "/videos")
	if err != nil {
		t.Fatalf("restored video list: %v", err)
	}
	listPayload, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(listPayload), inst.videoID) {
		t.Fatalf("restored video list = %d, body=%s\nlogs:\n%s", response.StatusCode, listPayload, logs.String())
	}
	response, err = client.Get(baseURL + "/videos/" + inst.videoID + "/original")
	if err != nil {
		t.Fatalf("restored media request: %v", err)
	}
	mediaPayload, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !bytes.Equal(mediaPayload, inst.original) {
		t.Fatalf("restored encrypted media = %d, body=%q\nlogs:\n%s", response.StatusCode, mediaPayload, logs.String())
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

func waitForReady(t *testing.T, baseURL string, logs *lockedBuffer) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		client := &http.Client{Timeout: time.Second}
		response, err := client.Get(baseURL + "/ready")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("restored server did not become ready\nlogs:\n%s", logs.String())
}

func TestBackupRefusesDestinationInsideLiveData(t *testing.T) {
	inst := createEncryptedInstallation(t)
	output, err := runScript(t, inst.dir, "backup.sh", "--host-dir", inst.dir, "-o", filepath.Join(inst.dir, "data", "backup"))
	if err == nil {
		t.Fatalf("backup inside live data was accepted\n%s", output)
	}
	if _, statErr := os.Stat(filepath.Join(inst.dir, "data", "backup", "data", "app.db")); !os.IsNotExist(statErr) {
		t.Fatal("backup copied a database into the live data directory")
	}
}

func TestBackupFailsWhenDatabaseReferencesMissingMedia(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is required for the consistency check")
	}
	inst := createEncryptedInstallation(t)
	if err := os.Remove(filepath.Join(inst.dir, inst.originalRel)); err != nil {
		t.Fatalf("remove original: %v", err)
	}
	output, err := runScript(t, inst.dir, "backup.sh", "--host-dir", inst.dir, "-o", filepath.Join(t.TempDir(), "backup"))
	if err == nil {
		t.Fatalf("backup with missing referenced media was accepted\n%s", output)
	}
	if !strings.Contains(string(output), "missing from the snapshot") {
		t.Fatalf("backup error did not explain the missing file:\n%s", output)
	}
}

func TestRestoreRejectsCorruptBackupChecksum(t *testing.T) {
	inst := createEncryptedInstallation(t)
	backupDir := backupInstallation(t, inst)
	file := filepath.Join(backupDir, inst.originalRel)
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open backup file: %v", err)
	}
	_, _ = f.WriteString("corrupt")
	_ = f.Close()

	restoreDir := t.TempDir()
	output, err := runScript(t, restoreDir, "restore.sh", backupDir, "--host-dir", restoreDir)
	if err == nil {
		t.Fatalf("restore of a checksum-corrupt backup was accepted\n%s", output)
	}
	if _, statErr := os.Stat(filepath.Join(restoreDir, "data", "app.db")); !os.IsNotExist(statErr) {
		t.Fatal("restore copied data before rejecting the backup")
	}
}

func TestRestoreRejectsBackupInsideLiveData(t *testing.T) {
	inst := createEncryptedInstallation(t)
	backupDir := backupInstallation(t, inst)
	inside := filepath.Join(inst.dir, "data", "backup")
	if err := os.Rename(backupDir, inside); err != nil {
		t.Fatalf("move backup inside live data: %v", err)
	}
	output, err := runScript(t, inst.dir, "restore.sh", inside, "--host-dir", inst.dir)
	if err == nil {
		t.Fatalf("restore from inside live data was accepted\n%s", output)
	}
	if _, statErr := os.Stat(filepath.Join(inst.dir, "data", "app.db")); statErr != nil {
		t.Fatalf("live database was removed by refused restore: %v", statErr)
	}
}

func TestRestoreRejectsCorruptDatabase(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is required for the integrity check")
	}
	inst := createEncryptedInstallation(t)
	backupDir := backupInstallation(t, inst)
	if err := os.WriteFile(filepath.Join(backupDir, "data", "app.db"), []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatalf("corrupt backup database: %v", err)
	}
	refreshChecksums(t, backupDir)

	restoreDir := t.TempDir()
	output, err := runScript(t, restoreDir, "restore.sh", backupDir, "--host-dir", restoreDir)
	if err == nil {
		t.Fatalf("restore of a corrupt database was accepted\n%s", output)
	}
	if _, statErr := os.Stat(filepath.Join(restoreDir, "data", "app.db")); !os.IsNotExist(statErr) {
		t.Fatal("restore copied a corrupt database")
	}
}

func refreshChecksums(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("bash", "-c", `find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS`)
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("refresh checksums: %v\n%s", err, output)
	}
}

func TestRestoreRejectsMissingMediaWithRefreshedChecksums(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is required for the media reference check")
	}
	inst := createEncryptedInstallation(t)
	backupDir := backupInstallation(t, inst)
	if err := os.Remove(filepath.Join(backupDir, inst.originalRel)); err != nil {
		t.Fatalf("remove backed-up media: %v", err)
	}
	refreshChecksums(t, backupDir)

	restoreDir := t.TempDir()
	output, err := runScript(t, restoreDir, "restore.sh", backupDir, "--host-dir", restoreDir)
	if err == nil {
		t.Fatalf("restore of a backup missing referenced media was accepted\n%s", output)
	}
	if !strings.Contains(string(output), "missing referenced media") {
		t.Fatalf("restore error did not explain the missing media:\n%s", output)
	}
	if _, statErr := os.Stat(filepath.Join(restoreDir, "data", "app.db")); !os.IsNotExist(statErr) {
		t.Fatal("restore copied data before rejecting the backup")
	}
}
