package internal

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{}

// Server holds all dependencies for HTTP handlers.
type Server struct {
	Queue       *JobQueue
	Worker      *Worker
	Hub         *Hub
	History     *HistoryStore
	Settings    *SettingsStore
	LogManager  *LogManager
	Port        int
	OutputRoot  string
	OutputLabel string
	LogRoot     string
	Catalog     *Catalog
	Updater     *DownloadUpdater
	Sync        *SyncService
}

// GET /api/settings
func (s *Server) HandleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsResponse())
}

func (s *Server) OutputDisplayPath(path string) string {
	return storageDisplayPath(s.OutputRoot, s.OutputLabel, path)
}

func (s *Server) settingsResponse() SettingsResponse {
	cfg := s.Settings.Get()
	return SettingsResponse{
		Settings: cfg,
		ServerInfo: ServerInfo{
			Port:              s.Port,
			OutputDisplayPath: s.OutputDisplayPath(cfg.OutputDir),
			HasFFmpeg:         HasFFmpeg(),
			HasYtdlp:          HasYtdlp(),
			ActiveDL:          s.Worker.ActiveCount(),
			MaxDL:             s.Worker.MaxCount(),
		},
	}
}

// POST /api/settings
func (s *Server) HandleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var patch SettingsPatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if err := s.validateSettingsFolders(patch); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	old := s.Settings.Get()
	var retained int
	var err error
	if patch.MoveMusic {
		retained, err = s.moveFolder(r, patch)
	} else {
		err = s.Settings.Patch(patch)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg := s.Settings.Get()

	// Apply concurrency change immediately
	if cfg.MaxConcurrent != old.MaxConcurrent {
		s.Worker.SetMaxConcurrent(cfg.MaxConcurrent)
	}

	// Switch log directory if changed
	if s.LogManager != nil && (cfg.LogDir != old.LogDir || cfg.LogRetentionDays != old.LogRetentionDays) {
		if err := s.LogManager.SetDir(cfg.LogDir, cfg.LogRetentionDays); err != nil {
			log.Printf("[warn] log dir switch failed: %v", err)
		}
	}

	response := s.settingsResponse()
	response.MoveRetained = retained
	writeJSON(w, http.StatusOK, response)
}

// GET /api/pick-dir — opens native OS folder picker, returns selected path.
func (s *Server) HandlePickDir(w http.ResponseWriter, r *http.Request) {
	path, err := pickDirectory()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeDownloadError(w http.ResponseWriter, err error) {
	failure := structuredDownloadError(err)
	status := http.StatusBadRequest
	switch failure.Code {
	case "duplicate", "conflict":
		status = http.StatusConflict
	// Not 502: Cloudflare replaces that response, and the reason with it.
	case "network", "folder_missing", "missing_ytdlp", "missing_ffmpeg":
		status = http.StatusServiceUnavailable
	case "disk_full":
		status = http.StatusInsufficientStorage
	}
	if failure.cause != nil {
		log.Printf("[download] %s: %v", failure.Code, failure.cause)
	}
	writeJSON(w, status, map[string]any{"error": failure.Message, "code": failure.Code, "retryable": failure.Retryable, "detail": failure.Detail})
}

func readLink(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeDownloadError(w, downloadFailure("invalid_link", "Use a YouTube video or playlist link.", false))
		return "", false
	}
	return req.URL, true
}

func (s *Server) videoExists(videoID string) bool {
	if videoID == "" {
		return false
	}
	dir := s.Settings.Get().OutputDir
	return (s.Catalog != nil && s.Catalog.HasVideo(dir, videoID)) || s.History.HasVideo(dir, videoID)
}

// POST /api/info
func (s *Server) HandleInfo(w http.ResponseWriter, r *http.Request) {
	url, ok := readLink(w, r)
	if !ok {
		return
	}
	meta, err := FetchMetadataContext(r.Context(), url)
	if err != nil {
		writeDownloadError(w, err)
		return
	}
	meta.AlreadyExists = s.videoExists(meta.ID)
	writeJSON(w, http.StatusOK, meta)
}

// POST /api/playlist
func (s *Server) HandlePlaylist(w http.ResponseWriter, r *http.Request) {
	url, ok := readLink(w, r)
	if !ok {
		return
	}
	items, err := FetchPlaylistContext(r.Context(), url)
	if err != nil {
		writeDownloadError(w, err)
		return
	}
	for i := range items {
		items[i].Exists = s.videoExists(items[i].ID)
	}
	writeJSON(w, http.StatusOK, items)
}

// EnqueueDownload validates and persists a new download before dispatch.
func (s *Server) EnqueueDownload(job *Job) error {
	link, err := ParseYouTubeURL(job.URL)
	if err != nil {
		return err
	}
	if link.VideoID == "" {
		return downloadFailure("invalid_link", "Choose a video from the playlist first.", false)
	}
	cfg := s.Settings.Get()
	if job.Format == "" {
		job.Format = cfg.DefaultFormat
		if job.Format == "" {
			job.Format = "mp3"
		}
	}
	if job.Quality == "" {
		job.Quality = cfg.DefaultQuality
		if !validDownloadPreset(job.Format, job.Quality) {
			job.Quality = "best"
			if job.Format == "mp3" {
				job.Quality = "128k"
			}
		}
	}
	if !validDownloadPreset(job.Format, job.Quality) {
		return downloadFailure("invalid_format", "Choose a supported format and quality.", false)
	}
	if job.Folder != "" && !slices.Contains(cfg.Genres, job.Folder) {
		return downloadFailure("genre_missing", "Choose an existing genre folder.", false)
	}
	if err := downloadStorage(cfg.OutputDir); err != nil {
		return err
	}
	if !HasYtdlp() {
		return downloadFailure("missing_ytdlp", "The server needs yt-dlp.", false)
	}
	if job.Format == "mp3" && !HasFFmpeg() {
		return downloadFailure("missing_ffmpeg", "The server needs FFmpeg to download MP3 files.", false)
	}
	s.Worker.publish.Lock()
	defer s.Worker.publish.Unlock()
	if job.SongID == "" && s.videoExists(link.VideoID) {
		return downloadFailure("duplicate", "This video is already in the library.", false)
	}

	job.ID, job.URL, job.VideoID = rand.Text(), link.VideoURL(), link.VideoID
	job.CreatedAt = time.Now()
	job.reset()
	if err := s.Queue.Enqueue(job); err != nil {
		return err
	}
	s.Worker.Submit(job)
	return nil
}

func validDownloadPreset(format, quality string) bool {
	switch format {
	case "mp3":
		return quality == "128k" || quality == "192k" || quality == "320k" || quality == "best"
	case "mp4", "webm":
		return quality == "best" || quality == "720p" || quality == "1080p"
	default:
		return false
	}
}

// POST /api/download
func (s *Server) HandleDownload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL     string `json:"url"`
		Format  string `json:"format"`
		Quality string `json:"quality"`
		Title   string `json:"title"`
		Artist  string `json:"artist"`
		Seconds int    `json:"seconds"`
		Thumb   string `json:"thumbnailUrl"`
		Folder  string `json:"folder"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		writeDownloadError(w, downloadFailure("invalid_request", "Could not read the download request.", false))
		return
	}
	job := &Job{
		URL: req.URL, Format: req.Format, Quality: req.Quality, Title: req.Title,
		Artist: req.Artist, Seconds: req.Seconds, ThumbnailURL: req.Thumb, Folder: req.Folder,
	}
	if err := s.EnqueueDownload(job); err != nil {
		writeDownloadError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, job)
}

// GET /api/jobs
func (s *Server) HandleJobs(w http.ResponseWriter, r *http.Request) {
	jobs := s.Queue.GetAll()
	for left, right := 0, len(jobs)-1; left < right; left, right = left+1, right-1 {
		jobs[left], jobs[right] = jobs[right], jobs[left]
	}
	writeJSON(w, http.StatusOK, jobs)
}

// DELETE /api/jobs/{id}
func (s *Server) HandleCancelJob(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/jobs/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "id required")
		return
	}
	job := s.Queue.GetByID(id)
	if job == nil || !s.Queue.Cancel(id) {
		writeError(w, http.StatusNotFound, "job not found or already finished")
		return
	}
	s.Worker.save()
	s.Worker.event(job, "status")
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/jobs/{id}/retry
func (s *Server) HandleRetryJob(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/jobs/"), "/retry")
	if err := downloadStorage(s.Settings.Get().OutputDir); err != nil {
		writeDownloadError(w, err)
		return
	}
	job := s.Queue.Retry(id)
	if job == nil {
		writeError(w, http.StatusNotFound, "job not found or not retryable")
		return
	}
	s.Worker.save()
	s.Worker.Submit(job)
	writeJSON(w, http.StatusOK, job)
}

// GET /api/history
func (s *Server) HandleGetHistory(w http.ResponseWriter, r *http.Request) {
	entries := s.History.GetAll()
	byID := make(map[string]HistoryEntry, len(entries))
	for _, entry := range entries {
		byID[entry.ID] = entry
	}
	for _, job := range s.Queue.GetAll() {
		job.mu.Lock()
		byID[job.ID] = historyFromJob(job)
		job.mu.Unlock()
	}
	entries = make([]HistoryEntry, 0, len(byID))
	for _, entry := range byID {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		order := func(entry HistoryEntry) time.Time {
			if entry.CompletedAt.IsZero() {
				return entry.CreatedAt
			}
			return entry.CompletedAt
		}
		a, b := order(entries[i]), order(entries[j])
		if a.Equal(b) {
			return entries[i].ID > entries[j].ID
		}
		return a.After(b)
	})
	writeJSON(w, http.StatusOK, entries)
}

// DELETE /api/history
func (s *Server) HandleClearHistory(w http.ResponseWriter, r *http.Request) {
	s.Worker.publish.Lock()
	defer s.Worker.publish.Unlock()
	if err := errors.Join(s.History.Clear(), s.Queue.ClearFinished("")); err != nil {
		writeError(w, http.StatusInternalServerError, "could not clear history")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DELETE /api/history/{id}
func (s *Server) HandleDeleteHistory(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/history/")
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusBadRequest, "id required")
		return
	}
	s.Worker.publish.Lock()
	defer s.Worker.publish.Unlock()
	if err := errors.Join(s.History.Remove(id), s.Queue.ClearFinished(id)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not clear history entry")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/download-system
func (s *Server) HandleDownloadSystem(w http.ResponseWriter, r *http.Request) {
	cfg := s.Settings.Get()
	free, known := downloadFreeBytes(cfg.OutputDir)
	storageCode := ""
	if err := downloadStorage(cfg.OutputDir); err != nil {
		storageCode = structuredDownloadError(err).Code
	}
	var update DownloadUpdateState
	if s.Updater != nil {
		update = s.Updater.State()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"canUpdate": s.Updater != nil, "update": update, "hasFFmpeg": HasFFmpeg(), "hasYtdlp": HasYtdlp(), "storageCode": storageCode,
		"freeBytes": free, "freeBytesKnown": known, "minFreeBytes": minimumDownloadSpace,
	})
}

// GET /ws/{jobId}
func (s *Server) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	jobID := strings.TrimPrefix(r.URL.Path, "/ws/")
	if jobID == "" {
		http.Error(w, "jobId required", http.StatusBadRequest)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	// Send current job state immediately
	if job := s.Queue.GetByID(jobID); job != nil {
		job.mu.Lock()
		_ = conn.WriteJSON(map[string]any{
			"type":        "state",
			"jobId":       job.ID,
			"status":      string(job.Status),
			"phase":       job.Phase,
			"error":       job.Error,
			"errorCode":   job.ErrorCode,
			"errorDetail": job.ErrorDetail,
			"outputPath":  job.OutputPath,
			"fileSize":    job.FileSize,
			"retryable":   job.Retryable,
			"percent":     job.Progress,
			"speed":       job.Speed,
			"eta":         job.ETA,
		})
		job.mu.Unlock()
	}

	s.Hub.Register(jobID, conn)

	// Keep connection alive, unregister on client disconnect
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			s.Hub.Unregister(jobID, conn)
			return
		}
	}
}
