package internal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type JobStatus string

const (
	StatusPending   JobStatus = "pending"
	StatusRunning   JobStatus = "running"
	StatusDone      JobStatus = "done"
	StatusError     JobStatus = "error"
	StatusCancelled JobStatus = "cancelled"
)

type Job struct {
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	VideoID      string    `json:"videoId,omitempty"`
	SongID       string    `json:"songId,omitempty"`
	KeepOld      bool      `json:"keepOld,omitempty"`
	Refresh      bool      `json:"refresh,omitempty"` // Replace the song even with the same version.
	Title        string    `json:"title"`
	Artist       string    `json:"artist,omitempty"`
	Seconds      int       `json:"seconds,omitempty"`
	Format       string    `json:"format"`
	Quality      string    `json:"quality"`
	Folder       string    `json:"folder,omitempty"`
	Status       JobStatus `json:"status"`
	Phase        string    `json:"phase"`
	Progress     float64   `json:"progress"`
	Speed        string    `json:"speed"`
	ETA          string    `json:"eta"`
	OutputPath   string    `json:"outputPath"`
	FileSize     int64     `json:"fileSize"`
	ThumbnailURL string    `json:"thumbnailUrl"`
	CreatedAt    time.Time `json:"createdAt"`
	CompletedAt  time.Time `json:"completedAt,omitzero"`
	Error        string    `json:"error,omitempty"`
	ErrorCode    string    `json:"errorCode,omitempty"`
	ErrorDetail  string    `json:"errorDetail,omitempty"`
	Retryable    bool      `json:"retryable"`

	cancel context.CancelFunc
	mu     sync.Mutex
}

type jobData Job

func (j *Job) MarshalJSON() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return json.Marshal((*jobData)(j))
}

func (j *Job) reset() {
	j.Status, j.Phase = StatusPending, "queued"
	j.Progress, j.Speed, j.ETA = 0, "", ""
	j.Error, j.ErrorCode, j.ErrorDetail, j.Retryable = "", "", "", false
	j.CompletedAt = time.Time{}
}

type JobQueue struct {
	mu   sync.Mutex
	jobs []*Job
	path string
}

func NewJobQueue() *JobQueue { return &JobQueue{} }

func OpenJobQueue(configDir string) (*JobQueue, error) {
	q := &JobQueue{path: filepath.Join(configDir, "jobs.json")}
	data, err := os.ReadFile(q.path)
	if errors.Is(err, os.ErrNotExist) {
		return q, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &q.jobs); err != nil {
		return nil, err
	}
	for _, job := range q.jobs {
		if job.Status == StatusRunning || job.Status == StatusPending {
			job.reset()
		}
	}
	return q, q.persistLocked()
}

func (q *JobQueue) Persist() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.persistLocked()
}

func (q *JobQueue) persistLocked() error {
	if q.path == "" {
		return nil
	}
	data, err := json.Marshal(q.jobs)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(q.path), ".jobs-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), q.path)
}

func (q *JobQueue) Enqueue(job *Job) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, current := range q.jobs {
		current.mu.Lock()
		duplicate := current.active() && (current.VideoID == job.VideoID ||
			(job.SongID != "" && current.SongID == job.SongID))
		current.mu.Unlock()
		if duplicate {
			return downloadFailure("duplicate", "This video is already in the download queue.", false)
		}
	}
	q.jobs = append(q.jobs, job)
	if err := q.persistLocked(); err != nil {
		q.jobs = q.jobs[:len(q.jobs)-1]
		return err
	}
	return nil
}

func (j *Job) active() bool {
	return j.Status == StatusPending || j.Status == StatusRunning || j.cancel != nil
}

func (q *JobQueue) GetAll() []*Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]*Job{}, q.jobs...)
}

func (q *JobQueue) GetByID(id string) *Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

func (q *JobQueue) Claim(cancel context.CancelFunc) *Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		j.mu.Lock()
		if j.Status == StatusPending {
			j.Status, j.Phase = StatusRunning, "downloading"
			j.cancel = cancel
			j.mu.Unlock()
			return j
		}
		j.mu.Unlock()
	}
	return nil
}

func (q *JobQueue) Cancel(id string) bool {
	j := q.GetByID(id)
	if j == nil {
		return false
	}
	j.mu.Lock()
	if j.Status != StatusPending && j.Status != StatusRunning {
		j.mu.Unlock()
		return false
	}
	j.Status, j.Phase, j.CompletedAt = StatusCancelled, "canceled", time.Now()
	if j.cancel != nil {
		j.cancel()
	}
	j.mu.Unlock()
	return true
}

func (q *JobQueue) Retry(id string) *Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, job := range q.jobs {
		if job.ID != id {
			continue
		}
		for _, other := range q.jobs {
			if other == job {
				continue
			}
			other.mu.Lock()
			duplicate := other.active() && (other.VideoID == job.VideoID ||
				(job.SongID != "" && other.SongID == job.SongID))
			other.mu.Unlock()
			if duplicate {
				return nil
			}
		}
		job.mu.Lock()
		if job.cancel != nil || (job.Status != StatusCancelled && (job.Status != StatusError || !job.Retryable)) {
			job.mu.Unlock()
			return nil
		}
		job.reset()
		job.mu.Unlock()
		return job
	}
	return nil
}

func (q *JobQueue) ClearFinished(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	remaining := make([]*Job, 0, len(q.jobs))
	for _, job := range q.jobs {
		job.mu.Lock()
		keep := job.active() || (id != "" && job.ID != id)
		job.mu.Unlock()
		if keep {
			remaining = append(remaining, job)
		}
	}
	old := q.jobs
	q.jobs = remaining
	if err := q.persistLocked(); err != nil {
		q.jobs = old
		return err
	}
	return nil
}
