package internal

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

type YouTubeLink struct {
	VideoID    string
	PlaylistID string
}

var videoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
var playlistIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{2,100}$`)

func (link YouTubeLink) VideoURL() string {
	return "https://www.youtube.com/watch?v=" + link.VideoID
}

func (link YouTubeLink) PlaylistURL() string {
	return "https://www.youtube.com/playlist?list=" + link.PlaylistID
}

// ParseYouTubeURL accepts direct video and playlist URLs on known YouTube hosts.
func ParseYouTubeURL(raw string) (YouTubeLink, error) {
	bad := downloadFailure("invalid_link", "Use a YouTube video or playlist link.", false)
	input := strings.TrimSpace(raw)
	if input == "" || len(input) > 4096 {
		return YouTubeLink{}, bad
	}
	if !strings.Contains(input, "://") {
		input = "https://" + input
	}
	parsed, err := url.Parse(input)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || parsed.Port() != "" {
		return YouTubeLink{}, bad
	}

	host := strings.ToLower(parsed.Hostname())
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return YouTubeLink{}, bad
	}
	link := YouTubeLink{PlaylistID: query.Get("list")}
	switch host {
	case "youtu.be":
		if len(segments) != 1 {
			return YouTubeLink{}, bad
		}
		link.VideoID = segments[0]
		if link.VideoID == "" {
			return YouTubeLink{}, bad
		}
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com":
		switch {
		case len(segments) == 1 && segments[0] == "watch":
			link.VideoID = query.Get("v")
		case len(segments) == 1 && segments[0] == "playlist":
			if link.PlaylistID == "" {
				return YouTubeLink{}, bad
			}
		case len(segments) == 2 && (segments[0] == "shorts" || segments[0] == "live" || segments[0] == "embed"):
			link.VideoID = segments[1]
		default:
			return YouTubeLink{}, bad
		}
	default:
		return YouTubeLink{}, bad
	}
	if (link.VideoID == "" && link.PlaylistID == "") ||
		(link.VideoID != "" && !videoIDPattern.MatchString(link.VideoID)) ||
		(link.PlaylistID != "" && !playlistIDPattern.MatchString(link.PlaylistID)) {
		return YouTubeLink{}, bad
	}
	return link, nil
}

type DownloadError struct {
	Code      string
	Message   string
	Retryable bool
	Detail    string // What the downloader itself reported.
	cause     error
}

func (err *DownloadError) Error() string { return err.Message }
func (err *DownloadError) Unwrap() error { return err.cause }

func downloadFailure(code, message string, retryable bool) *DownloadError {
	return &DownloadError{Code: code, Message: message, Retryable: retryable}
}

func structuredDownloadError(err error) *DownloadError {
	var known *DownloadError
	if errors.As(err, &known) {
		return known
	}
	failure := downloadFailure("unknown", "Could not finish the download.", false)
	failure.cause = err
	failure.Detail = downloaderReport(err.Error())
	return failure
}

// downloaderReport keeps yt-dlp's ERROR lines, or the end of the output without any.
func downloaderReport(output string) string {
	const limit = 2000
	output = strings.ToValidUTF8(strings.TrimSpace(output), "")
	var failures []string
	for line := range strings.Lines(output) {
		if message, found := strings.CutPrefix(strings.TrimSpace(line), "ERROR: "); found {
			failures = append(failures, message)
		}
	}
	if len(failures) > 0 {
		output = strings.Join(failures, "\n")
	}
	if text := []rune(output); len(text) > limit {
		output = string(text[len(text)-limit:])
	}
	return output
}

func classifyDownloadError(ctx context.Context, raw error, detail string) error {
	var failure *DownloadError
	content := strings.ToLower(detail)
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		failure = downloadFailure("canceled", "Download canceled.", false)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		failure = downloadFailure("network", "The request timed out. Try again.", true)
	case (errors.Is(raw, os.ErrNotExist) || errors.Is(raw, exec.ErrNotFound)) && detail == "":
		failure = downloadFailure("missing_ytdlp", "The server needs yt-dlp.", false)
	case strings.Contains(content, "no space left") || strings.Contains(content, "disk full"):
		failure = downloadFailure("disk_full", "There is not enough space in the music folder.", true)
	case strings.Contains(content, "members-only") || strings.Contains(content, "join this channel"):
		failure = downloadFailure("members_only", "This video is for channel members only.", false)
	case strings.Contains(content, "private video") || strings.Contains(content, "this video is private"):
		failure = downloadFailure("private", "This video is private.", false)
	case strings.Contains(content, "removed") || strings.Contains(content, "deleted") ||
		strings.Contains(content, "video unavailable"):
		failure = downloadFailure("removed", "This video is no longer available.", false)
	case strings.Contains(content, "age-restricted") || strings.Contains(content, "confirm your age"):
		failure = downloadFailure("age_restricted", "This video has an age restriction.", false)
	case strings.Contains(content, "not available in your country") || strings.Contains(content, "geo-restricted"):
		failure = downloadFailure("region_blocked", "This video is unavailable in the server's region.", false)
	case strings.Contains(content, "live event") || strings.Contains(content, "live stream") ||
		strings.Contains(content, "premiere"):
		failure = downloadFailure("live", "Wait until this video finishes streaming.", false)
	case strings.Contains(content, "ffmpeg not found") || strings.Contains(content, "ffprobe and ffmpeg not found"):
		failure = downloadFailure("missing_ffmpeg", "The server needs FFmpeg for this format.", false)
	case strings.Contains(content, "timed out") || strings.Contains(content, "timeout") ||
		strings.Contains(content, "network") || strings.Contains(content, "temporary failure") ||
		strings.Contains(content, "unable to download webpage") || strings.Contains(content, "connection") ||
		strings.Contains(content, "http error 429") || strings.Contains(content, "http error 5"):
		failure = downloadFailure("network", "Could not reach YouTube. Try again.", true)
	case strings.Contains(content, "unsupported url"):
		failure = downloadFailure("invalid_link", "Use a YouTube video or playlist link.", false)
	default:
		failure = downloadFailure("unknown", "Could not read this video.", false)
	}
	failure.cause = fmt.Errorf("%w: %s", raw, detail)
	if failure.Detail = downloaderReport(detail); failure.Detail == "" {
		failure.Detail = raw.Error()
	}
	return failure
}
