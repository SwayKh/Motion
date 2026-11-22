package job

import (
	"errors"
	"time"

	"github.com/SwayKh/Motion/internal/db"
	"github.com/SwayKh/Motion/internal/logger"
	"github.com/SwayKh/Motion/internal/models"
	"github.com/SwayKh/Motion/internal/preview"
	"github.com/SwayKh/Motion/internal/storage"
)

const (
	defaultCleanupInterval  = time.Hour
	defaultCleanupRetention = 24 * time.Hour
)

func StartCleaner(store *db.VideoStore, st *storage.Manager, retention, interval time.Duration, previews *preview.Manager) {
	if st == nil {
		st = storage.Default()
	}
	if interval <= 0 {
		interval = defaultCleanupInterval
	}
	if retention <= 0 {
		retention = defaultCleanupRetention
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for range ticker.C {
		if err := cleanupExpired(store, time.Now(), st, retention, previews); err != nil {
			logger.Error.Printf("cleanup failed err=%v", err)
		}
	}
}

func cleanupExpired(store *db.VideoStore, now time.Time, st *storage.Manager, retention time.Duration, previews *preview.Manager) error {
	if st == nil {
		st = storage.Default()
	}
	if retention <= 0 {
		retention = defaultCleanupRetention
	}
	logger.Info.Println("cleanup started")
	expiredBefore := now.Add(-retention)

	videos, err := store.ListExpiredVideos(expiredBefore)
	if err != nil {
		return err
	}

	var cleanupErrors []error
	for _, video := range videos {
		target, deleted, err := store.DeleteExpiredVideo(video.ID, expiredBefore)
		if err != nil {
			cleanupErrors = append(cleanupErrors, err)
			continue
		}
		if !deleted {
			logger.Info.Printf("cleanup skipped video=%s because it is no longer eligible", video.ID)
			continue
		}

		logger.Info.Printf("cleanup deleting video=%s", target.VideoID)
		for _, cleanupJob := range target.Jobs {
			removeJobArtifacts(&models.Job{
				ID:         cleanupJob.ID,
				OutputPath: cleanupJob.OutputPath,
			}, st)
		}
		removeFile(target.OriginalPath, target.VideoID, "upload", st)
		removeFile(target.OutputPath, target.VideoID, "output", st)
		if previews != nil {
			previews.RemoveForVideo(target.VideoID)
		}
	}

	return errors.Join(cleanupErrors...)
}

func removeFile(path, videoID, kind string, st *storage.Manager) {
	if path == "" {
		return
	}
	if err := st.Remove(path); err != nil {
		logger.Error.Printf("cleanup delete %s failed video=%s err=%v", kind, videoID, err)
	}
}
