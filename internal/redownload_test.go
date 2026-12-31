package internal

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBestMatchRejectsDoubtfulVideos(t *testing.T) {
	const song = "Bèo Dạt Mây Trôi - Người Vợ Cuối Cùng"
	for _, tc := range []struct {
		name    string
		title   string
		seconds float64
		results []youTubeMatch
		want    string
	}{
		{"same title and length", song, 200, []youTubeMatch{{"a", song + " (Remix)", 260}, {"b", "BEO DAT MAY TROI | Nguoi vo cuoi cung [Official]", 202}}, "b"},
		{"closest title wins", song, 200, []youTubeMatch{{"a", song + " Karaoke Beat Tone Nam", 200}, {"b", song, 201}}, "b"},
		{"another length", song, 200, []youTubeMatch{{"a", song, 206}}, ""},
		{"another song of the same length", song, 200, []youTubeMatch{{"a", "Bèo Dạt Mây Trôi", 200}}, ""},
		{"unknown length needs an equal title", song, 0, []youTubeMatch{{"a", song + " Live Hà Nội Đêm Nhạc 2024", 300}}, ""},
		{"unknown length and equal title", song, 0, []youTubeMatch{{"a", song, 300}}, "a"},
		{"unknown length and an hour-long loop", song, 0, []youTubeMatch{{"a", song + " | 1 hour", 3272}, {"b", song + " (MV) Full", 210}}, "b"},
		{"a title without words", "???", 0, []youTubeMatch{{"a", "!!!", 1}}, ""},
		{"nothing found", song, 200, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if match := bestMatch(tc.title, tc.seconds, tc.results); match != nil {
				got = match.ID
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSamePresetKeepsTheQuality(t *testing.T) {
	for _, tc := range []struct {
		kind, quality string
		bytes         int64
		seconds       float64
		want          string
	}{
		{"mp3", "192k", 1, 1, "mp3 192k"},
		{"mp3", "", 128 * 125 * 100, 100, "mp3 128k"},
		{"m4a", "", 200 * 125 * 100, 100, "mp3 192k"},
		{"mp3", "", 320 * 125 * 100, 100, "mp3 320k"},
		{"mp3", "", 100, 0, "mp3 "},
		{"mp4", "", 100, 100, "mp4 best"},
	} {
		record := catalogSong{Song: Song{Bytes: tc.bytes, Current: SongVersion{Type: tc.kind, Quality: tc.quality}}}
		if format, quality := samePreset(record, tc.seconds); format+" "+quality != tc.want {
			t.Errorf("%+v: got %s %s", tc, format, quality)
		}
	}
}

func TestRedownloadSameFindsTheSong(t *testing.T) {
	fixtureDownloader(t)
	server, state, dir := testDownloadServer(t)
	var err error
	if server.Catalog, err = NewCatalog(state); err != nil {
		t.Fatal(err)
	}
	server.Worker.Catalog = server.Catalog
	server.Worker.run = func(ctx context.Context, _ *Job, _ string, _ func(float64, string, string), _ func(), _ bool) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	bin := os.Getenv("PATH")
	answer := func(script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "ffprobe"), []byte("#!/bin/sh\necho 100.4\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	mux := catalogTestMux(server)
	same := func(id string) (int, string, *Job) {
		t.Helper()
		response := catalogRequest(mux, http.MethodPost, "/api/songs/"+id+"/redownload", `{"same":true}`)
		found := catalogReadResponse[struct {
			Code, Match string
			Job         *Job
		}](t, response)
		return response.Code, found.Code + found.Match, found.Job
	}

	testSongFile(t, dir, "Bài lạ.mp3", strings.Repeat("x", 192*125*100))
	song := requireSong(t, server.Catalog, dir)
	answer("echo 'ERROR: connection timed out' >&2; exit 1")
	if status, code, _ := same(song.ID); status != 503 || code != "network" {
		t.Fatalf("failed search: %d %s", status, code)
	}
	answer(`echo '{"entries":[{"id":"zyxwvutsrqp","title":"Bài lạ remix","duration":180}]}'`)
	if status, code, _ := same(song.ID); status != 404 || code != "song_not_found" || len(server.Queue.GetAll()) != 0 {
		t.Fatalf("a doubtful match was used: %d %s", status, code)
	}
	answer(`case "$*" in *"ytsearch5:Bài lạ"*) echo '{"entries":[{"id":"zyxwvutsrqp","title":"Bài Lạ (MV)","duration":101}]}' ;; *) exit 1 ;; esac`)
	status, match, job := same(song.ID)
	if status != 201 || match != "Bài Lạ (MV)" || job.VideoID != "zyxwvutsrqp" || job.SongID != song.ID ||
		job.Format != "mp3" || job.Quality != "192k" || !job.Refresh || job.KeepOld {
		t.Fatalf("found song: %d %q %+v", status, match, job)
	}
	if status, code, _ := same(song.ID); status != 409 || code != "duplicate" {
		t.Fatalf("second click: %d %s", status, code)
	}
	server.Queue.Cancel(job.ID)

	// A known link is used without a search, until its video turns out to be gone.
	linked := testSongFile(t, dir, "Có link.mp3", "original")
	if err := server.Catalog.RecordDownload(dir, HistoryEntry{OutputPath: linked, URL: fixtureVideoURL, VideoID: "abcdefghijk",
		Title: "Có link", Format: "mp3", Quality: "128k", Seconds: 50}); err != nil {
		t.Fatal(err)
	}
	songs, err := server.Catalog.Songs(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := songs[0].ID
	if songs[0].Title != "Có link" {
		id = songs[1].ID
	}
	answer("exit 1")
	status, match, job = same(id)
	if status != 201 || match != "" || job.URL != fixtureVideoURL || job.Quality != "128k" {
		t.Fatalf("known link: %d %q %+v", status, match, job)
	}
	queued := server.Queue.GetByID(job.ID)
	server.Queue.Cancel(job.ID)
	server.Worker.Close()
	queued.mu.Lock()
	queued.Status, queued.ErrorCode = StatusError, "removed"
	queued.mu.Unlock()
	answer(`echo '{"entries":[{"id":"abcdefghijk","title":"Có link","duration":50},{"id":"lmnopqrstuv","title":"Có Link","duration":51}]}'`)
	if status, _, job = same(id); status != 201 || job.VideoID != "lmnopqrstuv" {
		t.Fatalf("gone video: %d %+v", status, job)
	}
}
