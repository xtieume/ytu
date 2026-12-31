package internal

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Settings holds all user-configurable options (persisted to disk).
type Settings struct {
	OutputDir        string `json:"outputDir"`
	MaxConcurrent    int    `json:"maxConcurrent"`
	DefaultFormat    string `json:"defaultFormat"`
	DefaultQuality   string `json:"defaultQuality"`
	EmbedThumbnail   bool   `json:"embedThumbnail"`
	Language         string `json:"language"`
	LogDir           string `json:"logDir"`
	LogRetentionDays int    `json:"logRetentionDays"`
	// Genres are also folder names in OutputDir.
	Genres []string `json:"genres"`
}

// ServerInfo holds read-only runtime info returned alongside Settings.
type ServerInfo struct {
	OutputDisplayPath string `json:"outputDisplayPath"`
	Port              int    `json:"port"`
	HasFFmpeg         bool   `json:"hasFFmpeg"`
	HasYtdlp          bool   `json:"hasYtdlp"`
	ActiveDL          int    `json:"activeDL"`
	MaxDL             int    `json:"maxDL"`
}

// SettingsResponse is what GET /api/settings returns.
type SettingsResponse struct {
	MoveRetained int `json:"moveRetained,omitempty"`
	Settings
	ServerInfo
}

// SettingsStore manages persistent settings.
type SettingsStore struct {
	mu      sync.RWMutex
	path    string
	current Settings
}

func NewSettingsStore(configDir string, defaults Settings) (*SettingsStore, error) {
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return nil, err
	}
	s := &SettingsStore{
		path:    filepath.Join(configDir, "settings.json"),
		current: defaults,
	}
	// Load saved settings, merging over defaults
	if data, err := os.ReadFile(s.path); err == nil {
		saved := defaults // start from defaults
		if json.Unmarshal(data, &saved) == nil {
			s.current = saved
		}
	}
	if len(s.current.Genres) == 0 {
		s.current.Genres = defaultGenres
	}
	return s, nil
}

func (s *SettingsStore) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// SettingsPatch is used for partial updates from the API.
// Pointer fields let us distinguish "not sent" from explicit false/zero.
type SettingsPatch struct {
	MoveMusic        bool   `json:"moveMusic"`
	OutputDir        string `json:"outputDir"`
	MaxConcurrent    int    `json:"maxConcurrent"`
	DefaultFormat    string `json:"defaultFormat"`
	DefaultQuality   string `json:"defaultQuality"`
	EmbedThumbnail   *bool  `json:"embedThumbnail"` // pointer: nil = not sent
	Language         string `json:"language"`
	LogDir           string `json:"logDir"`
	LogRetentionDays int    `json:"logRetentionDays"`
	// Genres change through /api/genres, which also renames their folders.
	Genres []string `json:"-"`
}

// Patch merges only the explicitly provided fields and persists.
func (s *SettingsStore) Patch(p SettingsPatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.current
	if p.MaxConcurrent < 0 || p.MaxConcurrent > 10 {
		return fmt.Errorf("concurrency must be between 1 and 10")
	}
	if p.LogRetentionDays < 0 || p.LogRetentionDays > 90 {
		return fmt.Errorf("log retention must be between 1 and 90 days")
	}
	if p.Language != "" && p.Language != "vi" && p.Language != "en" {
		return fmt.Errorf("unsupported language")
	}

	if p.Genres != nil {
		next.Genres = p.Genres
	}
	if p.OutputDir != "" {
		next.OutputDir = p.OutputDir
	}
	if p.MaxConcurrent > 0 {
		next.MaxConcurrent = p.MaxConcurrent
	}
	if p.DefaultFormat != "" {
		next.DefaultFormat = p.DefaultFormat
	}
	if p.DefaultQuality != "" {
		next.DefaultQuality = p.DefaultQuality
	}
	if p.EmbedThumbnail != nil {
		next.EmbedThumbnail = *p.EmbedThumbnail
	}
	if p.Language != "" {
		next.Language = p.Language
	}
	if p.LogDir != "" {
		next.LogDir = p.LogDir
	}
	if p.LogRetentionDays > 0 {
		next.LogRetentionDays = p.LogRetentionDays
	}

	if p.DefaultFormat != "" || p.DefaultQuality != "" {
		switch next.DefaultFormat {
		case "mp3":
			if next.DefaultQuality != "128k" && next.DefaultQuality != "192k" && next.DefaultQuality != "320k" {
				return fmt.Errorf("invalid audio quality")
			}
		case "mp4", "webm":
			if next.DefaultQuality != "best" && next.DefaultQuality != "720p" && next.DefaultQuality != "1080p" {
				return fmt.Errorf("invalid video quality")
			}
		default:
			return fmt.Errorf("invalid format")
		}
	}
	if err := s.save(next); err != nil {
		return err
	}
	s.current = next
	return nil

}

func (s *SettingsStore) save(value Settings) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
