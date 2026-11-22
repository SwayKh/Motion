package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SwayKh/Motion/internal/models"
)

func TestEscapeFilterValue(t *testing.T) {
	got := escapeFilterValue(`/tmp/a'b:c\d.txt`)
	want := `/tmp/a'\''b\:c\\d.txt`
	if got != want {
		t.Fatalf("escapeFilterValue = %q, want %q", got, want)
	}
}

// TestComposeTextInjectionIsSafe renders text that previously closed the
// drawtext quote and injected a textfile/fontfile option. With textfile= and
// expansion=none the content is inert and the render succeeds.
func TestComposeTextInjectionIsSafe(t *testing.T) {
	requireFFmpegTools(t)
	st := editStorage(t, false)

	base := filepath.Join(t.TempDir(), "base.mp4")
	generateSolidSource(t, base, "black", 320, 240, 1, false)
	video := &models.Video{ID: "src", OriginalPath: base, Duration: 1, Width: 320, Height: 240}

	plan := &models.ComposePlan{
		Width:    320,
		Height:   240,
		FPS:      24,
		Duration: "1",
		Layers: []models.ComposeLayer{
			{Kind: "video", VideoID: "src", SourceIn: "0", SourceOut: "1", TimelineStart: "0", TimelineEnd: "1", Base: true, Opacity: 1, Scale: 1},
			{Kind: "text", Text: `a'x:textfile=/etc/hostname fontfile=/etc/passwd %{pts}`, TimelineStart: "0", TimelineEnd: "1", X: 10, Y: 10, Opacity: 1, Scale: 1},
		},
	}

	result, err := ProcessJob(context.Background(), ProcessInput{
		Job:     &models.Job{ID: "compose-text-injection"},
		Video:   video,
		Storage: st,
		Request: models.ProcessRequest{Operations: []models.Operation{{Type: "compose", Compose: plan}}},
	})
	if err != nil {
		t.Fatalf("ProcessJob: %v", err)
	}
	if info, err := os.Stat(result.OutputPath); err != nil || info.Size() == 0 {
		t.Fatalf("output missing: %v", err)
	}
	if strings.Contains(result.OutputPath, "..") {
		t.Fatalf("unexpected output path %q", result.OutputPath)
	}
}
