package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const fixtureVideoURL = "https://www.youtube.com/watch?v=abcdefghijk"

func TestYouTubeURLValidation(t *testing.T) {
	cases := []struct{ raw, video, playlist string }{
		{fixtureVideoURL, "abcdefghijk", ""},
		{"http://youtu.be/abcdefghijk?si=ignored&list=PLtwo", "abcdefghijk", "PLtwo"},
		{"music.youtube.com/watch?v=abcdefghijk&list=PLone", "abcdefghijk", "PLone"},
		{"https://m.youtube.com/shorts/abcdefghijk", "abcdefghijk", ""},
		{"https://www.youtube.com/live/abcdefghijk?feature=share", "abcdefghijk", ""},
		{"https://youtube.com/embed/abcdefghijk", "abcdefghijk", ""},
		{" https://www.youtube.com/playlist?list=PLabc ", "", "PLabc"},
	}
	for _, tc := range cases {
		link, err := ParseYouTubeURL(tc.raw)
		if err != nil || link.VideoID != tc.video || link.PlaylistID != tc.playlist {
			t.Errorf("ParseYouTubeURL(%q)=%+v, %v", tc.raw, link, err)
		}
		if tc.video != "" && link.VideoURL() != fixtureVideoURL {
			t.Errorf("expected canonical URL, got %s", link.VideoURL())
		}
		if tc.playlist != "" && !strings.HasSuffix(link.PlaylistURL(), "list="+tc.playlist) {
			t.Errorf("expected canonical playlist URL, got %s", link.PlaylistURL())
		}
	}
	for _, raw := range []string{
		"", strings.Repeat("x", 4097), "https://bad.invalid/watch?v=abcdefghijk",
		"https://www.youtube.com.evil.invalid/watch?v=abcdefghijk", "--exec some-argument",
		"ftp://youtube.com/watch?v=abcdefghijk", "https://example@youtube.com/watch?v=abcdefghijk",
		"https://youtube.com:9999/watch?v=abcdefghijk", "https://youtube.com/watch?v=short",
		"https://youtube.com/watch?v=abcdefghijk&list=%ZZ", "https://youtu.be/", "https://youtu.be/abcdefghijk/foo",
		"https://youtube.com/playlist", "https://youtube.com/channel/abcdefghijk", "https://youtube.com/watch",
	} {
		if _, err := ParseYouTubeURL(raw); err == nil || structuredDownloadError(err).Code != "invalid_link" {
			t.Errorf("accepted invalid URL %q", raw)
		}
	}
}

func TestDownloadErrorClassification(t *testing.T) {
	ctx := context.Background()
	rows := []struct {
		message, code string
		retryable     bool
	}{
		{"No space left on device", "disk_full", true},
		{"Private video", "private", false},
		{"WARNING: x\nERROR: [youtube] abc: Join this channel to get access to members-only content", "members_only", false},
		{"Video unavailable: removed by the uploader", "removed", false},
		{"Sign in to confirm your age", "age_restricted", false},
		{"not available in your country", "region_blocked", false},
		{"This live event will begin in a few moments", "live", false},
		{"ffmpeg not found. Please install", "missing_ffmpeg", false},
		{"HTTP error 429", "network", true},
		{"Unsupported URL", "invalid_link", false},
		{"opaque diagnostics", "unknown", false},
	}
	for _, row := range rows {
		err := classifyDownloadError(ctx, errors.New("exit"), row.message)
		failure := structuredDownloadError(err)
		if failure.Code != row.code || failure.Retryable != row.retryable || strings.Contains(failure.Message, "opaque") ||
			failure.Unwrap() == nil || failure.Detail == "" || strings.Contains(failure.Detail, "WARNING") {
			t.Errorf("classification for %q = %+v", row.message, failure)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	timedOut, clear := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer clear()
	for _, row := range []struct {
		ctx  context.Context
		err  error
		code string
	}{
		{cancelled, errors.New("closed"), "canceled"},
		{timedOut, errors.New("closed"), "network"},
		{ctx, exec.ErrNotFound, "missing_ytdlp"},
	} {
		if code := structuredDownloadError(classifyDownloadError(row.ctx, row.err, "")).Code; code != row.code {
			t.Errorf("expected %s, got %s", row.code, code)
		}
	}
	if err := structuredDownloadError(errors.New("internal")); err.Code != "unknown" {
		t.Fatalf("unexpected fallback: %+v", err)
	}
}

func fixtureDownloader(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("shell downloader fixture needs POSIX")
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `#!/bin/sh
read_info=
listed=
target=
expects_file=
for arg do
    if [ "$expects_file" = yes ]; then
        target="$arg"
        expects_file=
    fi
    case "$arg" in
        --dump-json) read_info=yes ;;
        --flat-playlist) listed=yes ;;
        -o) expects_file=yes ;;
    esac
done
if [ "$YTU_STUB_FAILURE" = network ]; then
    echo "ERROR: connection timed out" >&2
    exit 1
fi
if [ "$listed" = yes ]; then
    echo '{"id":"abcdefghijk","title":"Synthetic playlist item","duration":12.5,"thumbnails":[{"url":"https://i.ytimg.com/one.jpg"}]}'
    echo '{"id":"lmnopqrstuv","title":"[Private video]","availability":"private"}'
    echo '{"id":"xyzxyzxyzxy","title":"[Deleted video]"}'
    exit 0
fi
if [ "$read_info" = yes ]; then
    case "$YTU_STUB_FAILURE" in
        invalid) echo '{}' ;;
        live) echo '{"id":"abcdefghijk","is_live":true}' ;;
        *) echo '{"id":"abcdefghijk","title":"Synthetic track","uploader":"Fixture","duration":12.5,"abr":128.2}' ;;
    esac
    exit 0
fi
if [ -n "$target" ]; then
    suffix=${target%/*}
    echo '[download] 50.0% of 2.00MiB at 2.00MiB/s ETA 00:01'
    echo '[ExtractAudio] Destination: converting'
    echo 'synthetic media file' > "$suffix/Fixture.mp3"
    echo "__YTU_FILE__$suffix/Fixture.mp3"
fi
`
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(code), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadExtractorUsesCanonicalMetadataAndPlaylist(t *testing.T) {
	fixtureDownloader(t)
	ctx := context.Background()
	meta, err := FetchMetadataContext(ctx, "https://youtu.be/abcdefghijk?si=ignored")
	if err != nil || meta == nil || meta.Channel != "Fixture" || meta.Duration != 12 || meta.SourceKbps != 128 ||
		meta.WebpageURL != fixtureVideoURL {
		t.Fatalf("unexpected metadata: %+v, %v", meta, err)
	}
	items, err := FetchPlaylistContext(ctx, fixtureVideoURL+"&list=PL123")
	if err != nil || len(items) != 3 ||
		items[0].URL != fixtureVideoURL || items[0].Thumb == "" || items[1].ErrorCode != "private" ||
		items[2].ErrorCode != "removed" {
		t.Fatalf("unexpected playlist: %+v, %v", items, err)
	}
	if _, err := FetchPlaylist(fixtureVideoURL); structuredDownloadError(err).Code != "invalid_link" {
		t.Errorf("ordinary link at playlist endpoint: %v", err)
	}
	if _, err := FetchMetadata("https://youtube.com/playlist?list=PL123"); structuredDownloadError(err).Code != "playlist" {
		t.Errorf("playlist-only link at video endpoint: %v", err)
	}
	for _, failure := range []struct{ stub, code string }{{"network", "network"}, {"invalid", "unknown"}, {"live", "live"}} {
		t.Setenv("YTU_STUB_FAILURE", failure.stub)
		if _, err := FetchMetadata(fixtureVideoURL); err == nil || structuredDownloadError(err).Code != failure.code {
			t.Errorf("%s: expected code %s, got %v", failure.stub, failure.code, err)
		}
	}
}

func TestDownloadExtractorProgressAndPresets(t *testing.T) {
	fixtureDownloader(t)
	ctx := context.Background()
	for _, preset := range []struct{ format, quality, token string }{
		{"mp3", "320k", "320K"}, {"mp3", "192k", "192K"}, {"mp3", "128k", "128K"},
		{"mp4", "720p", "height<=720"}, {"mp4", "1080p", "height<=1080"}, {"mp4", "best", "ext=mp4"},
		{"webm", "720p", "height<=720"}, {"webm", "1080p", "height<=1080"}, {"webm", "best", "ext=webm"},
	} {
		job := &Job{Format: preset.format, Quality: preset.quality, URL: fixtureVideoURL}
		args := BuildYtdlpArgs(job, t.TempDir())
		if !strings.Contains(strings.Join(args, " "), preset.token) || args[len(args)-2] != "--" {
			t.Errorf("bad preset %s/%s: %v", preset.format, preset.quality, args)
		}
	}
	if _, _, _, ok := ParseProgress("unrelated line"); ok {
		t.Fatal("unrelated progress accepted")
	}
	job := &Job{Format: "mp3", Quality: "128k", URL: fixtureVideoURL}
	progressed, converting := false, false
	stage := t.TempDir()
	out, err := RunDownload(ctx, job, stage, func(percent float64, speed, eta string) {
		progressed = percent == 50 && speed == "2.00MiB/s" && eta == "00:01"
	}, func() { converting = true }, true)
	if err != nil || out != filepath.Join(stage, "Fixture.mp3") || !progressed || !converting {
		t.Fatalf("output=%q progress=%v converting=%v err=%v", out, progressed, converting, err)
	}
	t.Setenv("YTU_STUB_FAILURE", "network")
	_, err = RunDownload(ctx, job, stage, func(float64, string, string) {}, func() {}, false)
	if err == nil || !structuredDownloadError(err).Retryable {
		t.Fatal("expected retryable extractor failure")
	}
}

func testDownloadServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	base := t.TempDir()
	dir := t.TempDir()
	settings, err := NewSettingsStore(base, Settings{
		OutputDir: dir, MaxConcurrent: 1, DefaultFormat: "mp3", DefaultQuality: "128k",
	})
	if err != nil {
		t.Fatal(err)
	}
	history, err := NewHistoryStore(base)
	if err != nil {
		t.Fatal(err)
	}
	q, err := OpenJobQueue(base)
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub()
	worker := NewWorker(1, q, hub, history, settings)
	t.Cleanup(worker.Close)
	return &Server{Settings: settings, Worker: worker, History: history, Queue: q, Hub: hub}, base, dir
}

func waitForDownload(t *testing.T, match func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !match() {
		if time.Now().After(deadline) {
			t.Fatal("download condition did not occur")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDownloadWorkerDurableRestartAndNoPartialPublication(t *testing.T) {
	fixtureDownloader(t)
	s, base, dir := testDownloadServer(t)
	started := make(chan string, 1)
	s.Worker.run = func(ctx context.Context, _ *Job, stage string, _ func(float64, string, string), _ func(), _ bool) (string, error) {
		if err := os.WriteFile(filepath.Join(stage, "Fixture.mp3.part"), []byte("partial"), 0o600); err != nil {
			return "", err
		}
		started <- stage
		<-ctx.Done()
		return "", ctx.Err()
	}
	job := &Job{URL: fixtureVideoURL, Title: "Fixture"}
	if err := s.EnqueueDownload(job); err != nil {
		t.Fatal(err)
	}
	var stage string
	select {
	case stage = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	if _, err := os.Stat(filepath.Join(dir, "Fixture.mp3")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging file became visible: %v", err)
	}
	if err := s.EnqueueDownload(&Job{URL: "https://youtu.be/abcdefghijk"}); structuredDownloadError(err).Code != "duplicate" {
		t.Fatalf("same video ID should be blocked while active: %v", err)
	}
	s.Worker.Close()
	if _, err := os.Stat(stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted staging directory remains: %v", err)
	}
	q, err := OpenJobQueue(base)
	if err != nil {
		t.Fatal(err)
	}
	recovered := q.GetByID(job.ID)
	if recovered == nil || recovered.Status != StatusPending || recovered.Phase != "queued" {
		t.Fatalf("job not requeued: %+v", recovered)
	}
	worker := NewWorker(1, q, s.Hub, s.History, s.Settings)
	t.Cleanup(worker.Close)
	worker.Resume()
	waitForDownload(t, func() bool {
		return len(s.History.GetAll()) == 1
	})
	saved := s.History.GetAll()[0]
	data, err := os.ReadFile(saved.OutputPath)
	if err != nil || string(data) != "synthetic media file\n" || saved.Phase != "done" ||
		saved.VideoID != "abcdefghijk" || len(q.GetAll()) != 1 {
		t.Fatalf("unexpected saved result: %+v (%q), %v", saved, data, err)
	}
	if !s.History.HasVideo(dir, "abcdefghijk") {
		t.Fatal("stored history should resolve the video by canonical ID")
	}
}

func TestDownloadWorkerRetriesTransientErrorsButNotPermanent(t *testing.T) {
	fixtureDownloader(t)
	s, _, _ := testDownloadServer(t)
	var mu sync.Mutex
	calls := map[string]int{}
	s.Worker.run = func(_ context.Context, job *Job, stage string, progress func(float64, string, string), convert func(), _ bool) (string, error) {
		mu.Lock()
		calls[job.VideoID]++
		count := calls[job.VideoID]
		mu.Unlock()
		if job.VideoID == "lmnopqrstuv" {
			return "", downloadFailure("private", "Private fixture.", false)
		}
		if count < 2 {
			return "", downloadFailure("network", "Transient fixture.", true)
		}
		progress(50, "1 MiB", "00:01")
		convert()
		out := filepath.Join(stage, "fixture.mp3")
		return out, os.WriteFile(out, []byte("synthetic"), 0o600)
	}
	ok := &Job{URL: fixtureVideoURL}
	private := &Job{URL: "https://www.youtube.com/watch?v=lmnopqrstuv"}
	for _, job := range []*Job{ok, private} {
		if err := s.EnqueueDownload(job); err != nil {
			t.Fatal(err)
		}
	}
	waitForDownload(t, func() bool {
		private.mu.Lock()
		defer private.mu.Unlock()
		return private.Status == StatusError
	})
	mu.Lock()
	defer mu.Unlock()
	if calls[ok.VideoID] != 2 || calls[private.VideoID] != 1 || s.Queue.Retry(private.ID) != nil {
		t.Fatalf("incorrect retries: %+v", calls)
	}
}

func TestDownloadQueueRetainsActiveRowsAndReopensPending(t *testing.T) {
	s, base, _ := testDownloadServer(t)
	q := s.Queue
	if err := q.Enqueue(&Job{ID: "pending", VideoID: "pending-video", Status: StatusPending}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(&Job{ID: "active", VideoID: "active-video", Status: StatusRunning, Progress: 25}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(&Job{ID: "done", VideoID: "done-video", Status: StatusDone}); err != nil {
		t.Fatal(err)
	}
	if err := q.ClearFinished(""); err != nil {
		t.Fatal(err)
	}
	if q.GetByID("done") != nil || q.GetByID("active") == nil || q.GetByID("pending") == nil {
		t.Fatal("clear did not preserve active jobs")
	}
	reopened, err := OpenJobQueue(base)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.GetByID("active"); got.Status != StatusPending || got.Progress != 0 {
		t.Fatalf("expected job to restart from pending: %+v", got)
	}
	if !reopened.Cancel("pending") {
		t.Fatal("could not cancel pending job")
	}
	if got := reopened.Retry("pending"); got == nil || got.Phase != "queued" {
		t.Fatalf("could not retry canceled job: %+v", got)
	}
}

func TestDownloadAndHistoryHandlersReportRealJobStates(t *testing.T) {
	fixtureDownloader(t)
	s, _, dir := testDownloadServer(t)
	s.Worker.run = func(ctx context.Context, _ *Job, _ string, _ func(float64, string, string), _ func(), _ bool) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	call := func(handler http.HandlerFunc, method, url, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, url, strings.NewReader(body)))
		return rec
	}
	if res := call(s.HandleInfo, "POST", "/api/info", `{"url":"https://example.invalid/video"}`); res.Code != 400 ||
		!strings.Contains(res.Body.String(), "invalid_link") {
		t.Fatalf("unexpected invalid link response: %d %s", res.Code, res.Body)
	}
	if res := call(s.HandleInfo, "POST", "/api/info", `{"url":"`+fixtureVideoURL+`"}`); res.Code != 200 ||
		!strings.Contains(res.Body.String(), "Fixture") {
		t.Fatalf("unexpected metadata response: %d %s", res.Code, res.Body)
	}
	if res := call(s.HandlePlaylist, "POST", "/api/playlist", `{"url":"`+fixtureVideoURL+`&list=PLabc"}`); res.Code != 200 ||
		!strings.Contains(res.Body.String(), "Synthetic playlist item") {
		t.Fatalf("unexpected playlist response: %d %s", res.Code, res.Body)
	}
	if res := call(s.HandleDownload, "POST", "/api/download", `{"url":"`+fixtureVideoURL+`","format":"bogus"}`); res.Code != 400 {
		t.Fatalf("wrong status for unsupported preset: %d", res.Code)
	}
	res := call(s.HandleDownload, "POST", "/api/download", `{"url":"`+fixtureVideoURL+`"}`)
	var payload struct{ ID, VideoID, Format string }
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || res.Code != 201 ||
		payload.VideoID != "abcdefghijk" || payload.Format != "mp3" {
		t.Fatalf("download response: %d %s (%v)", res.Code, res.Body, err)
	}
	if res := call(s.HandleJobs, "GET", "/api/jobs", ""); res.Code != 200 || !strings.Contains(res.Body.String(), payload.ID) {
		t.Fatalf("jobs response: %d %s", res.Code, res.Body)
	}
	old := filepath.Join(dir, "Old audio.mp3")
	if err := os.WriteFile(old, []byte("still here"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.History.Append(HistoryEntry{ID: "previous", OutputPath: old, Status: StatusDone}); err != nil {
		t.Fatal(err)
	}
	if res := call(s.HandleGetHistory, "GET", "/api/history", ""); res.Code != 200 ||
		!strings.Contains(res.Body.String(), "previous") || !strings.Contains(res.Body.String(), payload.ID) {
		t.Fatalf("history should combine current and completed jobs: %d %s", res.Code, res.Body)
	}
	if res := call(s.HandleClearHistory, "DELETE", "/api/history", ""); res.Code != 204 ||
		s.Queue.GetByID(payload.ID) == nil {
		t.Fatalf("clearing history removed the active job: %d", res.Code)
	}
	if _, err := os.ReadFile(old); err != nil {
		t.Fatal("clearing history touched the audio file")
	}
	if res := call(s.HandleCancelJob, "DELETE", "/api/jobs/"+payload.ID, ""); res.Code != 204 {
		t.Fatalf("cancel failed: %d: %s", res.Code, res.Body)
	}
	waitForDownload(t, func() bool {
		job := s.Queue.GetByID(payload.ID)
		job.mu.Lock()
		defer job.mu.Unlock()
		return job.cancel == nil && job.Status == StatusCancelled
	})
	if res := call(s.HandleRetryJob, "POST", "/api/jobs/"+payload.ID+"/retry", ""); res.Code != 200 {
		t.Fatalf("retry failed: %d: %s", res.Code, res.Body)
	}
	if res := call(s.HandleDeleteHistory, "DELETE", "/api/history/previous", ""); res.Code != 204 {
		t.Fatalf("delete one history row failed: %d", res.Code)
	}
	if res := call(s.HandleDownloadSystem, "GET", "/api/download-system", ""); res.Code != 200 ||
		!strings.Contains(res.Body.String(), `"hasYtdlp":true`) {
		t.Fatalf("system response: %d %s", res.Code, res.Body)
	}
}

func TestPublishDownloadUsesUnusedName(t *testing.T) {
	dir, stage := t.TempDir(), t.TempDir()
	for _, name := range []string{"Fixture.mp3", "Fixture (abcdefghijk).mp3"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(stage, "Fixture.mp3")
	if err := os.WriteFile(source, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := publishDownload(dir, "", "abcdefghijk", source)
	if err != nil || filepath.Base(got) != "Fixture (abcdefghijk 2).mp3" {
		t.Fatalf("publish: %q, %v", got, err)
	}
	for name, want := range map[string]string{"Fixture.mp3": "old", filepath.Base(got): "new"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != want {
			t.Fatalf("read %s: %q, %v", name, data, err)
		}
	}
	if err := downloadStorage(filepath.Join(dir, "missing")); err == nil ||
		structuredDownloadError(err).Code != "folder_missing" {
		t.Fatal(fmt.Errorf("missing folder should block the queue: %w", err))
	}
}

func TestDownloaderUpdateKeepsPriorVersionWhenInstallFails(t *testing.T) {
	fixtureDownloader(t)
	bin := os.Getenv("PATH")
	python := `#!/bin/sh
target=
next=
for arg do
  if [ "$next" = yes ]; then
     target="$arg"
     next=
  fi
  if [ "$arg" = --target ]; then
     next=yes
  fi
done
if [ -n "$target" ]; then
  if [ "$YTU_STUB_UPDATE_FAIL" = yes ]; then exit 1; fi
  /bin/mkdir "$target/yt_dlp" || exit 1
  echo 'fixture' > "$target/yt_dlp/__init__.py"
  exit 0
fi
echo '2026.12.30'
`
	if err := os.WriteFile(filepath.Join(bin, "python3"), []byte(python), 0o700); err != nil {
		t.Fatal(err)
	}
	original := updatedDownloader.Load()
	t.Cleanup(func() { updatedDownloader.Store(original) })
	root := t.TempDir()
	updater := OpenDownloadUpdater(root)
	if !updater.Start(context.Background()) {
		t.Fatal("update not accepted")
	}
	waitForDownload(t, func() bool { return updater.State().Phase == "done" })
	if state := updater.State(); state.Version != "2026.12.30" || state.Code != "" {
		t.Fatalf("unexpected successful update state: %+v", state)
	}
	first := updatedDownloader.Load()
	updatedDownloader.Store(nil)
	_ = OpenDownloadUpdater(root)
	if restored := updatedDownloader.Load(); restored == nil || *restored != *first {
		t.Fatal("updated binary did not survive startup")
	}
	if !HasYtdlp() || downloaderCommand(context.Background(), "--version").Path != filepath.Join(bin, "python3") {
		t.Fatal("runtime does not invoke the managed downloader through Python")
	}
	t.Setenv("YTU_STUB_UPDATE_FAIL", "yes")
	if !updater.Start(context.Background()) {
		t.Fatal("second update not accepted")
	}
	waitForDownload(t, func() bool { return updater.State().Phase == "failed" })
	if *updatedDownloader.Load() != *first || updater.State().Code != "update_failed" {
		t.Fatalf("failed update changed active install: %+v", updater.State())
	}
	children, err := os.ReadDir(filepath.Join(root, "downloader"))
	if err != nil || len(children) != 2 {
		t.Fatalf("failed install left a version behind: %v, %v", children, err)
	}
}

func TestDownloadWebSocketReportsStateAndProgress(t *testing.T) {
	s, _, _ := testDownloadServer(t)
	job := &Job{ID: "fixture", URL: fixtureVideoURL, VideoID: "abcdefghijk", Status: StatusRunning, Phase: "converting", Progress: 90}
	if err := s.Queue.Enqueue(job); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(s.HandleWebSocket))
	defer server.Close()
	connection, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws/fixture", nil)
	if err != nil {
		t.Fatalf("websocket handshake: %v, %v", response, err)
	}
	defer connection.Close()
	_ = connection.SetReadDeadline(time.Now().Add(3 * time.Second))
	var event struct {
		Type    string
		Phase   string
		Percent float64
	}
	if err := connection.ReadJSON(&event); err != nil || event.Type != "state" ||
		event.Phase != "converting" || event.Percent != 90 {
		t.Fatalf("unexpected initial state: %+v (%v)", event, err)
	}
	waitForDownload(t, func() bool {
		s.Hub.mu.RLock()
		defer s.Hub.mu.RUnlock()
		return len(s.Hub.clients[job.ID]) == 1
	})
	s.Worker.event(job, "progress")
	if err := connection.ReadJSON(&event); err != nil || event.Type != "progress" {
		t.Fatalf("unexpected progress event: %+v (%v)", event, err)
	}
	_ = connection.Close()
	waitForDownload(t, func() bool {
		s.Hub.mu.RLock()
		defer s.Hub.mu.RUnlock()
		return len(s.Hub.clients[job.ID]) == 0
	})
}

func TestDownloadHistoryMigratesOldRowsAndClearsOnlyNamedEntry(t *testing.T) {
	base := t.TempDir()
	first := `{"id":"first","url":"https://youtu.be/abcdefghijk","title":"Fixture"}`
	second := `{"id":"second","url":"https://youtu.be/lmnopqrstuv","title":"Fixture two"}`
	if err := os.WriteFile(filepath.Join(base, "history.json"), []byte("["+first+","+second+"]"), 0o600); err != nil {
		t.Fatal(err)
	}
	history, err := NewHistoryStore(base)
	if err != nil {
		t.Fatal(err)
	}
	all := history.GetAll()
	if len(all) != 2 || all[0].Phase != "done" || all[0].VideoID != "abcdefghijk" {
		t.Fatalf("legacy history was not migrated: %+v", all)
	}
	all[0].Title = "Updated"
	if err := history.Append(all[0]); err != nil {
		t.Fatal(err)
	}
	if got := history.GetAll(); len(got) != 2 || got[0].Title != "Updated" {
		t.Fatalf("upsert duplicated the row: %+v", got)
	}
	if err := history.Remove("first"); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewHistoryStore(base)
	if err != nil || len(reopened.GetAll()) != 1 || reopened.GetAll()[0].ID != "second" {
		t.Fatalf("named clear dropped wrong history entries: %v", err)
	}
}
