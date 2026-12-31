package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const coverUploadLimit int64 = 10 << 20

var ErrInvalidCover = errors.New("cover must be a valid JPG, PNG or WebP image of at most 10 MB")
var ErrInvalidRatio = errors.New("cover ratio must use whole numbers from 1 through 100")

type CoverCandidate struct {
	URL    string `json:"url"`
	Title  string `json:"title"`
	Source string `json:"source"`
}

type coverSearchResult struct {
	Candidates []CoverCandidate `json:"candidates"`
	Original   bool             `json:"original"`
}

type coverChoice struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Ratio string `json:"ratio"`
}

var coverHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(request *http.Request, previous []*http.Request) error {
		if len(previous) >= 4 || !allowedCoverURL(request.URL) {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func allowedCoverURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "i.ytimg.com" || host == "img.youtube.com"
}

func validCoverBytes(data []byte) bool {
	if len(data) == 0 || int64(len(data)) > coverUploadLimit {
		return false
	}
	switch http.DetectContentType(data) {
	case "image/jpeg", "image/png", "image/webp":
		return true
	}
	return false
}

func fetchCover(ctx context.Context, raw string) ([]byte, error) {
	target, err := url.Parse(raw)
	if err != nil || !allowedCoverURL(target) {
		return nil, ErrInvalidCover
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := coverHTTPClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cover provider returned %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, coverUploadLimit+1))
	if err != nil {
		return nil, err
	}
	if !validCoverBytes(data) {
		return nil, ErrInvalidCover
	}
	return data, nil
}

func coverRatio(raw string) (int, int, error) {
	if raw == "" {
		return 1, 1, nil
	}
	left, right, ok := strings.Cut(raw, ":")
	if !ok {
		return 0, 0, ErrInvalidRatio
	}
	w, werr := strconv.Atoi(left)
	h, herr := strconv.Atoi(right)
	if werr != nil || herr != nil || w < 1 || w > 100 || h < 1 || h > 100 {
		return 0, 0, ErrInvalidRatio
	}
	return w, h, nil
}

func cropCover(ctx context.Context, original []byte, width, height int) ([]byte, error) {
	if !validCoverBytes(original) {
		return nil, ErrInvalidCover
	}
	if !HasFFmpeg() {
		return nil, fmt.Errorf("ffmpeg unavailable")
	}
	filter := fmt.Sprintf("crop=max(1\\,min(iw\\,floor(ih*%d/%d))):max(1\\,min(ih\\,floor(iw*%d/%d))):exact=1,"+
		"scale=min(iw\\,1200):min(ih\\,1200):force_original_aspect_ratio=decrease", width, height, height, width)
	command := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-xerror", "-protocol_whitelist", "pipe",
		"-max_pixels", "40000000", "-threads", "1", "-i", "pipe:0", "-frames:v", "1",
		"-vf", filter, "-c:v", "mjpeg", "-threads", "1", "-q:v", "3", "-f", "image2pipe", "pipe:1")
	command.Stdin = bytes.NewReader(original)
	data, err := command.Output()
	if err != nil || !validCoverBytes(data) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrInvalidCover
	}
	return data, nil
}

// stageCoverMP3 produces a new MP3 beside the active file without changing it.
func stageCoverMP3(ctx context.Context, root *os.Root, song, artwork string) (string, error) {
	file, err := root.Open(song)
	if err != nil {
		return "", err
	}
	defer file.Close()
	tmp, err := os.CreateTemp(filepath.Join(root.Name(), filepath.Dir(song)), ".ytu-cover-*.mp3")
	if err != nil {
		return "", err
	}
	filename := tmp.Name()
	if err := tmp.Close(); err != nil {
		os.Remove(filename)
		return "", err
	}
	command := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-v", "error", "-y",
		"-f", "mp3", "-protocol_whitelist", "pipe", "-i", "pipe:0", "-protocol_whitelist", "file", "-i", artwork,
		"-map", "0:a:0", "-map", "1:v:0", "-map_metadata", "0", "-c:a", "copy",
		"-vf", "scale=min(iw\\,1200):min(ih\\,1200):force_original_aspect_ratio=decrease", "-c:v", "mjpeg", "-threads", "1",
		"-id3v2_version", "3", "-disposition:v:0", "attached_pic",
		"-metadata:s:v", "title=Album cover", "-metadata:s:v", "comment=Cover (front)", filename)
	command.Stdin = file
	if err := command.Run(); err != nil {
		os.Remove(filename)
		return "", fmt.Errorf("could not embed artwork: %w", err)
	}
	return filename, nil
}

func (c *Catalog) ApplyCover(ctx context.Context, dir, id, ratio string, original []byte, embed bool) (Song, error) {
	w, h, err := coverRatio(ratio)
	if err != nil {
		return Song{}, err
	}
	snapshot, err := c.song(dir, id)
	if err != nil {
		return Song{}, err
	}
	if len(original) == 0 {
		if snapshot.CoverKey == "" {
			return Song{}, ErrInvalidCover
		}
		if original, err = os.ReadFile(filepath.Join(c.covers, snapshot.CoverKey+".original")); err != nil {
			return Song{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	select {
	case artworkSlots <- struct{}{}:
		defer func() { <-artworkSlots }()
	case <-ctx.Done():
		return Song{}, ctx.Err()
	}
	crop, err := cropCover(ctx, original, w, h)
	if err != nil {
		return Song{}, err
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return Song{}, err
	}
	defer root.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.index(dir)
	record, exists := index.Songs[id]
	if !exists || record.DeletedAt != nil || record.File != snapshot.File || record.CoverKey != snapshot.CoverKey {
		return Song{}, ErrSongConflict
	}
	info, fileErr := root.Lstat(record.File)
	missing := fileErr != nil || !info.Mode().IsRegular() || info.Size() == 0
	if err := os.MkdirAll(c.covers, 0o700); err != nil {
		return Song{}, err
	}

	key := newCatalogID()
	originalFile := filepath.Join(c.covers, key+".original")
	cropFile := filepath.Join(c.covers, key+".jpg")
	committed := false
	defer func() {
		if !committed {
			os.Remove(originalFile)
			os.Remove(cropFile)
		}
	}()
	if err := writeCatalogFile(originalFile, original); err != nil {
		return Song{}, err
	}
	if err := writeCatalogFile(cropFile, crop); err != nil {
		return Song{}, err
	}

	var staged string
	if embed && !missing && record.Format == "mp3" {
		staged, err = stageCoverMP3(ctx, root, record.File, cropFile)
		if err != nil {
			return Song{}, err
		}
		defer os.Remove(staged)
		updated, err := root.Lstat(record.File)
		if err != nil || !os.SameFile(info, updated) || updated.Size() != info.Size() || !updated.ModTime().Equal(info.ModTime()) {
			return Song{}, ErrSongConflict
		}
		if updated, err = os.Lstat(staged); err != nil {
			return Song{}, err
		}
		info = updated
	}

	prior := record
	if staged != "" {
		record.setFileInfo(info)
	}
	record.CoverKey = key
	record.CoverRatio = fmt.Sprintf("%d:%d", w, h)
	index.Songs[id] = record
	if err := c.save(); err != nil {
		index.Songs[id] = prior
		return Song{}, err
	}
	if staged != "" {
		if err := os.Rename(staged, filepath.Join(dir, record.File)); err != nil {
			index.Songs[id] = prior
			rollbackErr := c.save()
			// Preserve the snapshot's files if the rollback itself could not
			// be made durable. The old audio is still intact.
			committed = rollbackErr != nil
			return Song{}, errors.Join(err, rollbackErr)
		}
	}
	committed = true
	if prior.CoverKey != "" {
		os.Remove(filepath.Join(c.covers, prior.CoverKey+".original"))
		os.Remove(filepath.Join(c.covers, prior.CoverKey+".jpg"))
	}
	return record.view(missing), nil
}

func (c *Catalog) serveCover(w http.ResponseWriter, r *http.Request, dir, id string) bool {
	record, err := c.song(dir, id)
	if err != nil || record.CoverKey == "" {
		return false
	}
	file, err := os.Open(filepath.Join(c.covers, record.CoverKey+".jpg"))
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "artwork.jpg", info.ModTime(), file)
	return true
}

func searchSongCovers(ctx context.Context, record catalogSong, query string) (coverSearchResult, error) {
	result := coverSearchResult{Candidates: make([]CoverCandidate, 0), Original: record.CoverKey != ""}
	seen := make(map[string]bool)
	add := func(raw, title string) {
		u, err := url.Parse(raw)
		if raw == "" || seen[raw] || err != nil || !allowedCoverURL(u) {
			return
		}
		seen[raw] = true
		result.Candidates = append(result.Candidates, CoverCandidate{URL: raw, Title: title, Source: "YouTube"})
	}
	if query == "" || strings.EqualFold(query, record.Title) {
		add(record.SourceCover, record.Title)
		if record.VideoID != "" {
			for _, name := range []string{"hqdefault.jpg", "mqdefault.jpg"} {
				add("https://i.ytimg.com/vi/"+url.PathEscape(record.VideoID)+"/"+name, record.Title)
			}
		}
	}
	if query == "" {
		query = strings.TrimSpace(record.Title + " " + record.Artist)
	}
	if query == "" || utf8.RuneCountInString(query) > 200 {
		return result, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "yt-dlp", "--ignore-config", "--skip-download", "--flat-playlist",
		"--dump-single-json", "--", "ytsearch5:"+query)
	data, err := command.Output()
	if err != nil {
		if len(result.Candidates) > 0 {
			return result, nil
		}
		return result, fmt.Errorf("cover search unavailable: %w", err)
	}
	var matches struct {
		Entries []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &matches); err != nil {
		return result, err
	}
	for _, item := range matches.Entries {
		if parsed, err := ParseYouTubeURL("https://youtu.be/" + url.PathEscape(item.ID)); err == nil && parsed.VideoID != "" {
			add("https://i.ytimg.com/vi/"+url.PathEscape(parsed.VideoID)+"/hqdefault.jpg", item.Title)
		}
	}
	return result, nil
}
