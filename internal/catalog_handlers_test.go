package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func catalogTestMux(server *Server) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /api/songs/{id}", server.HandleSongPatch)
	mux.HandleFunc("DELETE /api/songs/{id}", server.HandleSongDelete)
	mux.HandleFunc("POST /api/songs/{id}/restore", server.HandleSongRestore)
	mux.HandleFunc("GET /api/songs/{id}/covers", server.HandleCoverSearch)
	mux.HandleFunc("PUT /api/songs/{id}/cover", server.HandleCoverApply)
	mux.HandleFunc("POST /api/songs/{id}/redownload", server.HandleRedownload)
	mux.HandleFunc("POST /api/covers/search", server.HandleBatchCoverSearch)
	mux.HandleFunc("POST /api/covers/apply", server.HandleBatchCoverApply)
	return mux
}

func catalogHTTPFixture(t *testing.T) (*Server, string) {
	t.Helper()
	catalog, state, dir := catalogFixture(t)
	settings, err := NewSettingsStore(state, Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return &Server{Catalog: catalog, Settings: settings}, dir
}

func catalogRequest(mux *http.ServeMux, method, path, payload string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	return response
}

func expectCatalogStatus(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("got HTTP %d, want %d: %s", response.Code, status, response.Body)
	}
	if code != "" {
		var data struct{ Code string }
		if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil || data.Code != code {
			t.Fatalf("got %q, want %s: %v", response.Body, code, err)
		}
	}
}

func catalogReadResponse[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
		t.Fatalf("response JSON %q: %v", response.Body, err)
	}
	return value
}

func TestCatalogHTTPFavoritesTrashAndRestore(t *testing.T) {
	server, dir := catalogHTTPFixture(t)
	audio := testSongFile(t, dir, "Fixture.mp3", "original synthetic media")
	song := requireSong(t, server.Catalog, dir)
	path := "/api/songs/" + song.ID
	mux := catalogTestMux(server)
	changed := catalogRequest(mux, http.MethodPatch, path, `{"liked":true}`)
	expectCatalogStatus(t, changed, 200, "")
	if got := catalogReadResponse[Song](t, changed); !got.Liked || got.ID != song.ID {
		t.Fatalf("patch did not update favorite in response: %+v", got)
	}
	for _, body := range []string{`{"liked":null}`, `{"liked":"false"}`, `{`, strings.Repeat(" ", 4097) + `{"liked":false}`} {
		expectCatalogStatus(t, catalogRequest(mux, http.MethodPatch, path, body), 400, "invalid_song_patch")
	}
	if current := requireSong(t, server.Catalog, dir); !current.Liked {
		t.Fatal("invalid patch unexpectedly changed favorite")
	}
	missing := "/api/songs/unknown"
	expectCatalogStatus(t, catalogRequest(mux, http.MethodPatch, missing, `{"liked":true}`), 404, "song_missing")
	expectCatalogStatus(t, catalogRequest(mux, http.MethodDelete, missing, ""), 404, "song_missing")
	expectCatalogStatus(t, catalogRequest(mux, http.MethodPost, missing+"/restore", ""), 404, "song_missing")
	expectCatalogStatus(t, catalogRequest(mux, http.MethodDelete, path, ""), 204, "")
	if _, err := os.Stat(audio); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("trash left source file visible: %v", err)
	}
	expectCatalogStatus(t, catalogRequest(mux, http.MethodPatch, path, `{"liked":false}`), 404, "song_missing")
	testSongFile(t, dir, song.File, "unrelated file")
	expectCatalogStatus(t, catalogRequest(mux, http.MethodPost, path+"/restore", ""), 409, "song_conflict")
	if data, err := os.ReadFile(audio); err != nil || string(data) != "unrelated file" {
		t.Fatalf("conflicting restore modified unrelated file: %q (%v)", data, err)
	}
	if err := os.Remove(audio); err != nil {
		t.Fatal(err)
	}
	expectCatalogStatus(t, catalogRequest(mux, http.MethodPost, path+"/restore", ""), 204, "")
	if got := requireSong(t, server.Catalog, dir); got.ID != song.ID || got.AddedAt != song.AddedAt || !got.Liked {
		t.Fatalf("restore lost identity or favorite: %+v", got)
	}
	if data, err := os.ReadFile(audio); err != nil || string(data) != "original synthetic media" {
		t.Fatalf("wrong restored media: %q (%v)", data, err)
	}
	cleared := catalogRequest(mux, http.MethodPatch, path, `{"liked":false}`)
	expectCatalogStatus(t, cleared, 200, "")
	if got := catalogReadResponse[Song](t, cleared); got.Liked {
		t.Fatalf("unfavorite did not clear state: %+v", got)
	}
}

func TestCatalogHTTPCoverSearchAndBatchSearch(t *testing.T) {
	server, dir := catalogHTTPFixture(t)
	for _, name := range []string{"Available.mp3", "Unavailable.mp3"} {
		testSongFile(t, dir, name, "synthetic media")
	}
	songs, err := server.Catalog.Songs(dir, nil)
	if err != nil || len(songs) != 2 {
		t.Fatalf("expected two fixture songs: %v, %v", songs, err)
	}
	var okID, missingID string
	for _, song := range songs {
		if song.File == "Available.mp3" {
			okID = song.ID
		} else {
			missingID = song.ID
		}
	}
	// Script receives the actual search query and never connects to a network.
	fixtures := t.TempDir()
	provider := `#!/bin/sh
for argument do
  case "$argument" in
    "ytsearch5:Available"|"ytsearch5:alternate query")
      printf '%s' '{"entries":[{"id":"zyxwvutsrqp","title":"Generated result"}]}'
      exit 0 ;;
  esac
done
exit 1
`
	if err := os.WriteFile(filepath.Join(fixtures, "yt-dlp"), []byte(provider), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fixtures)
	mux := catalogTestMux(server)
	search := "/api/songs/" + okID + "/covers"
	result := catalogRequest(mux, http.MethodGet, search+"?q="+url.QueryEscape(" alternate query "), "")
	expectCatalogStatus(t, result, 200, "")
	found := catalogReadResponse[coverSearchResult](t, result)
	if len(found.Candidates) != 1 || found.Candidates[0].Title != "Generated result" ||
		found.Candidates[0].URL != "https://i.ytimg.com/vi/zyxwvutsrqp/hqdefault.jpg" || found.Original {
		t.Fatalf("unexpected cover results: %+v", found)
	}
	expectCatalogStatus(t, catalogRequest(mux, http.MethodGet, "/api/songs/unknown/covers", ""), 404, "song_missing")
	expectCatalogStatus(t, catalogRequest(mux, http.MethodGet, "/api/songs/"+missingID+"/covers", ""), 503, "cover_network")

	batch := "/api/covers/search"
	expectCatalogStatus(t, catalogRequest(mux, http.MethodPost, batch, `{`), 400, "invalid_cover_batch")
	overLimit, err := json.Marshal(map[string]any{"ids": make([]string, 1001)})
	if err != nil {
		t.Fatal(err)
	}
	expectCatalogStatus(t, catalogRequest(mux, http.MethodPost, batch, string(overLimit)), 400, "invalid_cover_batch")
	request := fmt.Sprintf(`{"ids":[%q,"unknown",%q]}`, okID, missingID)
	response := catalogRequest(mux, http.MethodPost, batch, request)
	expectCatalogStatus(t, response, 200, "")
	results := catalogReadResponse[[]struct {
		ID, Code string
		coverSearchResult
	}](t, response)
	if len(results) != 3 || results[0].ID != okID || len(results[0].Candidates) != 1 || results[0].Code != "" ||
		results[1].ID != "unknown" || results[1].Code != "song_missing" ||
		results[2].ID != missingID || results[2].Code != "cover_network" {
		t.Fatalf("batch did not preserve order or isolate failures: %+v", results)
	}
	canceledCatalogRequest(t, mux, batch, request)
}

func canceledCatalogRequest(t *testing.T, mux *http.ServeMux, path, payload string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload)).WithContext(ctx)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Body.Len() != 0 {
		t.Fatalf("canceled %s returned rows: %q", path, response.Body)
	}
}

func TestCatalogHTTPCoverApply(t *testing.T) {
	server, dir := catalogHTTPFixture(t)
	testSongFile(t, dir, "Fixture.mp3", "synthetic media")
	song := requireSong(t, server.Catalog, dir)
	path := "/api/songs/" + song.ID + "/cover"
	mux := catalogTestMux(server)
	png := testCoverPNG(t, 32, 24)
	previous := coverHTTPClient.Transport
	t.Cleanup(func() { coverHTTPClient.Transport = previous })
	calls := 0
	coverHTTPClient.Transport = coverRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodGet || r.URL.Host != "i.ytimg.com" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		if r.URL.Path != "/fixture.png" {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(png))}, nil
	})
	for _, tc := range []struct {
		body   string
		status int
		code   string
	}{
		{`{`, 400, "cover_invalid"},
		{`{"url":"https://example.test/fixture.png"}`, 400, "cover_invalid"},
		{`{"url":"https://i.ytimg.com/unavailable"}`, 503, "cover_network"},
		{`{"ratio":"101:1"}`, 400, "cover_invalid"},
		{`{"ratio":"1:1"}`, 400, "cover_invalid"},
	} {
		expectCatalogStatus(t, catalogRequest(mux, http.MethodPut, path, tc.body), tc.status, tc.code)
	}
	if calls != 1 {
		t.Fatalf("unexpected remote accesses during validation: %d", calls)
	}
	badForm := func(contentType, body string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		expectCatalogStatus(t, w, 400, "cover_invalid")
	}
	badForm("multipart/form-data", "missing multipart boundary")
	var buffer bytes.Buffer
	form := multipart.NewWriter(&buffer)
	if err := form.WriteField("ratio", "4:3"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	badForm(form.FormDataContentType(), buffer.String())
	if got := requireSong(t, server.Catalog, dir); got.CoverRatio != "" {
		t.Fatalf("invalid request mutated song: %+v", got)
	}
	batchPath := "/api/covers/apply"
	expectCatalogStatus(t, catalogRequest(mux, http.MethodPost, batchPath, `{`), 400, "invalid_cover_batch")
	canceledCatalogRequest(t, mux, batchPath, fmt.Sprintf(`{"items":[{"id":%q,"url":"https://i.ytimg.com/fixture.png"}]}`, song.ID))
	t.Run("apply generated cover and recrop", func(t *testing.T) {
		requireMediaTools(t)
		items := fmt.Sprintf(`{"items":[{"id":"unknown","url":"https://i.ytimg.com/fixture.png"},{"id":%q,"url":"https://example.test/fixture.png"},{"id":%q,"url":"https://i.ytimg.com/fixture.png","ratio":"4:3"}]}`, song.ID, song.ID)
		response := catalogRequest(mux, http.MethodPost, batchPath, items)
		expectCatalogStatus(t, response, 200, "")
		batch := catalogReadResponse[[]struct {
			ID, Code string
			Song     *Song
		}](t, response)
		if len(batch) != 3 || batch[0].ID != "unknown" || batch[0].Code != "cover_apply_failed" || batch[0].Song != nil ||
			batch[1].ID != song.ID || batch[1].Code != "cover_apply_failed" || batch[1].Song != nil ||
			batch[2].ID != song.ID || batch[2].Code != "" || batch[2].Song == nil || batch[2].Song.CoverRatio != "4:3" {
			t.Fatalf("batch results: %+v", batch)
		}
		response = catalogRequest(mux, http.MethodPut, path, `{"ratio":"16:9"}`)
		expectCatalogStatus(t, response, 200, "")
		applied := catalogReadResponse[Song](t, response)
		if applied.ID != song.ID || applied.CoverRatio != "16:9" || applied.CoverURL == "" || calls != 3 {
			t.Fatalf("ratio update should use the stored original: %+v, requests=%d", applied, calls)
		}
	})
}

func TestCatalogHTTPRedownloadValidatesBeforeQueueing(t *testing.T) {
	fixtureDownloader(t)
	server, state, dir := testDownloadServer(t)
	var err error
	server.Catalog, err = NewCatalog(state)
	if err != nil {
		t.Fatal(err)
	}
	server.Worker.Catalog = server.Catalog
	server.Worker.run = func(ctx context.Context, _ *Job, _ string, _ func(float64, string, string), _ func(), _ bool) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	audio := testSongFile(t, dir, "Existing.mp3", "synthetic original")
	err = server.Catalog.RecordDownload(dir, HistoryEntry{OutputPath: audio, URL: fixtureVideoURL,
		VideoID: "abcdefghijk", Title: "Existing title", Format: "mp3", Quality: "128k"})
	if err != nil {
		t.Fatal(err)
	}
	song := requireSong(t, server.Catalog, dir)
	mux := catalogTestMux(server)
	path := "/api/songs/" + song.ID + "/redownload"
	for _, tc := range []struct {
		body, code string
		status     int
	}{
		{`{`, "invalid_replacement", 400},
		{`{"url":"https://example.test/fixture"}`, "invalid_link", 400},
		{`{"url":"https://www.youtube.com/playlist?list=PLfixture"}`, "invalid_link", 400},
		{`{"format":"mp3","quality":"128k"}`, "song_conflict", 409},
		{`{"format":"wav","quality":"best"}`, "invalid_format", 400},
	} {
		expectCatalogStatus(t, catalogRequest(mux, http.MethodPost, path, tc.body), tc.status, tc.code)
	}
	expectCatalogStatus(t, catalogRequest(mux, http.MethodPost, "/api/songs/unknown/redownload", `{}`), 404, "song_missing")
	if jobs := server.Queue.GetAll(); len(jobs) != 0 {
		t.Fatalf("invalid redownload queued %d jobs", len(jobs))
	}
	response := catalogRequest(mux, http.MethodPost, path, `{"format":"mp3","quality":"320k","keepOld":true}`)
	expectCatalogStatus(t, response, 201, "")
	job := catalogReadResponse[Job](t, response)
	if job.ID == "" || job.SongID != song.ID || job.Title != song.Title || job.URL != fixtureVideoURL ||
		job.Quality != "320k" || !job.KeepOld || server.Queue.GetByID(job.ID) == nil {
		t.Fatalf("replacement job missing expected settings: ID=%q songID=%q URL=%q quality=%q keepOld=%v", job.ID, job.SongID, job.URL, job.Quality, job.KeepOld)
	}
	if data, err := os.ReadFile(audio); err != nil || string(data) != "synthetic original" {
		t.Fatalf("queueing a replacement modified original: %q (%v)", data, err)
	}
}

func TestCatalogHTTPErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		err       error
		status    int
		code      string
		retryable bool
	}{
		{os.ErrPermission, 403, "folder_unwritable", false},
		{os.ErrExist, 409, "song_conflict", false},
		{errors.New("private diagnostic"), 500, "library_unavailable", true},
	} {
		w := httptest.NewRecorder()
		catalogError(w, fmt.Errorf("internal detail: %w", tc.err))
		expectCatalogStatus(t, w, tc.status, tc.code)
		body := catalogReadResponse[struct{ Retryable bool }](t, w)
		if body.Retryable != tc.retryable || strings.Contains(w.Body.String(), "internal detail") {
			t.Fatalf("incorrect retry semantics or leaked diagnostic: %s", w.Body)
		}
	}
}
