package job

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/models"
	"github.com/SwayKh/Motion/internal/storage"
)

// TestJobTimeoutFailsHungProcessing verifies that a job whose processing
// exceeds the configured deadline is failed with a clear message instead of
// occupying a worker forever.
func TestJobTimeoutFailsHungProcessing(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}

	jobs, videos, _, dir := openRecoveryFixture(t)

	source := filepath.Join(dir, "source.mp4")
	generate := exec.Command(
		"ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=2",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		source,
	)
	if output, err := generate.CombinedOutput(); err != nil {
		t.Skipf("could not generate test video: %v\n%s", err, output)
	}
	addRecoveryVideo(t, videos, "timeout-video", source)

	job, err := jobs.CreateQueued("timeout-video", `{"operations":[{"type":"speed","factor":0.5}]}`)
	if err != nil {
		t.Fatalf("create job: %v", err)
	}

	st, err := storage.New(&config.Config{
		UploadDir: filepath.Join(dir, "uploads"),
		OutputDir: filepath.Join(dir, "outputs"),
		TempDir:   filepath.Join(dir, "tmp"),
	})
	if err != nil {
		t.Fatalf("new storage: %v", err)
	}
	if err := st.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}

	manager := NewManager(jobs, videos, st, 1, time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager.Start(ctx)
	defer manager.Stop()
	manager.Notify()

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		current, err := jobs.Get(job.ID)
		if err == nil && current.Status == models.StatusFailed {
			if !strings.Contains(current.Error, "timed out") {
				t.Fatalf("job error = %q, want a timeout message", current.Error)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("job did not fail within the test deadline")
}
