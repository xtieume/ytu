package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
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

func testCoverPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	frame := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			frame.Set(x, y, color.RGBA{R: uint8(x * 255 / width), G: uint8(y * 255 / height), A: 255})
		}
	}
	var output bytes.Buffer
	if err := png.Encode(&output, frame); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestCoverApplyUsesOriginalForNewRatioAndUpdatesEmbeddedCover(t *testing.T) {
	requireMediaTools(t)
	catalog, state, dir := catalogFixture(t)
	filename := filepath.Join(dir, "silent.mp3")
	silentSongFile(t, filename)
	initial := requireSong(t, catalog, dir)
	wide := testCoverPNG(t, 40, 24)

	applied, err := catalog.ApplyCover(context.Background(), dir, initial.ID, "1:1", wide, true)
	if err != nil || applied.CoverRatio != "1:1" || applied.CoverURL == "" {
		t.Fatalf("could not apply square cover: %+v, %v", applied, err)
	}
	asset := httptest.NewRecorder()
	if !catalog.serveCover(asset, httptest.NewRequest(http.MethodGet, applied.CoverURL, nil), dir, initial.ID) {
		t.Fatal("cover not served")
	}
	if asset.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("wrong image content type: %s", asset.Header().Get("Content-Type"))
	}
	square, err := jpeg.Decode(bytes.NewReader(asset.Body.Bytes()))
	if err != nil || square.Bounds().Dx() != 24 || square.Bounds().Dy() != 24 {
		t.Fatalf("square should be center-cropped without upscaling: %v, %v", square, err)
	}

	reopened, err := NewCatalog(state)
	if err != nil {
		t.Fatal(err)
	}
	applied, err = reopened.ApplyCover(context.Background(), dir, initial.ID, "4:3", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	embedded, mediaType := embeddedMP3Artwork(f, info.Size())
	frame, err := jpeg.Decode(bytes.NewReader(embedded))
	if err != nil || mediaType != "image/jpeg" || frame.Bounds().Dx() != 32 || frame.Bounds().Dy() != 24 {
		t.Fatalf("new ratio did not use original source: %v, %s, %v", frame, mediaType, err)
	}
	if current := requireSong(t, reopened, dir); current.CoverRatio != "4:3" || current.CoverURL != applied.CoverURL {
		t.Fatalf("cover state lost after saving: %+v", current)
	}
	if _, err := reopened.ApplyCover(context.Background(), dir, initial.ID, "0:2", wide, false); !errors.Is(err, ErrInvalidRatio) {
		t.Fatalf("bad ratio accepted: %v", err)
	}
	if _, err := reopened.ApplyCover(context.Background(), dir, initial.ID, "4:3", []byte("not an image"), false); !errors.Is(err, ErrInvalidCover) {
		t.Fatalf("bad image accepted: %v", err)
	}
}

type coverRoundTrip func(*http.Request) (*http.Response, error)

func (f coverRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestCoverSearchAndRemoteInputUseAllowedImageDomains(t *testing.T) {
	catalog, _, dir := catalogFixture(t)
	file := testSongFile(t, dir, "example.mp3", "fixture")
	if err := catalog.RecordDownload(dir, HistoryEntry{
		OutputPath: file, URL: "https://youtu.be/abcdefghijk", VideoID: "abcdefghijk",
		Title: "Local song", ThumbnailURL: "https://i.ytimg.com/vi/abcdefghijk/hqdefault.jpg",
	}); err != nil {
		t.Fatal(err)
	}
	song := requireSong(t, catalog, dir)
	fixtures := t.TempDir()
	fake := "#!/bin/sh\nprintf '%s' '{\"entries\":[{\"id\":\"zyxwvutsrqp\",\"title\":\"Second image\"}]}'\n"
	if err := os.WriteFile(filepath.Join(fixtures, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fixtures+string(os.PathListSeparator)+os.Getenv("PATH"))
	record, err := catalog.song(dir, song.ID)
	if err != nil {
		t.Fatal(err)
	}
	results, err := searchSongCovers(context.Background(), record, "")
	if err != nil || len(results.Candidates) != 3 || !strings.Contains(results.Candidates[2].URL, "zyxwvutsrqp") {
		t.Fatalf("want local and remote candidates, got %+v, %v", results, err)
	}

	transport := coverHTTPClient.Transport
	t.Cleanup(func() { coverHTTPClient.Transport = transport })
	image := testCoverPNG(t, 4, 4)
	calls := 0
	coverHTTPClient.Transport = coverRoundTrip(func(request *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(image))}, nil
	})
	for _, raw := range []string{"http://i.ytimg.com/a", "https://i.ytimg.com.evil.example/a",
		"https://127.0.0.1/local", "https://user@i.ytimg.com/a", "https://i.ytimg.com:81/a"} {
		if _, err := fetchCover(context.Background(), raw); !errors.Is(err, ErrInvalidCover) {
			t.Errorf("unsupported source accepted: %s", raw)
		}
	}
	if calls != 0 {
		t.Fatalf("blocked images made %d requests", calls)
	}
	imageURL := results.Candidates[0].URL
	data, err := fetchCover(context.Background(), imageURL)
	if err != nil || !bytes.Equal(data, image) || calls != 1 {
		t.Fatalf("allowed image not returned: %v, calls=%d", err, calls)
	}
	target, _ := url.Parse("https://example.com/not-allowed")
	if e := coverHTTPClient.CheckRedirect(&http.Request{URL: target}, nil); e == nil {
		t.Fatal("redirect to an unapproved host accepted")
	}
}

func TestCoverHTTPAcceptsMultipartAndRejectsIncorrectImage(t *testing.T) {
	requireMediaTools(t)
	catalog, state, dir := catalogFixture(t)
	testSongFile(t, dir, "test.mp3", "fixture")
	song := requireSong(t, catalog, dir)
	settings, err := NewSettingsStore(state, Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{Catalog: catalog, Settings: settings}
	upload := func(filename string, data []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		field, err := form.CreateFormFile("image", filename)
		if err != nil {
			t.Fatal(err)
		}
		field.Write(data)
		form.WriteField("ratio", "16:9")
		form.Close()
		request := httptest.NewRequest(http.MethodPut, "/api/songs/"+song.ID+"/cover", &body)
		request.SetPathValue("id", song.ID)
		request.Header.Set("Content-Type", form.FormDataContentType())
		response := httptest.NewRecorder()
		server.HandleCoverApply(response, request)
		return response
	}
	bad := upload("graphic.png", []byte("not a PNG"))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid file accepted: %d %s", bad.Code, bad.Body)
	}
	good := upload("filename.txt", testCoverPNG(t, 32, 18))
	if good.Code != http.StatusOK {
		t.Fatalf("valid image rejected: %d %s", good.Code, good.Body)
	}
	var update Song
	if err := json.Unmarshal(good.Body.Bytes(), &update); err != nil || update.CoverRatio != "16:9" || update.CoverURL == "" {
		t.Fatalf("wrong cover response: %+v, %v", update, err)
	}
}

func TestCoverCropDoesNotUpscaleOrAddPadding(t *testing.T) {
	requireMediaTools(t)
	picture := testCoverPNG(t, 900, 1400)
	res, err := cropCover(context.Background(), picture, 3, 4)
	if err != nil {
		t.Fatal(err)
	}
	dimensions, err := jpeg.DecodeConfig(bytes.NewReader(res))
	if err != nil || dimensions.Width != 900 || dimensions.Height != 1200 {
		t.Fatalf("wrong crop dimensions: %+v (%v)", dimensions, err)
	}
}
