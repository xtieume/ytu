package internal

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const minimumDownloadSpace = 200_000_000

// Worker runs a single dispatcher with a bounded number of active downloads.
type Worker struct {
	mu       sync.Mutex
	publish  sync.Mutex
	running  int
	maxConc  int
	queue    *JobQueue
	hub      *Hub
	history  *HistoryStore
	settings *SettingsStore
	Catalog  *Catalog

	context context.Context
	cancel  context.CancelFunc
	wake    chan struct{}
	start   sync.Once
	group   sync.WaitGroup
	run     func(context.Context, *Job, string, func(float64, string, string), func(), bool) (string, error)
}

func NewWorker(maxConcurrent int, q *JobQueue, hub *Hub, history *HistoryStore, settings *SettingsStore) *Worker {
	ctx, cancel := context.WithCancel(context.Background())
	return &Worker{
		maxConc: max(1, maxConcurrent), queue: q, hub: hub, history: history, settings: settings,
		context: ctx, cancel: cancel, wake: make(chan struct{}, 1), run: RunDownload,
	}
}

func (w *Worker) ActiveCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running
}

func (w *Worker) MaxCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.maxConc
}

func (w *Worker) SetMaxConcurrent(n int) {
	w.mu.Lock()
	w.maxConc = max(1, n)
	w.mu.Unlock()
	w.signal()
}

func (w *Worker) Resume() {
	w.start.Do(func() {
		w.group.Add(1)
		go w.dispatch()
	})
	w.signal()
}

func (w *Worker) Close() {
	w.cancel()
	w.group.Wait()
}

// Submit wakes the dispatcher after the caller has persisted its job.
func (w *Worker) Submit(_ *Job) { w.Resume() }

func (w *Worker) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func downloadStorage(dir string) error {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return downloadFailure("folder_missing", "The music folder is unavailable.", true)
	}
	if free, known := downloadFreeBytes(dir); known && free < minimumDownloadSpace {
		return downloadFailure("disk_full", "There is not enough space in the music folder.", true)
	}
	return nil
}

func (w *Worker) dispatch() {
	defer w.group.Done()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-w.context.Done():
			return
		case <-ticker.C:
		case <-w.wake:
		}
		for w.context.Err() == nil {
			w.mu.Lock()
			cfg := w.settings.Get()
			if downloadStorage(cfg.OutputDir) != nil {
				w.mu.Unlock()
				break
			}
			if w.running >= w.maxConc {
				w.mu.Unlock()
				break
			}
			ctx, cancel := context.WithCancel(w.context)
			job := w.queue.Claim(cancel)
			if job == nil {
				cancel()
				w.mu.Unlock()
				break
			}
			w.running++
			w.group.Add(1)
			w.mu.Unlock()
			go func() {
				defer w.group.Done()
				defer cancel()
				w.download(ctx, cfg, job)
				w.mu.Lock()
				w.running--
				w.mu.Unlock()
				w.signal()
			}()
		}
	}
}

func (w *Worker) download(ctx context.Context, cfg Settings, job *Job) {
	w.save()
	w.event(job, "status")

	staged, err := w.downloadToStage(ctx, cfg, job)
	if staged != "" {
		defer os.RemoveAll(filepath.Dir(staged))
	}
	// Cancellation and publication have one boundary. Once published, the job is done.
	w.publish.Lock()
	job.mu.Lock()
	wasCancelled := job.Status == StatusCancelled
	if wasCancelled {
		err = context.Canceled
	} else if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		if job.SongID != "" {
			if w.Catalog == nil {
				err = errors.New("song catalog unavailable")
			} else {
				job.OutputPath, err = w.Catalog.PublishReplacement(cfg.OutputDir, job, staged, cfg.EmbedThumbnail)
			}
		} else {
			job.OutputPath, err = publishDownload(cfg.OutputDir, findGenre(w.settings.Get().Genres, job.Folder), job.VideoID, staged)
		}
	}
	job.cancel = nil
	event := "status"
	switch {
	case wasCancelled:
		// Cancel set the terminal state while the staging files were removed.
	case w.context.Err() != nil && errors.Is(err, context.Canceled):
		job.reset()
	case err != nil:
		failure := structuredDownloadError(err)
		if failure.Code == "disk_full" || failure.Code == "folder_missing" {
			job.reset()
		} else {
			job.Status, job.Phase = StatusError, "failed"
			job.Error, job.ErrorCode, job.ErrorDetail, job.Retryable = failure.Message, failure.Code, failure.Detail, failure.Retryable
			job.CompletedAt = time.Now()
			event = "error"
		}
		if failure.cause != nil {
			log.Printf("[download %s] %s: %v", job.ID, failure.Code, failure.cause)
		}
	default:
		job.Status, job.Phase, job.Progress = StatusDone, "done", 100
		job.CompletedAt = time.Now()
		if info, statErr := os.Stat(job.OutputPath); statErr == nil {
			job.FileSize = info.Size()
		}
		event = "done"
	}
	entry := historyFromJob(job)
	job.mu.Unlock()

	if entry.Status == StatusDone {
		if w.Catalog != nil && job.SongID == "" {
			if err := w.Catalog.RecordDownload(cfg.OutputDir, entry); err != nil {
				log.Printf("[download %s] save catalog metadata: %v", job.ID, err)
			}
		}
		if err := w.history.Append(entry); err != nil {
			log.Printf("[download %s] save history: %v", job.ID, err)
		}
	}
	w.save()
	w.publish.Unlock()
	w.event(job, event)
}

func (w *Worker) downloadToStage(ctx context.Context, cfg Settings, job *Job) (string, error) {
	if job.Format == "mp3" && !HasFFmpeg() {
		return "", downloadFailure("missing_ffmpeg", "The server needs FFmpeg to download MP3 files.", false)
	}
	if err := downloadStorage(cfg.OutputDir); err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(cfg.OutputDir)
	if err != nil {
		return "", err
	}
	// Clear leftovers from an interrupted process only for this persisted job.
	prefix := ".ytu-download-" + job.ID + "-"
	if files, readErr := os.ReadDir(absolute); readErr == nil {
		for _, file := range files {
			if file.IsDir() && strings.HasPrefix(file.Name(), prefix) {
				_ = os.RemoveAll(filepath.Join(absolute, file.Name()))
			}
		}
	}
	stage, err := os.MkdirTemp(absolute, prefix)
	if err != nil {
		return "", classifyDownloadError(ctx, err, err.Error())
	}
	finished := false
	defer func() {
		if !finished {
			_ = os.RemoveAll(stage)
		}
	}()

	var result string
	for attempt := 0; attempt < 4; attempt++ {
		result, err = w.run(ctx, job, stage, func(pct float64, speed, eta string) {
			job.mu.Lock()
			job.Progress, job.Speed, job.ETA = pct, speed, eta
			job.mu.Unlock()
			w.event(job, "progress")
		}, func() {
			job.mu.Lock()
			changed := job.Status == StatusRunning && job.Phase != "converting"
			if changed {
				job.Phase = "converting"
			}
			job.mu.Unlock()
			if changed {
				w.event(job, "status")
			}
		}, cfg.EmbedThumbnail && job.SongID == "" && job.Format == "mp3" && HasFFmpeg())
		if err == nil {
			break
		}
		failure := structuredDownloadError(err)
		if failure.Code != "network" || !failure.Retryable || attempt == 3 {
			return "", err
		}
		delay := time.NewTimer(time.Duration(1<<attempt) * time.Second)
		select {
		case <-ctx.Done():
			delay.Stop()
			return "", ctx.Err()
		case <-delay.C:
		}
	}
	if filepath.Dir(result) != stage {
		return "", downloadFailure("invalid_media", "The download produced an unexpected file.", false)
	}
	file, err := os.Lstat(result)
	if err != nil || !file.Mode().IsRegular() || file.Size() == 0 {
		return "", downloadFailure("invalid_media", "The download did not produce a usable file.", false)
	}
	finished = true
	return result, nil
}

// publishDownload moves a finished file into folder, or the top level when folder is empty.
func publishDownload(dir, folder, videoID, staged string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", classifyDownloadError(context.Background(), err, err.Error())
	}
	defer root.Close()
	if folder != "" {
		folder = diskFolder(root, folder)
	}
	if err := makeMusicFolder(root, folder); err != nil {
		return "", classifyDownloadError(context.Background(), err, err.Error())
	}
	stem := strings.TrimSuffix(filepath.Base(staged), filepath.Ext(staged))
	extension := filepath.Ext(staged)
	for index := 0; index < 1000; index++ {
		name := stem + extension
		if index == 1 {
			name = fmt.Sprintf("%s (%s)%s", stem, videoID, extension)
		} else if index > 1 {
			name = fmt.Sprintf("%s (%s %d)%s", stem, videoID, index, extension)
		}
		path := filepath.Join(dir, folder, name)
		if _, err := os.Lstat(path); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err := claimFile(root, staged, filepath.Join(folder, name)); errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return "", classifyDownloadError(context.Background(), err, err.Error())
		}
		return path, nil
	}
	return "", downloadFailure("conflict", "Could not choose an unused filename.", false)
}

func (w *Worker) save() {
	if err := w.queue.Persist(); err != nil {
		log.Printf("persist download queue: %v", err)
	}
}

func (w *Worker) event(job *Job, kind string) {
	job.mu.Lock()
	msg := map[string]any{
		"type": kind, "jobId": job.ID, "status": job.Status, "phase": job.Phase,
		"percent": job.Progress, "speed": job.Speed, "eta": job.ETA, "message": job.Error,
		"errorCode": job.ErrorCode, "errorDetail": job.ErrorDetail, "retryable": job.Retryable, "outputPath": job.OutputPath, "fileSize": job.FileSize,
	}
	job.mu.Unlock()
	w.hub.Broadcast(job.ID, msg)
}
