package internal

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func requireHandlerResponse(t *testing.T, handler http.HandlerFunc, method, path, body string, status int, contains string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	if rec.Code != status || !strings.Contains(rec.Body.String(), contains) {
		t.Fatalf("%s %s = %d %s, want %d containing %q", method, path, rec.Code, rec.Body, status, contains)
	}
	return rec
}

func TestDownloadHandlersRejectInvalidInputsAndUnavailableServices(t *testing.T) {
	fixtureDownloader(t)
	s, _, music := testDownloadServer(t)
	for _, endpoint := range []struct {
		path    string
		handler http.HandlerFunc
		code    string
	}{
		{"/api/info", s.HandleInfo, "invalid_link"},
		{"/api/playlist", s.HandlePlaylist, "invalid_link"},
		{"/api/download", s.HandleDownload, "invalid_request"},
	} {
		requireHandlerResponse(t, endpoint.handler, "POST", endpoint.path, `{"url":`, 400, endpoint.code)
	}
	requireHandlerResponse(t, s.HandlePlaylist, "POST", "/api/playlist", `{"url":"invalid"}`, 400, "invalid_link")
	requireHandlerResponse(t, s.HandleDownload, "POST", "/api/download", `{"url":"invalid"}`, 400, "invalid_link")
	requireHandlerResponse(t, s.HandleDownload, "POST", "/api/download",
		`{"url":"https://www.youtube.com/playlist?list=PLabc"}`, 400, "Choose a video")
	requireHandlerResponse(t, s.HandleCancelJob, "DELETE", "/api/jobs/", "", 400, "id required")
	requireHandlerResponse(t, s.HandleDeleteHistory, "DELETE", "/api/history/a/b", "", 400, "id required")
	requireHandlerResponse(t, s.HandleWebSocket, "GET", "/ws/", "", 400, "jobId required")
	requireHandlerResponse(t, s.HandleWebSocket, "GET", "/ws/job", "", 400, "Bad Request")
	if s.videoExists("") {
		t.Fatal("empty video ID resolved to existing track")
	}
	for _, c := range []struct {
		code   string
		status int
	}{
		{"network", 503}, {"conflict", 409}, {"disk_full", 507},
	} {
		rec := httptest.NewRecorder()
		writeDownloadError(rec, &DownloadError{Code: c.code, Message: "public", Retryable: true, cause: errors.New("internal")})
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), `"retryable":true`) ||
			strings.Contains(rec.Body.String(), "internal") {
			t.Fatalf("%s = %d %s", c.code, rec.Code, rec.Body)
		}
	}

	t.Setenv("YTU_STUB_FAILURE", "network")
	requireHandlerResponse(t, s.HandlePlaylist, "POST", "/api/playlist",
		`{"url":"`+fixtureVideoURL+`&list=PLabc"}`, 503, "network")
	bin := os.Getenv("PATH")
	if err := os.Remove(filepath.Join(bin, "ffmpeg")); err != nil {
		t.Fatal(err)
	}
	input := `{"url":"` + fixtureVideoURL + `"}`
	requireHandlerResponse(t, s.HandleDownload, "POST", "/api/download", input, 503, "missing_ffmpeg")
	t.Setenv("PATH", t.TempDir())
	requireHandlerResponse(t, s.HandleDownload, "POST", "/api/download", input, 503, "missing_ytdlp")

	if err := s.Settings.Patch(SettingsPatch{OutputDir: filepath.Join(music, "gone")}); err != nil {
		t.Fatal(err)
	}
	requireHandlerResponse(t, s.HandleDownload, "POST", "/api/download", input, 503, "folder_missing")
	requireHandlerResponse(t, s.HandleRetryJob, "POST", "/api/jobs/job/retry", "", 503, "folder_missing")
}

func TestDownloadHandlerPresetsDuplicatesAndQueuePersistence(t *testing.T) {
	fixtureDownloader(t)
	s, state, music := testDownloadServer(t)
	settings, err := NewSettingsStore(state, Settings{OutputDir: music})
	if err != nil {
		t.Fatal(err)
	}
	s.Settings = settings
	s.Worker.Close()
	request := `{"url":"` + fixtureVideoURL + `"}`
	requireHandlerResponse(t, s.HandleDownload, "POST", "/api/download", request, 201, `"quality":"128k"`)
	requireHandlerResponse(t, s.HandleDownload, "POST", "/api/download", request, 409, "duplicate")
	job := &Job{URL: "https://youtu.be/lmnopqrstuv", Format: "webm"}
	s.Worker.Close()
	s.Queue.path = filepath.Join(state, "missing", "jobs.json")
	if err := s.EnqueueDownload(job); err == nil || s.Queue.GetByID(job.ID) != nil || job.Quality != "best" {
		t.Fatalf("failed enqueue left an inconsistent state: %v, %+v", err, job)
	}
	old := time.Unix(1000, 0)
	for _, id := range []string{"first", "last"} {
		if err := s.History.Append(HistoryEntry{ID: id, CreatedAt: old, CompletedAt: old, Status: StatusDone}); err != nil {
			t.Fatal(err)
		}
	}
	rec := requireHandlerResponse(t, s.HandleGetHistory, "GET", "/api/history", "", 200, "last")
	var history []HistoryEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &history); err != nil || len(history) != 3 || history[1].ID != "last" || history[2].ID != "first" {
		t.Fatalf("history sort = %s (%v)", rec.Body, err)
	}
	s.History.path = filepath.Join(state, "missing", "history.json")
	requireHandlerResponse(t, s.HandleDeleteHistory, "DELETE", "/api/history/first", "", 500, "could not clear")
	requireHandlerResponse(t, s.HandleClearHistory, "DELETE", "/api/history", "", 500, "could not clear")
}

func TestSettingsHandlerReportsInvalidOrFailedUpdates(t *testing.T) {
	s, state, _ := testDownloadServer(t)
	logPath := filepath.Join(state, "logs")
	if err := s.Settings.Patch(SettingsPatch{LogDir: logPath}); err != nil {
		t.Fatal(err)
	}
	var err error
	s.LogManager, err = NewLogManager(logPath, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.LogManager.Close() })

	requireHandlerResponse(t, s.HandleUpdateSettings, "PATCH", "/api/settings", `{`, 400, "invalid request")
	requireHandlerResponse(t, s.HandleUpdateSettings, "PATCH", "/api/settings", `{"outputDir":"relative"}`, 400, "invalid folder path")
	requireHandlerResponse(t, s.HandleUpdateSettings, "PATCH", "/api/settings", `{"language":"invalid"}`, 500, "unsupported language")
	requireHandlerResponse(t, s.HandleUpdateSettings, "PATCH", "/api/settings", `{"logRetentionDays":2}`, 200, `"logRetentionDays":2`)
	if s.LogManager.RetentionDays() != 2 {
		t.Fatal("successful settings response did not update logger")
	}
	broken := filepath.Join(state, "not-a-directory")
	testSongFile(t, state, "not-a-directory", "fixture")
	if err := s.Settings.Patch(SettingsPatch{LogDir: broken}); err != nil {
		t.Fatal(err)
	}
	requireHandlerResponse(t, s.HandleUpdateSettings, "PATCH", "/api/settings", `{"logRetentionDays":3}`, 200, `"logRetentionDays":3`)
	if s.LogManager.RetentionDays() != 2 {
		t.Fatal("failed switch replaced the active logger")
	}
}

func TestNativeFolderPickerHTTPUsesStubCommand(t *testing.T) {
	var browser string
	switch runtime.GOOS {
	case "darwin":
		browser = "osascript"
	case "linux":
		browser = "zenity"
	default:
		t.Skip("folder picker stub uses POSIX")
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	s := &Server{}
	requireHandlerResponse(t, s.HandlePickDir, "GET", "/api/pick-dir", "", 500, "error")
	output := filepath.Join(bin, browser)
	if err := os.WriteFile(output, []byte("#!/bin/sh\nprintf '/picked folder\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	requireHandlerResponse(t, s.HandlePickDir, "GET", "/api/pick-dir", "", 200, `"path":"/picked folder"`)
}
