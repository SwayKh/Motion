package db

import (
	"errors"
	"testing"

	"github.com/SwayKh/Motion/internal/models"
)

func TestDeleteAndResetVideo(t *testing.T) {
	database := openTestDB(t)
	videos := NewVideoStore(database)
	jobs := NewJobStore(database)
	createTestVideo(t, videos, "v1")

	job, err := jobs.CreateQueued("v1", `{"operations":[{"type":"flip"}]}`)
	if err != nil {
		t.Fatalf("create queued job: %v", err)
	}
	if _, err := jobs.ClaimNext(); err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if _, _, err := jobs.CompleteWithOutput(job.ID, "outputs/out1.mp4", 4, false, ""); err != nil {
		t.Fatalf("complete job: %v", err)
	}

	video, err := videos.Get("v1")
	if err != nil {
		t.Fatalf("get video: %v", err)
	}
	if video.OutputPath != "outputs/out1.mp4" || video.Status != models.StatusCompleted {
		t.Fatalf("video state = %s/%q, want completed/outputs/out1.mp4", video.Status, video.OutputPath)
	}

	if err := jobs.DeleteAndResetVideo(job.ID); err != nil {
		t.Fatalf("delete job: %v", err)
	}
	video, err = videos.Get("v1")
	if err != nil {
		t.Fatalf("get video after delete: %v", err)
	}
	if video.OutputPath != "" || video.Status != models.StatusUploaded {
		t.Fatalf("video state after delete = %s/%q, want uploaded/empty", video.Status, video.OutputPath)
	}

	if err := jobs.DeleteAndResetVideo("missing"); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("delete missing job error = %v, want ErrJobNotFound", err)
	}
}

func TestDeleteJobKeepsNewerOutput(t *testing.T) {
	database := openTestDB(t)
	videos := NewVideoStore(database)
	jobs := NewJobStore(database)
	createTestVideo(t, videos, "v2")

	first, err := jobs.CreateQueued("v2", `{"operations":[{"type":"flip"}]}`)
	if err != nil {
		t.Fatalf("create first job: %v", err)
	}
	if _, err := jobs.ClaimNext(); err != nil {
		t.Fatalf("claim first job: %v", err)
	}
	if _, _, err := jobs.CompleteWithOutput(first.ID, "outputs/old.mp4", 4, false, ""); err != nil {
		t.Fatalf("complete first job: %v", err)
	}

	second, err := jobs.CreateQueued("v2", `{"operations":[{"type":"speed","factor":1.5}]}`)
	if err != nil {
		t.Fatalf("create second job: %v", err)
	}
	if _, err := jobs.ClaimNext(); err != nil {
		t.Fatalf("claim second job: %v", err)
	}
	if _, _, err := jobs.CompleteWithOutput(second.ID, "outputs/new.mp4", 4, false, ""); err != nil {
		t.Fatalf("complete second job: %v", err)
	}

	if err := jobs.DeleteAndResetVideo(first.ID); err != nil {
		t.Fatalf("delete first job: %v", err)
	}
	video, err := videos.Get("v2")
	if err != nil {
		t.Fatalf("get video: %v", err)
	}
	if video.OutputPath != "outputs/new.mp4" {
		t.Fatalf("video output = %q, want outputs/new.mp4", video.OutputPath)
	}
}

func TestJobOutputEncryptionPersistsToVideo(t *testing.T) {
	database := openTestDB(t)
	videos := NewVideoStore(database)
	jobs := NewJobStore(database)
	createTestVideo(t, videos, "v3")

	job, err := jobs.CreateQueued("v3", `{"operations":[{"type":"flip"}]}`)
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if _, err := jobs.ClaimNext(); err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if _, _, err := jobs.CompleteWithOutput(job.ID, "outputs/enc.mp4", 4, true, "wrapped-key"); err != nil {
		t.Fatalf("complete encrypted job: %v", err)
	}

	video, err := videos.Get("v3")
	if err != nil {
		t.Fatalf("get video: %v", err)
	}
	if !video.OutputEncrypted || video.OutputEncKey != "wrapped-key" {
		t.Fatalf("video output encryption = %v/%q, want true/wrapped-key", video.OutputEncrypted, video.OutputEncKey)
	}

	reloaded, err := jobs.Get(job.ID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if !reloaded.Encrypted || reloaded.EncKey != "wrapped-key" {
		t.Fatalf("job encryption = %v/%q, want true/wrapped-key", reloaded.Encrypted, reloaded.EncKey)
	}
}

func TestDeleteForUserRefusesActiveJobAndReturnsArtifacts(t *testing.T) {
	database := openTestDB(t)
	videos := NewVideoStore(database)
	jobs := NewJobStore(database)
	owner := "owner-1"
	video := &models.Video{
		ID:           "delete-me",
		UserID:       &owner,
		OriginalPath: "uploads/delete-me.mp4",
		OriginalName: "delete-me.mp4",
		Status:       models.StatusUploaded,
	}
	if err := videos.Create(video); err != nil {
		t.Fatalf("create video: %v", err)
	}

	job, err := jobs.CreateQueued(video.ID, `{"operations":[{"type":"flip"}]}`)
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if _, err := jobs.ClaimNext(); err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if _, _, err := jobs.CompleteWithOutput(job.ID, "outputs/delete-me.mp4", 10, false, ""); err != nil {
		t.Fatalf("complete job: %v", err)
	}

	// A different user cannot delete or learn about the video.
	if _, err := videos.DeleteForUser(video.ID, "someone-else"); !errors.Is(err, ErrVideoNotFound) {
		t.Fatalf("cross-user delete error = %v, want ErrVideoNotFound", err)
	}

	// Queue another attempt and verify the transactional delete refuses it.
	active, err := jobs.CreateQueued(video.ID, `{"operations":[{"type":"speed","factor":1.5}]}`)
	if err != nil {
		t.Fatalf("create active job: %v", err)
	}
	if _, err := videos.DeleteForUser(video.ID, owner); !errors.Is(err, ErrActiveJob) {
		t.Fatalf("delete with active job error = %v, want ErrActiveJob", err)
	}
	if _, err := videos.Get(video.ID); err != nil {
		t.Fatalf("video disappeared after refused delete: %v", err)
	}

	// Cancel the active attempt; the completed job and its output remain.
	if _, _, err := jobs.RequestCancel(active.ID); err != nil {
		t.Fatalf("cancel active job: %v", err)
	}
	target, err := videos.DeleteForUser(video.ID, owner)
	if err != nil {
		t.Fatalf("delete video: %v", err)
	}
	if target.OriginalPath != "uploads/delete-me.mp4" {
		t.Fatalf("delete target original = %+v", target)
	}
	if len(target.Jobs) != 2 {
		t.Fatalf("delete target jobs = %d, want 2", len(target.Jobs))
	}
	foundOutput := false
	for _, cleanupJob := range target.Jobs {
		if cleanupJob.OutputPath == "outputs/delete-me.mp4" {
			foundOutput = true
		}
	}
	if !foundOutput {
		t.Fatalf("delete target lost completed job output: %+v", target.Jobs)
	}
	if _, err := videos.Get(video.ID); err == nil {
		t.Fatal("video still exists after delete")
	}
	if _, err := jobs.Get(job.ID); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("job still exists after video delete: %v", err)
	}
}

func TestNewJobClearsPreviousOutputEncryptionState(t *testing.T) {
	database := openTestDB(t)
	videos := NewVideoStore(database)
	jobs := NewJobStore(database)
	createTestVideo(t, videos, "encrypted-video")

	job, err := jobs.CreateQueued("encrypted-video", `{"operations":[{"type":"flip"}]}`)
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if _, err := jobs.ClaimNext(); err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if _, _, err := jobs.CompleteWithOutput(job.ID, "outputs/encrypted.mp4", 10, true, "wrapped-key"); err != nil {
		t.Fatalf("complete job: %v", err)
	}
	if _, err := jobs.CreateQueued("encrypted-video", `{"operations":[{"type":"speed","factor":1.5}]}`); err != nil {
		t.Fatalf("create replacement job: %v", err)
	}
	video, err := videos.Get("encrypted-video")
	if err != nil {
		t.Fatalf("get video: %v", err)
	}
	if video.OutputPath != "" || video.OutputEncrypted || video.OutputEncKey != "" {
		t.Fatalf("stale output encryption survived new job: %q/%v/%q", video.OutputPath, video.OutputEncrypted, video.OutputEncKey)
	}
}
