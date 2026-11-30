package job

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/SwayKh/Motion/internal/logger"
	"github.com/SwayKh/Motion/internal/models"
	"github.com/SwayKh/Motion/internal/service"
)

func (m *Manager) worker(id int) {
	defer m.wg.Done()

	for {
		if m.ctx.Err() != nil {
			return
		}

		job, err := m.jobs.ClaimNext()
		if errors.Is(err, sql.ErrNoRows) {
			if !m.sleep() {
				return
			}
			continue
		}
		if err != nil {
			logger.Error.Printf("worker=%d claim failed err=%v", id, err)
			if !m.sleep() {
				return
			}
			continue
		}

		logger.Info.Printf("worker=%d processing job=%s video=%s", id, job.ID, job.VideoID)
		m.runJob(job)
	}
}

func (m *Manager) runJob(job *models.Job) {
	var (
		ctx    context.Context
		cancel context.CancelFunc
	)
	if m.timeout > 0 {
		ctx, cancel = context.WithTimeout(m.ctx, m.timeout)
	} else {
		ctx, cancel = context.WithCancel(m.ctx)
	}
	m.registerCancel(job.ID, cancel)
	defer func() {
		cancel()
		m.unregisterCancel(job.ID)
	}()

	defer func() {
		if recovered := recover(); recovered != nil {
			logger.Error.Printf("job=%s panicked err=%v", job.ID, recovered)
			removeJobArtifacts(job, m.st)
			if m.ctx.Err() != nil {
				m.requeueOrCancel(job.ID)
				return
			}
			m.failOrCancel(job.ID, "processing stopped unexpectedly")
		}
	}()

	var req models.ProcessRequest
	if err := json.Unmarshal([]byte(job.Operations), &req); err != nil || len(req.Operations) == 0 {
		removeJobArtifacts(job, m.st)
		m.failOrCancel(job.ID, "invalid saved operations")
		return
	}

	video, err := m.videos.Get(job.VideoID)
	if err != nil {
		removeJobArtifacts(job, m.st)
		m.failOrCancel(job.ID, "source video record is no longer available")
		logger.Error.Printf("job=%s loading source video failed err=%v", job.ID, err)
		return
	}

	result, processErr := service.ProcessJob(ctx, service.ProcessInput{
		Job:     job,
		Video:   video,
		Storage: m.st,
		Resolve: m.buildResolver(video),
		Request: req,
		OnProgress: func(progress float64) {
			if err := m.jobs.UpdateProgress(job.ID, progress); err != nil {
				logger.Error.Printf("job=%s progress update failed err=%v", job.ID, err)
			}
		},
	})

	current, err := m.jobs.Get(job.ID)
	if err != nil {
		logger.Error.Printf("job=%s reload after processing failed err=%v", job.ID, err)
		removeJobArtifacts(job, m.st)
		return
	}

	switch {
	case current.Status == models.StatusCancelRequested:
		removeJobArtifacts(job, m.st)
		if _, _, err := m.jobs.MarkCancelled(job.ID); err != nil {
			logger.Error.Printf("job=%s cancellation update failed err=%v", job.ID, err)
		}
		logger.Info.Printf("job=%s cancelled", job.ID)
		return

	case current.Status == models.StatusCancelled:
		removeJobArtifacts(job, m.st)
		return

	case m.ctx.Err() != nil:
		removeJobArtifacts(job, m.st)
		m.requeueOrCancel(job.ID)
		return

	case errors.Is(processErr, context.DeadlineExceeded):
		removeJobArtifacts(job, m.st)
		m.failOrCancel(job.ID, "processing timed out; the video may be too complex for the configured limit")
		logger.Info.Printf("job=%s timed out after %s", job.ID, m.timeout)
		return

	case processErr == nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		// Saving/encrypting the output happens after the FFmpeg pipeline. A
		// deadline that fires there must still fail the job, not record a
		// half-finished result.
		removeJobArtifacts(job, m.st)
		m.failOrCancel(job.ID, "processing timed out while saving the output")
		logger.Info.Printf("job=%s timed out after %s", job.ID, m.timeout)
		return

	case processErr != nil:
		removeJobArtifacts(job, m.st)
		m.failOrCancel(job.ID, processErr.Error())
		return
	}

	outputSize, statErr := completedOutputSize(result.OutputPath)
	if statErr != nil {
		logger.Error.Printf("job=%s final output check failed err=%v", job.ID, statErr)
		removeJobArtifacts(job, m.st)
		m.failOrCancel(job.ID, "failed to save processing result")
		return
	}
	updated, ok, err := m.jobs.CompleteWithOutput(job.ID, result.OutputPath, outputSize, result.Encrypted, result.EncKey)
	if err != nil {
		logger.Error.Printf("job=%s completion update failed err=%v", job.ID, err)
		removeJobArtifacts(job, m.st)
		m.failOrCancel(job.ID, "failed to save processing result")
		return
	}
	if !ok {
		// Cancellation won the race with completion. Never leave an output
		// that the database does not consider complete.
		removeJobArtifacts(job, m.st)
		current, getErr := m.jobs.Get(job.ID)
		if getErr == nil && current.Status == models.StatusCancelRequested {
			if _, _, markErr := m.jobs.MarkCancelled(job.ID); markErr != nil {
				logger.Error.Printf("job=%s cancellation update failed err=%v", job.ID, markErr)
			}
		}
		return
	}

	logger.Info.Printf(
		"worker completed job=%s video=%s outputType=%s",
		updated.ID,
		updated.VideoID,
		result.OutputType,
	)
}

// buildResolver returns a SourceResolver that only exposes videos owned by the
// same user as the primary video. This prevents an operation from reading
// another account's media even if a crafted request references it.
func (m *Manager) buildResolver(primary *models.Video) service.SourceResolver {
	owner := ""
	if primary != nil && primary.UserID != nil {
		owner = *primary.UserID
	}

	return func(videoID string) (*models.Video, error) {
		if primary != nil && (videoID == "" || videoID == primary.ID) {
			return primary, nil
		}
		video, err := m.videos.Get(videoID)
		if err != nil {
			return nil, err
		}
		videoOwner := ""
		if video.UserID != nil {
			videoOwner = *video.UserID
		}
		if videoOwner != owner {
			return nil, fmt.Errorf("video %s is not accessible", videoID)
		}
		return video, nil
	}
}

// completedOutputSize verifies that the final stored output exists, is a
// regular file, and is non-empty before the job is marked complete.
func completedOutputSize(path string) (int64, error) {
	if path == "" {
		return 0, fmt.Errorf("output path is empty")
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("output is not a regular file")
	}
	if info.Size() == 0 {
		return 0, fmt.Errorf("output is empty")
	}
	return info.Size(), nil
}

func (m *Manager) failOrCancel(jobID, message string) error {
	_, ok, err := m.jobs.Fail(jobID, message)
	if err != nil {
		logger.Error.Printf("job=%s failure update failed err=%v", jobID, err)
		return err
	}
	if ok {
		return nil
	}

	current, err := m.jobs.Get(jobID)
	if err != nil {
		return err
	}
	if current.Status == models.StatusCancelRequested {
		if _, _, err := m.jobs.MarkCancelled(jobID); err != nil {
			logger.Error.Printf("job=%s cancellation update failed err=%v", jobID, err)
			return err
		}
	}
	return nil
}

func (m *Manager) requeueOrCancel(jobID string) {
	current, err := m.jobs.Get(jobID)
	if err != nil {
		logger.Error.Printf("job=%s reload for shutdown failed err=%v", jobID, err)
		return
	}

	if current.Status == models.StatusCancelRequested {
		if _, _, err := m.jobs.MarkCancelled(jobID); err != nil {
			logger.Error.Printf("job=%s cancellation update failed err=%v", jobID, err)
		}
		return
	}

	_, ok, err := m.jobs.Requeue(jobID)
	if err != nil {
		logger.Error.Printf("job=%s requeue after shutdown failed err=%v", jobID, err)
		return
	}
	if ok {
		logger.Info.Printf("job=%s requeued after shutdown", jobID)
	}
}

// Recover repairs jobs interrupted by a previous process. It must run before
// workers start.
func (m *Manager) Recover() error {
	interrupted, err := m.jobs.ListByStatus(
		models.StatusProcessing,
		models.StatusCancelRequested,
	)
	if err != nil {
		return fmt.Errorf("loading interrupted jobs: %w", err)
	}

	var recoveryErrors []error
	for i := range interrupted {
		job := &interrupted[i]
		removeJobArtifacts(job, m.st)

		if job.Status == models.StatusCancelRequested {
			if _, _, err := m.jobs.MarkCancelled(job.ID); err != nil {
				logger.Error.Printf("job=%s recovery cancellation failed err=%v", job.ID, err)
				recoveryErrors = append(recoveryErrors, fmt.Errorf("cancelling job %s: %w", job.ID, err))
			} else {
				logger.Info.Printf("job=%s cancelled during recovery", job.ID)
			}
			continue
		}

		if _, err := os.Stat(job.SourcePath); err != nil {
			if err := m.failOrCancel(job.ID, "source file is no longer available"); err != nil {
				recoveryErrors = append(recoveryErrors, fmt.Errorf("failing job %s: %w", job.ID, err))
			}
			logger.Info.Printf("job=%s failed recovery: source missing", job.ID)
			continue
		}

		var req models.ProcessRequest
		if err := json.Unmarshal([]byte(job.Operations), &req); err != nil || len(req.Operations) == 0 {
			if err := m.failOrCancel(job.ID, "invalid saved operations"); err != nil {
				recoveryErrors = append(recoveryErrors, fmt.Errorf("failing job %s: %w", job.ID, err))
			}
			logger.Info.Printf("job=%s failed recovery: invalid operations", job.ID)
			continue
		}

		_, ok, err := m.jobs.Requeue(job.ID)
		if err != nil {
			logger.Error.Printf("job=%s recovery requeue failed err=%v", job.ID, err)
			recoveryErrors = append(recoveryErrors, fmt.Errorf("requeueing job %s: %w", job.ID, err))
			continue
		}
		if ok {
			logger.Info.Printf("job=%s requeued after restart", job.ID)
		}
	}

	m.Notify()
	return errors.Join(recoveryErrors...)
}
