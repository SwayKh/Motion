package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestValidateProcessedOutput(t *testing.T) {
	requireFFmpegTools(t)
	dir := t.TempDir()

	bad := filepath.Join(dir, "bad.mp4")
	if err := os.WriteFile(bad, []byte("not media"), 0o600); err != nil {
		t.Fatalf("write bad fixture: %v", err)
	}
	if err := validateProcessedOutput(context.Background(), bad, "video"); err == nil {
		t.Fatal("validateProcessedOutput accepted a non-media file")
	}

	video := filepath.Join(dir, "clip.mp4")
	generateEditSource(t, video, true)
	if err := validateProcessedOutput(context.Background(), video, "video"); err != nil {
		t.Fatalf("validateProcessedOutput rejected a valid video: %v", err)
	}

	audio := filepath.Join(dir, "clip.mp3")
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=0.5",
		"-c:a", "libmp3lame", audio,
	}
	if output, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Skipf("could not generate test audio: %v\n%s", err, output)
	}
	if err := validateProcessedOutput(context.Background(), audio, "audio"); err != nil {
		t.Fatalf("validateProcessedOutput rejected a valid audio file: %v", err)
	}
	if err := validateProcessedOutput(context.Background(), audio, "video"); err == nil {
		t.Fatal("validateProcessedOutput accepted audio as video output")
	}
}
