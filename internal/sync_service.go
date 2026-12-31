package internal

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const syncMaxFile = int64(16 << 30)

type SyncService struct {
	DisplayPath func(string) string
	settings    *SettingsStore
	drive       *syncDrive
	mu          sync.Mutex
	moved       int // Counts library moves, so a plan made before one cannot start.
	active      *syncRun
	last        SyncStatus
	tracks      func(string) ([]SyncVersion, error)
	remember    func(string, []SyncVersion) error
	// Set by UseCatalog so files and the songs that own them change together.
	trash   func(dir, file string) error
	retire  func(dir, name string) error
	record  func(dir, file, replaced string, version SyncVersion) error
	move    func(dir, from, to string) error
	cacheMu sync.Mutex
	hashes  map[string]string
}

type syncInventory struct {
	Target    string        `json:"target"`
	Peer      string        `json:"peer,omitempty"`
	Available bool          `json:"available"`
	Right     []SyncVersion `json:"right,omitempty"`
	Options   SyncOptions   `json:"options"`
	PlanID    string        `json:"planId,omitempty"`
	Approve   bool          `json:"approve,omitempty"`
	Automatic bool          `json:"automatic,omitempty"`
}

type SyncCapacity struct {
	Total   int64 `json:"total"`
	Free    int64 `json:"free"`
	Known   bool  `json:"known"`
	Require int64 `json:"require"`
	Delta   int64 `json:"delta"`
}

type SyncPlan struct {
	ID      string         `json:"id"`
	Items   []SyncPlanItem `json:"items"`
	Target  string         `json:"target"`
	Label   string         `json:"label"`
	Local   SyncCapacity   `json:"local"`
	Remote  SyncCapacity   `json:"remote"`
	Deletes []string       `json:"deletes"`
	Wipes   bool           `json:"wipes"`
	Blocked string         `json:"blocked,omitempty"`
}

type SyncStatus struct {
	ID        string   `json:"id,omitempty"`
	State     string   `json:"state"`
	Target    string   `json:"target,omitempty"`
	Completed int      `json:"completed"`
	Total     int      `json:"total"`
	Failed    []string `json:"failed,omitempty"`
	Current   string   `json:"current,omitempty"`
	Code      string   `json:"code,omitempty"`
}

type syncRun struct {
	status   SyncStatus
	plan     SyncPlan
	dir      string
	client   string
	touched  time.Time
	inFlight bool
	stop     context.CancelFunc
	part     *os.File // A large upload in progress. Only the request in flight, or finishLocked, uses it.
	partKey  string
}

func (run *syncRun) dropPart() {
	if run.part != nil {
		run.part.Close()
		os.Remove(run.part.Name())
		run.part = nil
	}
}

type syncAPIError struct {
	status    int
	code      string
	retryable bool
}

func (e *syncAPIError) Error() string { return e.code }

func syncErr(status int, code string, retryable bool) error {
	return &syncAPIError{status, code, retryable}
}

func writeSyncError(w http.ResponseWriter, err error) {
	var failure *syncAPIError
	if errors.As(err, &failure) {
		writeJSON(w, failure.status, map[string]any{"code": failure.code, "retryable": failure.retryable})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "sync_io", "retryable": true})
}

func NewSyncService(settings *SettingsStore, dataDir string) (*SyncService, error) {
	drive, err := newSyncDrive(dataDir)
	if err != nil {
		return nil, err
	}
	return &SyncService{settings: settings, drive: drive, hashes: make(map[string]string)}, nil
}

func (s *SyncService) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sync/targets", s.handleTargets)
	mux.HandleFunc("GET /api/sync/sizes", s.handleSizes)
	mux.HandleFunc("POST /api/sync/plan", s.handlePlan)
	mux.HandleFunc("POST /api/sync/run", s.handleStart)
	mux.HandleFunc("GET /api/sync/status", s.handleStatus)
	mux.HandleFunc("POST /api/sync/progress", s.handleProgress)
	mux.HandleFunc("POST /api/sync/stop", s.handleStop)
	mux.HandleFunc("POST /api/sync/finish", s.handleFinish)
	mux.HandleFunc("GET /api/sync/file", s.handleFile)
	mux.HandleFunc("PUT /api/sync/file", s.handleReceive)
	mux.HandleFunc("DELETE /api/sync/file", s.handleTrash)
	mux.HandleFunc("PATCH /api/sync/file", s.handleMove)
	mux.HandleFunc("GET /api/google/account", s.handleDriveAccount)
	mux.HandleFunc("GET /api/google/login", s.handleDriveLogin)
	mux.HandleFunc("GET /api/google/callback", s.handleDriveCallback)
	mux.HandleFunc("POST /api/google/logout", s.handleDriveLogout)
}

func validSyncFile(name string) bool {
	return validMusicPath(name) && !strings.ContainsAny(name, "\\\x00")
}

func syncFileType(name string) string {
	// Sync is for music. A drive may also hold dash cam or phone videos.
	ext := strings.ToLower(filepath.Ext(name))
	if strings.HasPrefix(audioTypes[ext], "audio/") {
		return strings.TrimPrefix(ext, ".")
	}
	return ""
}

func (s *SyncService) inventory(directory string) ([]SyncVersion, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, syncErr(404, "music_folder_missing", false)
	}
	defer root.Close()
	// A folder that cannot be read must not look like deleted tracks.
	entries, partial, err := musicFiles(root)
	if err != nil || partial != nil {
		return nil, syncErr(403, "music_folder_unreadable", false)
	}
	metadata := make(map[string]SyncVersion, len(entries))
	if s.tracks != nil {
		tracks, err := s.tracks(directory)
		if err != nil {
			return nil, err
		}
		for _, track := range tracks {
			metadata[track.File] = track
		}
	}
	result := make([]SyncVersion, 0, len(entries))
	for _, entry := range entries {
		filename := entry.name
		format := syncFileType(filename)
		if !validSyncFile(filename) || format == "" {
			continue
		}
		info, err := entry.entry.Info()
		if err != nil {
			return nil, err
		}
		if info.Size() <= 0 || info.Size() > syncMaxFile {
			continue
		}
		version := metadata[filename]
		if version.Title == "" {
			version.Title = strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
		}
		version.File, version.Type, version.Bytes = filename, format, info.Size()
		version.Stamp = info.ModTime().UTC().Format(time.RFC3339Nano)
		cacheKey := filepath.Join(directory, filename) + "\x00" + version.Stamp + ":" + strconv.FormatInt(version.Bytes, 10)
		s.cacheMu.Lock()
		version.Digest = s.hashes[cacheKey]
		s.cacheMu.Unlock()
		if version.Digest == "" {
			file, err := root.Open(filename)
			if err != nil {
				return nil, err
			}
			digest := sha256.New()
			length, err := io.Copy(digest, file)
			closeErr := file.Close()
			if err != nil || closeErr != nil || length != version.Bytes {
				return nil, syncErr(409, "sync_changed", true)
			}
			version.Digest = hex.EncodeToString(digest.Sum(nil))
			s.cacheMu.Lock()
			if len(s.hashes) > 20000 {
				clear(s.hashes)
			}
			s.hashes[cacheKey] = version.Digest
			s.cacheMu.Unlock()
		}
		result = append(result, version)
	}
	if s.remember != nil {
		if err := s.remember(directory, result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func validatePeer(items []SyncVersion) error {
	if len(items) > 10000 {
		return syncErr(400, "sync_inventory_too_large", false)
	}
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if !validSyncFile(item.File) || syncFileType(item.File) != item.Type ||
			len(item.Title) > 4096 || len(item.Artist) > 4096 || len(item.Stamp) > 96 ||
			len(item.VideoID) > 32 || len(item.ID) > 200 || len(item.Quality) > 64 ||
			item.Bytes <= 0 || item.Bytes > syncMaxFile || item.Kbps < 0 || item.Kbps > 1000000 ||
			math.IsNaN(item.Seconds) || item.Seconds < 0 || item.Seconds > 3600*1000 {
			return syncErr(400, "sync_inventory_invalid", false)
		}
		if item.Digest != "" {
			if decoded, err := hex.DecodeString(item.Digest); err != nil || len(decoded) != sha256.Size {
				return syncErr(400, "sync_inventory_invalid", false)
			}
		}
		key := item.File
		if item.ID != "" {
			key = item.ID
		}
		if _, duplicate := seen[key]; duplicate {
			return syncErr(400, "sync_inventory_invalid", false)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func (s *SyncService) plan(ctx context.Context, request syncInventory) (SyncPlan, string, error) {
	if !validSyncOptions(request.Options) {
		return SyncPlan{}, "", syncErr(400, "sync_options_invalid", false)
	}
	dir := s.settings.Get().OutputDir
	if dir == "" {
		return SyncPlan{}, "", syncErr(404, "music_folder_missing", false)
	}
	right, remote, label := request.Right, SyncCapacity{}, request.Peer
	switch request.Target {
	case "usb":
		if !request.Available || label == "" || len(label) > 255 {
			return SyncPlan{}, "", syncErr(400, "usb_unavailable", false)
		}
	case "drive":
		var err error
		right, remote, label, err = s.drive.inventory(ctx)
		if err != nil {
			return SyncPlan{}, "", err
		}
	default:
		return SyncPlan{}, "", syncErr(400, "sync_target_invalid", false)
	}
	if err := validatePeer(right); err != nil {
		return SyncPlan{}, "", err
	}
	request.Options.SafeNames = request.Target == "usb"
	sort.Slice(right, func(i, j int) bool {
		if right[i].File == right[j].File {
			return right[i].ID < right[j].ID
		}
		return right[i].File < right[j].File
	})
	left, err := s.inventory(dir)
	if err != nil {
		return SyncPlan{}, "", err
	}
	plan := SyncPlan{
		Target: request.Target, Label: label, Local: syncDiskCapacity(dir), Remote: remote,
		Items: BuildSyncPlan(left, right, request.Options), Deletes: []string{},
	}

	countLeft, countRight := 0, 0
	var largestLeft, largestRight int64
	for _, item := range plan.Items {
		switch item.Action {
		case "deleteLeft":
			plan.Deletes = append(plan.Deletes, item.Left.Title)
			countLeft++
		case "deleteRight":
			plan.Deletes = append(plan.Deletes, item.Right.Title)
			countRight++
			plan.Remote.Delta -= item.Right.Bytes
		case "toRight", "both", "keepOnRight":
			plan.Remote.Require += item.Left.Bytes
			plan.Remote.Delta += item.Left.Bytes
			largestRight = max(largestRight, item.Left.Bytes)
			if item.Action == "toRight" && item.Right != nil && request.Target == "drive" {
				plan.Remote.Delta -= item.Right.Bytes
			}
		}
		if item.Action == "moveRight" && request.Target == "usb" {
			// The browser copies the track before it removes the original.
			largestRight = max(largestRight, item.Right.Bytes)
		}
		if item.Action == "toLeft" || item.Action == "both" || item.Action == "keepOnLeft" {
			plan.Local.Require += item.Right.Bytes
			plan.Local.Delta += item.Right.Bytes
			largestLeft = max(largestLeft, item.Right.Bytes)
		}
	}
	// Existing versions moved to trash still consume disk space. Include
	// staged bytes and the largest in-progress copy conservatively.
	plan.Local.Require += largestLeft
	plan.Remote.Require += largestRight
	plan.Wipes = countLeft > 0 && countLeft >= len(left) || countRight > 0 && countRight >= len(right)
	switch {
	case len(plan.Deletes) > 0 && (len(left) == 0 || len(right) == 0):
		plan.Blocked = "sync_empty_delete"
	case plan.Local.Known && plan.Local.Require > plan.Local.Free:
		plan.Blocked = "sync_local_space"
	case plan.Remote.Known && plan.Remote.Require > plan.Remote.Free:
		plan.Blocked = "sync_remote_space"
	}
	state, err := json.Marshal([]any{dir, plan.Target, label, plan.Items, plan.Blocked})
	if err != nil {
		return SyncPlan{}, "", err
	}
	plan.ID = fmt.Sprintf("%x", sha256.Sum256(state))
	return plan, dir, nil
}

func decodeSyncJSON(w http.ResponseWriter, r *http.Request, value any, limit int64) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		writeSyncError(w, syncErr(400, "sync_request_invalid", false))
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeSyncError(w, syncErr(400, "sync_request_invalid", false))
		return false
	}
	return true
}

func (s *SyncService) handleTargets(w http.ResponseWriter, r *http.Request) {
	cfg := s.settings.Get()
	status := s.drive.status()
	label := cfg.OutputDir
	if s.DisplayPath != nil {
		label = s.DisplayPath(label)
	}
	writeJSON(w, 200, map[string]any{
		"localPath": cfg.OutputDir, "localDisplayPath": label, "local": syncDiskCapacity(cfg.OutputDir),
		"driveConfigured": status.Configured, "driveConnected": status.Connected,
		"driveExpired": status.Expired,
	})
}

// handleSizes lists the sizes of library files, now and in earlier syncs. A USB file
// of any other size cannot equal one of them, so the browser need not read it.
func (s *SyncService) handleSizes(w http.ResponseWriter, r *http.Request) {
	files, err := s.inventory(s.settings.Get().OutputDir)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	sizes := []int64{}
	for _, file := range files {
		sizes = append(sizes, file.Bytes)
		for _, known := range file.Known {
			sizes = append(sizes, known.Bytes)
		}
	}
	slices.Sort(sizes)
	writeJSON(w, 200, slices.Compact(sizes))
}

func (s *SyncService) handleDriveAccount(w http.ResponseWriter, r *http.Request) {
	account, err := s.drive.account(r.Context())
	if err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, 200, account)
}

func (s *SyncService) handlePlan(w http.ResponseWriter, r *http.Request) {
	var request syncInventory
	if !decodeSyncJSON(w, r, &request, 12<<20) {
		return
	}
	plan, _, err := s.plan(r.Context(), request)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, 200, plan)
}

func (s *SyncService) activeLocked() *syncRun {
	if s.active != nil && s.active.status.Target == "usb" && !s.active.inFlight && time.Since(s.active.touched) > 2*time.Minute {
		s.active.status.State = "stopped"
		s.last = s.active.status
		s.active = nil
	}
	return s.active
}

// UseCatalog connects sync to the library: song details for comparing versions,
// and moves, deletions and replacements that keep likes and covers.
func (s *SyncService) UseCatalog(catalog *Catalog, history *HistoryStore) {
	s.move, s.trash, s.retire, s.record = catalog.MoveFile, catalog.TrashFile, catalog.Retire, catalog.RecordSync
	s.remember = catalog.Remember
	s.tracks = func(dir string) ([]SyncVersion, error) {
		songs, err := catalog.Songs(dir, history.GetAll())
		if err != nil {
			return nil, err
		}
		known := catalog.Known(dir)
		versions := make([]SyncVersion, 0, len(songs))
		for _, song := range songs {
			for _, version := range append([]SongVersion{song.Current}, song.Older...) {
				versions = append(versions, SyncVersion{File: version.File, ID: song.ID, VideoID: song.VideoID, Title: song.Title,
					Artist: song.Artist, Seconds: float64(song.Seconds), Quality: version.Quality, Kbps: version.Kbps, Known: known[song.ID]})
			}
		}
		return versions, nil
	}
}

func (s *SyncService) handleStart(w http.ResponseWriter, r *http.Request) {
	var request syncInventory
	if !decodeSyncJSON(w, r, &request, 12<<20) {
		return
	}
	s.mu.Lock()
	moved := s.moved
	s.mu.Unlock()
	plan, dir, err := s.plan(r.Context(), request)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	if plan.ID != request.PlanID {
		writeJSON(w, http.StatusConflict, map[string]any{"code": "sync_plan_changed", "plan": plan, "retryable": true})
		return
	}
	if plan.Blocked != "" {
		writeSyncError(w, syncErr(409, plan.Blocked, false))
		return
	}
	if len(plan.Deletes) != 0 && (!request.Approve || request.Automatic) {
		writeSyncError(w, syncErr(409, "sync_confirmation_required", false))
		return
	}
	total := 0
	for _, row := range plan.Items {
		if row.Action != "skip" {
			total++
		}
		if request.Automatic && (row.Action == "toRight" && row.Right != nil || row.Action == "toLeft" && row.Left != nil) {
			writeSyncError(w, syncErr(409, "sync_confirmation_required", false))
			return
		}
	}
	if total == 0 {
		writeSyncError(w, syncErr(409, "sync_no_changes", false))
		return
	}

	s.mu.Lock()
	if s.settings.Get().OutputDir != dir || s.moved != moved {
		s.mu.Unlock()
		writeSyncError(w, syncErr(409, "sync_changed", true))
		return
	}
	if s.activeLocked() != nil {
		s.mu.Unlock()
		writeSyncError(w, syncErr(409, "sync_running", true))
		return
	}
	id := randomSyncID()
	client := randomSyncID()
	state := SyncStatus{ID: id, State: "running", Target: plan.Target, Total: total}
	ctx, stop := context.WithCancel(context.Background())
	run := &syncRun{status: state, plan: plan, dir: dir, client: client, touched: time.Now(), stop: stop}
	s.active = run
	s.mu.Unlock()
	if request.Target == "drive" {
		go s.runDrive(ctx, run)
		client = ""
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": state, "client": client})
}

func randomSyncID() string {
	value := make([]byte, 16)
	_, _ = rand.Read(value) // crypto/rand guarantees filling the buffer or terminates the process.
	return hex.EncodeToString(value)
}

func (s *SyncService) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	active := s.activeLocked()
	state := s.last
	if active != nil {
		state = active.status
	}
	if state.State == "" {
		state.State = "idle"
	}
	writeJSON(w, 200, state)
}

type syncProgress struct {
	Completed int      `json:"completed"`
	Failed    []string `json:"failed,omitempty"`
	Current   string   `json:"current,omitempty"`
	State     string   `json:"state,omitempty"`
}

func (s *SyncService) browserRunLocked(r *http.Request) *syncRun {
	active := s.activeLocked()
	if active != nil && active.status.Target == "usb" && active.status.ID == r.URL.Query().Get("run") &&
		active.client == r.Header.Get("X-Ytu-Sync") {
		active.touched = time.Now()
		return active
	}
	return nil
}

func (s *SyncService) handleProgress(w http.ResponseWriter, r *http.Request) {
	var progress syncProgress
	if !decodeSyncJSON(w, r, &progress, 2<<20) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.browserRunLocked(r)
	if run == nil || progress.Completed < run.status.Completed || progress.Completed > run.status.Total ||
		len(progress.Failed) > progress.Completed || len(progress.Current) > 4096 {
		writeSyncError(w, syncErr(409, "sync_session_invalid", false))
		return
	}
	run.status.Completed = progress.Completed
	run.status.Current = progress.Current
	run.status.Failed = progress.Failed
	writeJSON(w, 200, run.status)
}

func (s *SyncService) handleStop(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.activeLocked()
	if run == nil || run.status.ID != r.URL.Query().Get("run") {
		writeSyncError(w, syncErr(409, "sync_session_invalid", false))
		return
	}
	if run.status.Target == "usb" {
		if s.browserRunLocked(r) == nil {
			writeSyncError(w, syncErr(409, "sync_session_invalid", false))
			return
		}
		s.finishLocked(run, "stopped")
	} else {
		run.stop()
	}
	writeJSON(w, 200, run.status)
}

func (s *SyncService) finishLocked(run *syncRun, state string) {
	run.stop()
	if !run.inFlight {
		run.dropPart()
	}
	run.status.State = state
	run.status.Current = ""
	s.last = run.status
	if s.active == run {
		s.active = nil
	}
}

func (s *SyncService) handleFinish(w http.ResponseWriter, r *http.Request) {
	var progress syncProgress
	if !decodeSyncJSON(w, r, &progress, 2<<20) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.browserRunLocked(r)
	if run == nil || run.inFlight || progress.Completed < run.status.Completed || progress.Completed > run.status.Total ||
		len(progress.Failed) > progress.Completed || progress.State != "done" && progress.State != "stopped" {
		writeSyncError(w, syncErr(409, "sync_session_invalid", false))
		return
	}
	run.status.Completed, run.status.Failed = progress.Completed, progress.Failed
	s.finishLocked(run, progress.State)
	writeJSON(w, 200, run.status)
}

func findSyncRow(plan SyncPlan, key string) *SyncPlanItem {
	for i := range plan.Items {
		if plan.Items[i].Key == key {
			return &plan.Items[i]
		}
	}
	return nil
}

func (s *SyncService) beginFile(r *http.Request) (*syncRun, *SyncPlanItem, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.browserRunLocked(r)
	if run == nil || run.inFlight {
		return nil, nil, nil, syncErr(409, "sync_session_invalid", false)
	}
	row := findSyncRow(run.plan, r.URL.Query().Get("key"))
	if row == nil {
		return nil, nil, nil, syncErr(404, "sync_item_missing", false)
	}
	run.inFlight = true
	release := func() {
		s.mu.Lock()
		run.inFlight = false
		run.touched = time.Now()
		if s.active != run {
			run.dropPart()
		}
		s.mu.Unlock()
	}
	return run, row, release, nil
}

func (s *SyncService) handleFile(w http.ResponseWriter, r *http.Request) {
	run, row, release, err := s.beginFile(r)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	defer release()
	if row.Left == nil || row.Action != "toRight" && row.Action != "both" && row.Action != "keepOnRight" {
		writeSyncError(w, syncErr(400, "sync_item_invalid", false))
		return
	}
	file, err := openSyncSource(run.dir, *row.Left)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filepath.Base(row.Left.File), time.Time{}, file)
}

func (s *SyncService) handleReceive(w http.ResponseWriter, r *http.Request) {
	run, row, release, err := s.beginFile(r)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	defer release()
	if row.Right == nil || row.Action != "toLeft" && row.Action != "both" && row.Action != "keepOnLeft" {
		writeSyncError(w, syncErr(400, "sync_item_invalid", false))
		return
	}
	source := io.Reader(r.Body)
	if r.URL.Query().Has("offset") {
		whole, err := run.receivePart(r, *row)
		if err != nil {
			run.dropPart()
			writeSyncError(w, err)
			return
		}
		if !whole {
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		defer run.dropPart()
		source = run.part
	}
	if err := s.receive(r.Context(), run.dir, *row, source); err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// receivePart adds one part of a large file, because proxies limit the size of a
// request (Cloudflare: 100 MB). It reports whether the file is whole and ready to read.
func (run *syncRun) receivePart(r *http.Request, row SyncPlanItem) (bool, error) {
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil {
		return false, syncErr(400, "sync_request_invalid", false)
	}
	if offset == 0 {
		run.dropPart()
		if run.part, err = os.CreateTemp(run.dir, ".ytu-sync-*"); err != nil {
			run.part = nil
			return false, err
		}
		run.partKey = row.Key
	}
	if run.part == nil || run.partKey != row.Key {
		return false, syncErr(409, "sync_copy_invalid", true)
	}
	if size, err := run.part.Seek(0, io.SeekEnd); err != nil || size != offset {
		return false, syncErr(409, "sync_copy_invalid", true)
	}
	n, err := io.Copy(run.part, io.LimitReader(r.Body, row.Right.Bytes-offset+1))
	if err != nil {
		return false, err
	}
	if offset+n > row.Right.Bytes {
		return false, syncErr(409, "sync_copy_invalid", true)
	}
	if offset+n < row.Right.Bytes {
		return false, nil
	}
	_, err = run.part.Seek(0, io.SeekStart)
	return true, err
}

func (s *SyncService) handleTrash(w http.ResponseWriter, r *http.Request) {
	run, row, release, err := s.beginFile(r)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	defer release()
	if row.Left == nil || row.Action != "deleteLeft" {
		writeSyncError(w, syncErr(400, "sync_item_invalid", false))
		return
	}
	for _, item := range run.plan.Items {
		switch item.Action {
		case "skip", "deleteLeft", "deleteRight":
			continue
		default:
			// Browser reports copy failures and phase completion separately.
			if run.status.Completed < copyOperations(run.plan) || len(run.status.Failed) > 0 {
				writeSyncError(w, syncErr(409, "sync_copies_incomplete", false))
				return
			}
		}
	}
	if err := s.deleteLocal(run.dir, *row.Left); err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *SyncService) handleMove(w http.ResponseWriter, r *http.Request) {
	run, row, release, err := s.beginFile(r)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	defer release()
	if row.Action != "moveLeft" {
		writeSyncError(w, syncErr(400, "sync_item_invalid", false))
		return
	}
	if err := s.moveLocal(run.dir, *row.Left, row.LeftTo); err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func copyOperations(plan SyncPlan) int {
	total := 0
	for _, item := range plan.Items {
		if item.Action != "skip" && item.Action != "deleteLeft" && item.Action != "deleteRight" {
			total++
		}
	}
	return total
}
