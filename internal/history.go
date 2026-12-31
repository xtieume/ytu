package internal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// HistoryEntry records a completed download.
type HistoryEntry struct {
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	Title        string    `json:"title"`
	Artist       string    `json:"artist,omitempty"`
	Seconds      int       `json:"seconds,omitempty"`
	VideoID      string    `json:"videoId,omitempty"`
	Status       JobStatus `json:"status"`
	Phase        string    `json:"phase"`
	Error        string    `json:"error,omitempty"`
	ErrorCode    string    `json:"errorCode,omitempty"`
	ErrorDetail  string    `json:"errorDetail,omitempty"`
	Retryable    bool      `json:"retryable"`
	Progress     float64   `json:"progress"`
	CreatedAt    time.Time `json:"createdAt,omitzero"`
	Format       string    `json:"format"`
	Quality      string    `json:"quality"`
	OutputPath   string    `json:"outputPath"`
	FileSize     int64     `json:"fileSize"`
	ThumbnailURL string    `json:"thumbnailUrl"`
	CompletedAt  time.Time `json:"completedAt"`
}

// HistoryStore manages persistent download history.
type HistoryStore struct {
	mu      sync.Mutex
	path    string
	entries []HistoryEntry
}

func NewHistoryStore(configDir string) (*HistoryStore, error) {
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(configDir, "history.json")
	s := &HistoryStore{path: path}
	if err := s.load(); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return s, nil
}

func (s *HistoryStore) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.entries); err != nil {
		return err
	}
	for i := range s.entries {
		e := &s.entries[i]
		if e.Status == "" {
			e.Status, e.Phase, e.Progress = StatusDone, "done", 100
		}
		if e.VideoID == "" {
			if link, err := ParseYouTubeURL(e.URL); err == nil {
				e.VideoID = link.VideoID
			}
		}
	}
	return nil
}

func (s *HistoryStore) save() error {
	data, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Append adds a new entry and persists to disk.
func (s *HistoryStore) Append(e HistoryEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.entries {
		if s.entries[i].ID == e.ID {
			s.entries[i] = e
			return s.save()
		}
	}
	s.entries = append(s.entries, e)
	return s.save()
}

// GetAll returns history sorted by completedAt descending (max 200).
func (s *HistoryStore) GetAll() []HistoryEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]HistoryEntry, len(s.entries))
	copy(result, s.entries)
	sort.Slice(result, func(i, j int) bool {
		return result[i].CompletedAt.After(result[j].CompletedAt)
	})
	if len(result) > 200 {
		result = result[:200]
	}
	return result
}

// Clear removes all history entries.
func (s *HistoryStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = nil
	return s.save()
}

func historyFromJob(j *Job) HistoryEntry {
	return HistoryEntry{
		ID: j.ID, URL: j.URL, Title: j.Title, Artist: j.Artist, Seconds: j.Seconds, VideoID: j.VideoID,
		Status: j.Status, Phase: j.Phase, Error: j.Error, ErrorCode: j.ErrorCode, ErrorDetail: j.ErrorDetail, Retryable: j.Retryable,
		Progress: j.Progress, Format: j.Format, Quality: j.Quality, OutputPath: j.OutputPath, FileSize: j.FileSize,
		ThumbnailURL: j.ThumbnailURL, CreatedAt: j.CreatedAt, CompletedAt: j.CompletedAt,
	}
}

func (s *HistoryStore) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, entry := range s.entries {
		if entry.ID == id {
			s.entries = append(s.entries[:i], s.entries[i+1:]...)
			return s.save()
		}
	}
	return nil
}

func (s *HistoryStore) HasVideo(dir, videoID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.VideoID == videoID && relativeMusicPath(dir, e.OutputPath) != "" {
			if file, err := os.Lstat(e.OutputPath); err == nil && file.Mode().IsRegular() {
				return true
			}
		}
	}
	return false
}
