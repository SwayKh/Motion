package api

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SwayKh/Motion/internal/models"
)

func generateTestImage(t *testing.T, path, color string, width, height int) {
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

func TestUploadImageAndProcessRejected(t *testing.T) {
	requireVideoTools(t)
	env := newTestEnv(t)
	registerUser(t, env, "image-upload@example.com", "Sup3rSecret1")

	path := filepath.Join(t.TempDir(), "still.png")
	generateTestImage(t, path, "red", 64, 48)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read image: %v", err)
	}

	response, body := postMultipart(t, env.url("/api/upload"), "video", "still.png", data)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("image upload = %d, body=%s, want 201", response.StatusCode, body)
	}
	video := decodeJSON[videoResponse](t, body)
	if video.Kind != models.MediaKindImage {
		t.Fatalf("kind = %q, want image", video.Kind)
	}
	if video.Width != 64 || video.Height != 48 || video.Duration != 0 || video.FPS != 0 {
		t.Fatalf("image metadata = %dx%d d=%v fps=%v", video.Width, video.Height, video.Duration, video.FPS)
	}

	// Quick processing operations are for videos; an image must be rejected.
	response, body = doRequest(t, http.MethodPost, env.url("/videos/"+video.ID+"/process"),
		`{"operations":[{"type":"flip","orientation":1}]}`, "application/json")
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("image process = %d, body=%s, want 400", response.StatusCode, body)
	}
	if !strings.Contains(string(body), "timeline editor") {
		t.Fatalf("image process body = %s", body)
	}
}

func TestTimelineRenderWithImageOverlay(t *testing.T) {
	env := newTestEnv(t)
	video := env.seedVideo(t, models.StatusUploaded)

	imageID := "image-overlay-asset"
	imagePath := filepath.Join("uploads", imageID+".png")
	if err := os.WriteFile(imagePath, []byte("image"), 0o644); err != nil {
		t.Fatalf("write image fixture: %v", err)
	}
	uid := ""
	if err := env.db.QueryRow("SELECT id FROM users LIMIT 1").Scan(&uid); err != nil {
		t.Fatalf("load user id: %v", err)
	}
	image := &models.Video{
		ID:           imageID,
		UserID:       &uid,
		OriginalPath: imagePath,
		OriginalName: "overlay.png",
		FileSize:     5,
		Status:       models.StatusUploaded,
		Width:        64,
		Height:       64,
		MediaKind:    models.MediaKindImage,
	}
	if err := env.store.Create(image); err != nil {
		t.Fatalf("create image record: %v", err)
	}

	project := fmt.Sprintf(`{
		"name": "Image overlay",
		"schemaVersion": 1,
		"tracks": [
			{"id":"v1","type":"video","order":0,"visible":true,
			 "clips":[{"id":"base","kind":"video","assetId":%q,"sourceIn":0,"sourceOut":3,"timelineStart":0}]},
			{"id":"i1","type":"image","order":1,"visible":true,
			 "clips":[{"id":"still","kind":"image","assetId":%q,"sourceIn":0,"sourceOut":2,"timelineStart":0.5,"x":20,"y":20,"scale":1}]}
		]
	}`, video.ID, imageID)

	response, body := doRequest(t, http.MethodPost, env.url("/api/timeline/render"),
		fmt.Sprintf(`{"project": %s}`, project), "application/json")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("image render = %d, body=%s, want 202", response.StatusCode, body)
	}
	job := decodeJSON[jobResponse](t, body)
	if len(job.Operations) != 1 || job.Operations[0].Type != "compose" {
		t.Fatalf("operations = %+v, want compose", job.Operations)
	}
	compose := job.Operations[0].Compose
	if compose == nil || len(compose.Layers) != 2 {
		t.Fatalf("compose plan = %+v", compose)
	}
	if compose.Layers[1].Kind != "image" || compose.Layers[1].VideoID != imageID {
		t.Fatalf("image layer = %+v", compose.Layers[1])
	}
}
