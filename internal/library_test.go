package internal

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dhowden/tag"
)

func TestLibraryListsAudioAndSupportsByteSeeking(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"Bài thử.mp3": "test audio bytes", "notes.txt": "notes"}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settings, err := NewSettingsStore(t.TempDir(), Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Settings: settings}
	library := httptest.NewRecorder()
	srv.HandleLibrary(library, httptest.NewRequest(http.MethodGet, "/api/library", nil))
	var tracks []libraryTrack
	if err := json.Unmarshal(library.Body.Bytes(), &tracks); err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 || tracks[0].File != "Bài thử.mp3" {
		t.Fatalf("unexpected tracks: %#v", tracks)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/audio?file="+url.QueryEscape(tracks[0].File), nil)
	request.Header.Set("Range", "bytes=0-3")
	audio := httptest.NewRecorder()
	srv.HandleAudio(audio, request)
	if audio.Code != http.StatusPartialContent || audio.Body.String() != "test" {
		t.Fatalf("want byte range response, got %d %q", audio.Code, audio.Body.String())
	}
}

func TestEmbeddedArtworkAndMissingCover(t *testing.T) {
	dir := t.TempDir()
	// The fixture contains only a synthetic image in an ID3v2.3 APIC frame.
	var source bytes.Buffer
	if err := png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	payload := append([]byte("\x00image/png\x00\x03\x00"), source.Bytes()...)
	frame := []byte{'A', 'P', 'I', 'C', 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(payload)))
	size := len(frame) + len(payload)
	header := []byte{'I', 'D', '3', 3, 0, 0, byte(size >> 21), byte((size >> 14) & 127), byte((size >> 7) & 127), byte(size & 127)}
	if err := os.WriteFile(filepath.Join(dir, "cover.mp3"), append(append(header, frame...), payload...), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := NewSettingsStore(t.TempDir(), Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Settings: settings}
	found := httptest.NewRecorder()
	srv.HandleArtwork(found, httptest.NewRequest(http.MethodGet, "/api/artwork?file=cover.mp3", nil))
	if found.Code != http.StatusOK || found.Header().Get("Content-Type") != "image/png" ||
		!bytes.Equal(found.Body.Bytes(), source.Bytes()) {
		t.Fatalf("expected the original embedded PNG, got %d (%s)", found.Code, found.Header().Get("Content-Type"))
	}
	missing := httptest.NewRecorder()
	srv.HandleArtwork(missing, httptest.NewRequest(http.MethodGet, "/api/artwork?file=missing.mp3", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing track, got %d", missing.Code)
	}
}

func TestLibraryRejectsUnavailableAndUnlistedTracks(t *testing.T) {
	dir := t.TempDir()
	settings, err := NewSettingsStore(t.TempDir(), Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Settings: settings}
	for name, data := range map[string]string{
		"old.MP3": "fixture", "new.mp3": "fixture", ".hidden.mp3": "fixture",
		"empty.mp3": "", "artwork.png": "fixture",
	} {
		testSongFile(t, dir, name, data)
	}
	if err := os.Chtimes(filepath.Join(dir, "old.MP3"), time.Unix(1000, 0), time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.mp3"), 0o700); err != nil {
		t.Fatal(err)
	}
	list := httptest.NewRecorder()
	srv.HandleLibrary(list, httptest.NewRequest(http.MethodGet, "/api/library", nil))
	var tracks []libraryTrack
	if err := json.Unmarshal(list.Body.Bytes(), &tracks); err != nil || list.Code != http.StatusOK ||
		len(tracks) != 2 || tracks[0].File != "new.mp3" || tracks[1].File != "old.MP3" ||
		tracks[1].Format != "mp3" || tracks[1].Title != "old" {
		t.Fatalf("library listing = %d %+v (%v)", list.Code, tracks, err)
	}

	for _, name := range []string{"missing.mp3", ".hidden.mp3", "folder.mp3", ""} {
		response := httptest.NewRecorder()
		srv.HandleAudio(response, httptest.NewRequest(http.MethodGet, "/api/audio?file="+url.QueryEscape(name), nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("audio for %q = %d", name, response.Code)
		}
	}

	if err := settings.Patch(SettingsPatch{OutputDir: filepath.Join(dir, "unavailable")}); err != nil {
		t.Fatal(err)
	}
	missing := httptest.NewRecorder()
	srv.HandleLibrary(missing, httptest.NewRequest(http.MethodGet, "/api/library", nil))
	if missing.Code != http.StatusInternalServerError {
		t.Fatalf("missing legacy library = %d", missing.Code)
	}
	if file, _, err := srv.openLibraryTrack("new.mp3"); err == nil {
		defer file.Close()
		t.Fatal("opened track from unavailable library")
	}
}

func TestLibraryReturnsCatalogTracksAndUnavailableStatus(t *testing.T) {
	catalog, _, dir := catalogFixture(t)
	testSongFile(t, dir, "sample.mp3", "fixture")
	settings, err := NewSettingsStore(t.TempDir(), Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	history, err := NewHistoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Catalog: catalog, History: history, Settings: settings}

	request := httptest.NewRequest(http.MethodGet, "/api/library", nil)
	list := httptest.NewRecorder()
	srv.HandleLibrary(list, request)
	var tracks []Song
	if err := json.Unmarshal(list.Body.Bytes(), &tracks); err != nil || list.Code != http.StatusOK ||
		len(tracks) != 1 || tracks[0].ID == "" || tracks[0].File != "sample.mp3" {
		t.Fatalf("catalog listing = %d %+v (%v)", list.Code, tracks, err)
	}

	if err := settings.Patch(SettingsPatch{OutputDir: filepath.Join(dir, "missing")}); err != nil {
		t.Fatal(err)
	}
	missing := httptest.NewRecorder()
	srv.HandleLibrary(missing, request)
	var status map[string]string
	if err := json.Unmarshal(missing.Body.Bytes(), &status); err != nil ||
		missing.Code != http.StatusServiceUnavailable || status["code"] != "folder_missing" {
		t.Fatalf("catalog unavailable = %d %+v (%v)", missing.Code, status, err)
	}
}

func TestArtworkReturnsCatalogCoverBySongID(t *testing.T) {
	requireMediaTools(t)
	catalog, _, dir := catalogFixture(t)
	testSongFile(t, dir, "sample.mp3", "fixture")
	song := requireSong(t, catalog, dir)
	settings, err := NewSettingsStore(t.TempDir(), Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Catalog: catalog, Settings: settings}
	for _, id := range []string{"unknown", song.ID} {
		response := httptest.NewRecorder()
		srv.HandleArtwork(response, httptest.NewRequest(http.MethodGet, "/api/artwork?id="+id, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("cover for %q = %d", id, response.Code)
		}
	}

	cover := testCoverPNG(t, 2, 2)
	song, err = catalog.ApplyCover(context.Background(), dir, song.ID, "1:1", cover, false)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	srv.HandleArtwork(response, httptest.NewRequest(http.MethodGet, song.CoverURL, nil))
	decoded, err := jpeg.Decode(response.Body)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/jpeg" ||
		err != nil || decoded.Bounds() != image.Rect(0, 0, 2, 2) {
		t.Fatalf("catalog cover = %d (%s), decode error %v", response.Code, response.Header().Get("Content-Type"), err)
	}
}

func TestArtworkFFmpegFallbackAndCapacity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell launcher")
	}
	dir := t.TempDir()
	testSongFile(t, dir, "sample.mp4", "fixture")
	settings, err := NewSettingsStore(t.TempDir(), Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Settings: settings}

	var expected bytes.Buffer
	if err := jpeg.Encode(&expected, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(t.TempDir(), "fixture.jpg")
	if err := os.WriteFile(imagePath, expected.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YTU_TEST_ARTWORK_IMAGE", imagePath)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	ffmpeg := filepath.Join(bin, "ffmpeg")
	writeLauncher := func(code string) {
		t.Helper()
		if err := os.WriteFile(ffmpeg, []byte("#!/bin/sh\n"+code+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/api/artwork?file=sample.mp4", nil)
	writeLauncher(`exec /bin/cat "$YTU_TEST_ARTWORK_IMAGE"`)
	response := httptest.NewRecorder()
	srv.HandleArtwork(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/jpeg" ||
		!bytes.Equal(response.Body.Bytes(), expected.Bytes()) {
		t.Fatalf("fallback cover = %d (%s)", response.Code, response.Header().Get("Content-Type"))
	}

	writeLauncher("exec /bin/sleep 5")
	deadline, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	timedOut := httptest.NewRecorder()
	srv.HandleArtwork(timedOut, request.WithContext(deadline))
	if timedOut.Code != http.StatusServiceUnavailable {
		t.Fatalf("fallback timeout = %d", timedOut.Code)
	}

	for range cap(artworkSlots) {
		artworkSlots <- struct{}{}
	}
	defer func() {
		for range cap(artworkSlots) {
			<-artworkSlots
		}
	}()
	busy := httptest.NewRecorder()
	srv.HandleArtwork(busy, request.WithContext(deadline))
	if busy.Code != http.StatusServiceUnavailable {
		t.Fatalf("saturated artwork workers = %d", busy.Code)
	}
}

func TestReadID3TagsAcceptsV22AndRejectsInvalidLengths(t *testing.T) {
	dir := t.TempDir()
	frame := append([]byte{'T', 'T', '2', 0, 0, 6}, []byte("\x00Title")...)
	tagData := append([]byte{'I', 'D', '3', 2, 0, 0, 0, 0, 0, byte(len(frame))}, frame...)
	badTagLength := bytes.Clone(tagData)
	badTagLength[9] |= 0x80
	badFrameLength := bytes.Clone(tagData)
	badFrameLength[15]++
	cases := []struct {
		name  string
		data  []byte
		limit int
		valid bool
	}{
		{"v22", tagData, 1024, true},
		{"truncated", tagData[:len(tagData)-1], 1024, false},
		{"small-limit", tagData, 1, false},
		{"bad-tag-length", badTagLength, 1024, false},
		{"bad-frame-length", badFrameLength, 1024, false},
		{"no-header", []byte("missing ID3 header"), 1024, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name := filepath.Join(dir, tc.name+".mp3")
			if err := os.WriteFile(name, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			metadata, err := readID3Tags(file, int64(len(tc.data)), tc.limit)
			if tc.valid {
				if err != nil || metadata.Title() != "Title" {
					t.Fatalf("ID3 title not read: %v, %v", metadata, err)
				}
				if artwork, mime := embeddedMP3Artwork(file, int64(len(tc.data))); artwork != nil || mime != "" {
					t.Fatal("reported artwork for a title-only tag")
				}
			} else if !errors.Is(err, tag.ErrNoTagsFound) {
				t.Fatalf("invalid metadata: %v", err)
			}
		})
	}
}
