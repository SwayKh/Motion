package service

import (
	"context"
	"fmt"
	"mime/multipart"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/db"
	"github.com/SwayKh/Motion/internal/models"
)

func generateSolidImage(t *testing.T, path, color string, width, height int) {
	t.Helper()

	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", fmt.Sprintf("color=c=%s:s=%dx%d", color, width, height),
		"-frames:v", "1",
		path,
	}
	if output, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Skipf("could not generate test image: %v\n%s", err, output)
	}
}

func uploadFixture(t *testing.T, svc *VideoService, path, name string) *models.Video {
	t.Helper()

	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	info, err := file.Stat()
	if err != nil {
		t.Fatalf("stat fixture: %v", err)
	}
	video, err := svc.Upload(file, &multipart.FileHeader{Filename: name, Size: info.Size()}, "user-1")
	if err != nil {
		t.Fatalf("upload %s: %v", name, err)
	}
	return video
}

func TestUploadImageAsset(t *testing.T) {
	requireFFmpegTools(t)
	st := editStorage(t, false)

	database, err := db.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()

	cfg := config.MustLoad()
	svc := NewVideoService(db.NewVideoStore(database), st, nil, cfg)

	path := filepath.Join(t.TempDir(), "still.png")
	generateSolidImage(t, path, "red", 64, 48)
	video := uploadFixture(t, svc, path, "still.png")

	if video.MediaKind != models.MediaKindImage {
		t.Fatalf("media kind = %q, want image", video.MediaKind)
	}
	if video.Width != 64 || video.Height != 48 {
		t.Fatalf("dimensions = %dx%d, want 64x48", video.Width, video.Height)
	}
	if video.Duration != 0 || video.FrameRate != 0 {
		t.Fatalf("image duration/fps = %v/%v, want 0/0", video.Duration, video.FrameRate)
	}
	if !video.IsImage() {
		t.Fatal("IsImage = false for an image upload")
	}
}

func TestUploadVideoRecordsFrameRate(t *testing.T) {
	requireFFmpegTools(t)
	st := editStorage(t, false)

	database, err := db.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()

	cfg := config.MustLoad()
	svc := NewVideoService(db.NewVideoStore(database), st, nil, cfg)

	path := filepath.Join(t.TempDir(), "clip.mp4")
	generateEditSource(t, path, true)
	video := uploadFixture(t, svc, path, "clip.mp4")

	if video.MediaKind != models.MediaKindVideo {
		t.Fatalf("media kind = %q, want video", video.MediaKind)
	}
	if video.FrameRate < 23.9 || video.FrameRate > 24.1 {
		t.Fatalf("frame rate = %v, want ~24", video.FrameRate)
	}
}

// TestProcessJobComposeImageOverlay renders a black base video with a red PNG
// overlay and checks that the image is composited inside its timeline window.
func TestProcessJobComposeImageOverlay(t *testing.T) {
	requireFFmpegTools(t)
	st := editStorage(t, false)

	base := filepath.Join(t.TempDir(), "base.mp4")
	generateSolidSource(t, base, "black", 320, 240, 2, false)
	image := filepath.Join(t.TempDir(), "overlay.png")
	generateSolidImage(t, image, "red", 64, 64)

	video := &models.Video{ID: "src", OriginalPath: base, Duration: 2, Width: 320, Height: 240}
	imageAsset := &models.Video{ID: "still", OriginalPath: image, MediaKind: models.MediaKindImage, Width: 64, Height: 64}
	resolve := func(id string) (*models.Video, error) {
		if id == "still" {
			return imageAsset, nil
		}
		return video, nil
	}

	plan := &models.ComposePlan{
		Width:    320,
		Height:   240,
		FPS:      24,
		Duration: "2",
		Layers: []models.ComposeLayer{
			{Kind: "video", VideoID: "src", SourceIn: "0", SourceOut: "2", TimelineStart: "0", TimelineEnd: "2", Base: true, Opacity: 1, Scale: 1},
			{Kind: "image", VideoID: "still", SourceIn: "0", SourceOut: "1.5", TimelineStart: "0.25", TimelineEnd: "1.75", X: 10, Y: 10, Opacity: 1, Scale: 1},
		},
	}

	result, err := ProcessJob(context.Background(), ProcessInput{
		Job:     &models.Job{ID: "compose-image"},
		Video:   video,
		Storage: st,
		Resolve: resolve,
		Request: models.ProcessRequest{Operations: []models.Operation{{Type: "compose", Compose: plan}}},
	})
	if err != nil {
		t.Fatalf("ProcessJob: %v", err)
	}

	inside := probePixel(t, result.OutputPath, 1.0, 40, 40)
	if inside[0] < 180 || inside[1] > 80 || inside[2] > 80 {
		t.Fatalf("image pixel inside window = %v, want red", inside)
	}
	outside := probePixel(t, result.OutputPath, 0.1, 40, 40)
	if outside[0] > 80 || outside[1] > 80 || outside[2] > 80 {
		t.Fatalf("pixel before image window = %v, want black", outside)
	}
}

func TestUploadRejectsMismatchedMediaKind(t *testing.T) {
	requireFFmpegTools(t)
	st := editStorage(t, false)

	database, err := db.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()

	svc := NewVideoService(db.NewVideoStore(database), st, nil, config.MustLoad())

	videoPath := filepath.Join(t.TempDir(), "clip.mp4")
	generateEditSource(t, videoPath, false)
	videoAsImage := filepath.Join(t.TempDir(), "clip.png")
	data, err := os.ReadFile(videoPath)
	if err != nil {
		t.Fatalf("read video: %v", err)
	}
	if err := os.WriteFile(videoAsImage, data, 0o600); err != nil {
		t.Fatalf("write fake image: %v", err)
	}
	upload := func(path, name string) error {
		file, err := os.Open(path)
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		info, _ := file.Stat()
		_, err = svc.Upload(file, &multipart.FileHeader{Filename: name, Size: info.Size()}, "user-1")
		return err
	}
	if err := upload(videoAsImage, "clip.png"); err == nil {
		t.Fatal("a video renamed .png was accepted as an image")
	}

	imagePath := filepath.Join(t.TempDir(), "still.png")
	generateSolidImage(t, imagePath, "red", 32, 32)
	imageAsVideo := filepath.Join(t.TempDir(), "still.mp4")
	data, err = os.ReadFile(imagePath)
	if err != nil {
		t.Fatalf("read image: %v", err)
	}
	if err := os.WriteFile(imageAsVideo, data, 0o600); err != nil {
		t.Fatalf("write fake video: %v", err)
	}
	if err := upload(imageAsVideo, "still.mp4"); err == nil {
		t.Fatal("an image renamed .mp4 was accepted as a video")
	}
}
