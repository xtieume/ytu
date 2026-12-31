package internal

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// VideoMeta holds metadata fetched from yt-dlp.
type VideoMeta struct {
	Title         string `json:"title"`
	Channel       string `json:"channel"`
	ThumbnailURL  string `json:"thumbnailUrl"`
	Duration      int    `json:"duration"`
	ID            string `json:"id"`
	WebpageURL    string `json:"webpageUrl"`
	IsLive        bool   `json:"isLive"`
	SourceKbps    int    `json:"sourceKbps,omitempty"`
	AlreadyExists bool   `json:"alreadyExists"`
}

type ytdlpMeta struct {
	Title        string  `json:"title"`
	Channel      string  `json:"channel"`
	Uploader     string  `json:"uploader"`
	Thumbnail    string  `json:"thumbnail"`
	Duration     float64 `json:"duration"`
	ID           string  `json:"id"`
	IsLive       bool    `json:"is_live"`
	LiveStatus   string  `json:"live_status"`
	AudioBitrate float64 `json:"abr"`
	Availability string  `json:"availability"`
	Thumbnails   []struct {
		URL string `json:"url"`
	} `json:"thumbnails"`
}

func FetchMetadata(raw string) (*VideoMeta, error) {
	return FetchMetadataContext(context.Background(), raw)
}

// A small ARM server needs about 25 seconds to solve YouTube's player challenge.
const lookupTimeout = 60 * time.Second

func FetchMetadataContext(parent context.Context, raw string) (*VideoMeta, error) {
	link, err := ParseYouTubeURL(raw)
	if err != nil {
		return nil, err
	}
	if link.VideoID == "" {
		return nil, downloadFailure("playlist", "This link opens a playlist.", false)
	}
	ctx, cancel := context.WithTimeout(parent, lookupTimeout)
	defer cancel()
	cmd := downloaderCommand(ctx, "--dump-json", "--no-playlist", "--", link.VideoURL())
	out, err := cmd.Output()
	if err != nil {
		return nil, classifyDownloadError(ctx, err, stderrOf(err))
	}
	var meta ytdlpMeta
	if err := json.Unmarshal(out, &meta); err != nil || meta.ID != link.VideoID {
		return nil, structuredDownloadError(fmt.Errorf("invalid yt-dlp video metadata: %v", err))
	}
	if meta.IsLive || meta.LiveStatus == "is_live" || meta.LiveStatus == "is_upcoming" {
		return nil, downloadFailure("live", "Wait until this video finishes streaming.", false)
	}
	if meta.Channel == "" {
		meta.Channel = meta.Uploader
	}
	return &VideoMeta{
		ID: meta.ID, Title: meta.Title, Channel: meta.Channel, ThumbnailURL: meta.Thumbnail,
		Duration: int(meta.Duration), WebpageURL: link.VideoURL(), SourceKbps: int(meta.AudioBitrate),
	}, nil
}

// PlaylistItem is one item from a flat playlist dump.
type PlaylistItem struct {
	Index     int    `json:"index"`
	ID        string `json:"id"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Duration  int    `json:"duration"`
	Thumb     string `json:"thumbnail"`
	Exists    bool   `json:"alreadyExists"`
	ErrorCode string `json:"errorCode,omitempty"`
}

func FetchPlaylist(raw string) ([]PlaylistItem, error) {
	return FetchPlaylistContext(context.Background(), raw)
}

func FetchPlaylistContext(parent context.Context, raw string) ([]PlaylistItem, error) {
	link, err := ParseYouTubeURL(raw)
	if err != nil {
		return nil, err
	}
	if link.PlaylistID == "" {
		return nil, downloadFailure("invalid_link", "Use a YouTube playlist link.", false)
	}
	ctx, cancel := context.WithTimeout(parent, lookupTimeout)
	defer cancel()
	cmd := downloaderCommand(ctx, "--flat-playlist", "--yes-playlist", "--dump-json", "--ignore-errors", "--", link.PlaylistURL())
	out, err := cmd.Output()
	if err != nil && (ctx.Err() != nil || len(out) == 0) {
		return nil, classifyDownloadError(ctx, err, stderrOf(err))
	}
	items := make([]PlaylistItem, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var entry ytdlpMeta
		if line == "" || json.Unmarshal([]byte(line), &entry) != nil {
			continue
		}
		item := PlaylistItem{
			Index: len(items) + 1, ID: entry.ID, Title: entry.Title,
			Duration: int(entry.Duration), Thumb: entry.Thumbnail,
		}
		if videoIDPattern.MatchString(entry.ID) {
			item.URL = (YouTubeLink{VideoID: entry.ID}).VideoURL()
		} else {
			item.ErrorCode = "removed"
		}
		if entry.Availability == "private" || entry.Title == "[Private video]" {
			item.ErrorCode = "private"
		} else if entry.Title == "[Deleted video]" {
			item.ErrorCode = "removed"
		}
		if item.Thumb == "" && len(entry.Thumbnails) > 0 {
			item.Thumb = entry.Thumbnails[len(entry.Thumbnails)-1].URL
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, downloadFailure("empty_playlist", "This playlist has no downloadable videos.", false)
	}
	return items, nil
}

// BuildYtdlpArgs builds the yt-dlp argument list from a job.
func BuildYtdlpArgs(job *Job, outputDir string) []string {
	args := []string{
		"--no-playlist",
		"--newline", "--progress", "--retries", "0", "--fragment-retries", "0", "--socket-timeout", "12", "--print", "after_move:__YTU_FILE__%(filepath)s",
		"-o", filepath.Join(outputDir, "%(title).160B.%(ext)s"),
	}

	switch job.Format {
	case "mp3":
		args = append(args, "--extract-audio", "--audio-format", "mp3")
		switch job.Quality {
		case "320k":
			args = append(args, "--audio-quality", "320K")
		case "192k":
			args = append(args, "--audio-quality", "192K")
		default: // 128k
			args = append(args, "--audio-quality", "128K")
		}
	case "mp4":
		switch job.Quality {
		case "1080p":
			args = append(args, "-f", "bestvideo[height<=1080][ext=mp4]+bestaudio[ext=m4a]/best[height<=1080][ext=mp4]/best")
		case "720p":
			args = append(args, "-f", "bestvideo[height<=720][ext=mp4]+bestaudio[ext=m4a]/best[height<=720][ext=mp4]/best")
		default:
			args = append(args, "-f", "bestvideo[ext=mp4]+bestaudio[ext=m4a]/best[ext=mp4]/best")
		}
	case "webm":
		switch job.Quality {
		case "1080p":
			args = append(args, "-f", "bestvideo[height<=1080][ext=webm]+bestaudio[ext=webm]/best[height<=1080]")
		case "720p":
			args = append(args, "-f", "bestvideo[height<=720][ext=webm]+bestaudio[ext=webm]/best[height<=720]")
		default:
			args = append(args, "-f", "bestvideo[ext=webm]+bestaudio[ext=webm]/best")
		}
	}

	args = append(args, "--", job.URL)
	return args
}

// progressRe matches yt-dlp progress lines.
var progressRe = regexp.MustCompile(`\[download\]\s+([\d.]+)%\s+of\s+[\d.~]+\w+\s+at\s+([\S]+)\s+ETA\s+(\S+)`)

// ParseProgress extracts percent/speed/ETA from a yt-dlp output line.
func ParseProgress(line string) (percent float64, speed, eta string, ok bool) {
	m := progressRe.FindStringSubmatch(line)
	if m == nil {
		return
	}
	p, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return
	}
	return p, m[2], m[3], true
}

// RunDownload writes all temporary and finished outputs under stagingDir.
func RunDownload(ctx context.Context, job *Job, stagingDir string, progressFn func(percent float64, speed, eta string), converting func(), embed bool) (string, error) {
	args := BuildYtdlpArgs(job, stagingDir)
	if job.Format == "mp4" || job.Format == "webm" {
		if HasFFmpeg() {
			args = append([]string{"--merge-output-format", job.Format, "--remux-video", job.Format}, args...)
		} else {
			for i, argument := range args {
				if argument == "-f" && i+1 < len(args) {
					height := ""
					switch job.Quality {
					case "720p":
						height = "[height<=720]"
					case "1080p":
						height = "[height<=1080]"
					}
					args[i+1] = "best[ext=" + job.Format + "]" + height
					break
				}
			}
		}
	}
	if embed {
		args = append([]string{"--embed-thumbnail"}, args...)
	}
	cmd := downloaderCommand(ctx, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	var stderr limitedDiagnostic
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", classifyDownloadError(ctx, err, "")
	}
	var outputPath string
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if p, sp, e, ok := ParseProgress(line); ok {
			progressFn(p, sp, e)
		}
		if strings.HasPrefix(line, "[ExtractAudio]") || strings.HasPrefix(line, "[Merger]") ||
			strings.HasPrefix(line, "[EmbedThumbnail]") || strings.HasPrefix(line, "[VideoRemuxer]") {
			converting()
		}
		if actual, ok := strings.CutPrefix(line, "__YTU_FILE__"); ok {
			outputPath = actual
		}
	}
	if scanner.Err() != nil {
		_ = cmd.Cancel()
	}
	if err := cmd.Wait(); err != nil {
		return "", classifyDownloadError(ctx, err, stderr.text)
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if outputPath == "" {
		return "", downloadFailure("invalid_media", "The download did not produce a file.", false)
	}
	return outputPath, nil
}

type limitedDiagnostic struct{ text string }

func (d *limitedDiagnostic) Write(data []byte) (int, error) {
	const limit = 16 * 1024
	d.text += string(data)
	if len(d.text) > limit {
		d.text = d.text[len(d.text)-limit:]
	}
	return len(data), nil
}

func stderrOf(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(exit.Stderr)
	}
	return ""
}
