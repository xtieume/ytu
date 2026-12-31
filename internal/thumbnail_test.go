package internal

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownloadThumbnailUsesHTTPStatusAndWritesImage(t *testing.T) {
	png := testCoverPNG(t, 2, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cover.png" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(png)
	}))
	defer server.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "cover.png")
	if err := DownloadThumbnail(server.URL+"/cover.png", path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, png) {
		t.Fatalf("downloaded thumbnail: %d bytes, %v", len(data), err)
	}
	if err := DownloadThumbnail(server.URL+"/missing", path); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("missing thumbnail: %v", err)
	}
	if err := DownloadThumbnail(server.URL+"/cover.png", dir); err == nil {
		t.Fatal("wrote a thumbnail to a directory")
	}
	if err := DownloadThumbnail("://broken", path); err == nil || !strings.Contains(err.Error(), "fetch thumbnail") {
		t.Fatalf("invalid thumbnail URL: %v", err)
	}
}

func TestEmbedThumbnailKeepsAudioOnFailure(t *testing.T) {
	requireMediaTools(t)
	root := t.TempDir()
	file := filepath.Join(root, "silent.mp3")
	silentSongFile(t, file)
	audio, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join(root, "._thumb_silent.mp3")
	if err := os.WriteFile(temporary, []byte("stale output"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EmbedThumbnail(file, filepath.Join(root, "missing.png")); err == nil {
		t.Fatal("embedding a missing image succeeded")
	}
	if _, err := os.Stat(temporary); !os.IsNotExist(err) {
		t.Fatalf("temporary output was not cleaned up: %v", err)
	}
	if after, err := os.ReadFile(file); err != nil || !bytes.Equal(after, audio) {
		t.Fatalf("original audio changed after failure: %v", err)
	}

	cover := filepath.Join(root, "cover.png")
	png := testCoverPNG(t, 2, 2)
	if err := os.WriteFile(cover, png, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EmbedThumbnail(file, cover); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	image, media := embeddedMP3Artwork(f, info.Size())
	if media != "image/png" || !bytes.Equal(image, png) {
		t.Fatalf("embedded artwork = %s (%d bytes)", media, len(image))
	}
}
