package internal

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type youTubeMatch struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Duration float64 `json:"duration"`
}

func searchYouTube(ctx context.Context, query string) ([]youTubeMatch, error) {
	data, err := exec.CommandContext(ctx, "yt-dlp", "--ignore-config", "--skip-download", "--flat-playlist",
		"--dump-single-json", "--", "ytsearch5:"+query).Output()
	if err != nil {
		return nil, classifyDownloadError(ctx, err, stderrOf(err))
	}
	var found struct {
		Entries []youTubeMatch `json:"entries"`
	}
	err = json.Unmarshal(data, &found)
	return slices.DeleteFunc(found.Entries, func(item youTubeMatch) bool { return !videoIDPattern.MatchString(item.ID) }), err
}

func titleWords(title string) []string {
	return strings.FieldsFunc(syncName(title), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) })
}

// bestMatch returns the result that is the same recording as the song, or nil.
// A wrong match would replace the song, so a doubtful one does not count.
func bestMatch(title string, seconds float64, results []youTubeMatch) *youTubeMatch {
	const (
		tolerance    = 5   // Seconds. A remix or a live version differs more.
		longestTrack = 900 // Seconds. Longer videos are usually loops or albums.
	)
	wanted := titleWords(title)
	var best *youTubeMatch
	var bestScore float64
	for i, item := range results {
		if seconds > 0 && item.Duration > 0 && max(seconds-item.Duration, item.Duration-seconds) > tolerance {
			continue
		}
		if seconds <= 0 && item.Duration > longestTrack {
			continue
		}
		words := titleWords(item.Title)
		total, common := len(wanted)+len(words), 0
		for _, word := range wanted {
			if at := slices.Index(words, word); at >= 0 {
				words = slices.Delete(words, at, at+1)
				common++
			}
		}
		if common == 0 || float64(common) < 0.8*float64(len(wanted)) {
			continue
		}
		score := 2 * float64(common) / float64(total)
		// Without a length to compare, the titles must be close to equal.
		if (seconds <= 0 || item.Duration <= 0) && score < 0.8 {
			continue
		}
		if score > bestScore {
			best, bestScore = &results[i], score
		}
	}
	return best
}

func audioSeconds(ctx context.Context, filename string) float64 {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file",
		"-show_entries", "format=duration", "-of", "csv=p=0", filename).Output()
	if err != nil {
		return 0
	}
	seconds, _ := strconv.ParseFloat(strings.TrimSpace(string(data)), 64)
	return seconds
}

// samePreset returns the download preset closest to the file the song has now.
func samePreset(record catalogSong, seconds float64) (format, quality string) {
	format, quality = record.Current.Type, record.Current.Quality
	if validDownloadPreset(format, quality) {
		return format, quality
	}
	if format == "mp4" || format == "webm" {
		return format, "best"
	}
	if seconds <= 0 || record.Bytes <= 0 {
		return "mp3", ""
	}
	switch kbps := float64(record.Bytes) / 125 / seconds; {
	case kbps < 160:
		return "mp3", "128k"
	case kbps < 240:
		return "mp3", "192k"
	}
	return "mp3", "320k"
}

// redownloadSame gets a fresh copy of a song: from its own link, or from a
// YouTube search by name when it has no link or its video is gone.
func (s *Server) redownloadSame(w http.ResponseWriter, r *http.Request, dir string, record catalogSong) {
	ctx, cancel := context.WithTimeout(r.Context(), lookupTimeout)
	defer cancel()
	seconds := float64(record.Seconds)
	if seconds <= 0 && !record.FileMissing {
		seconds = audioSeconds(ctx, filepath.Join(dir, record.File))
	}
	gone := slices.ContainsFunc(s.Queue.GetAll(), func(job *Job) bool {
		job.mu.Lock()
		defer job.mu.Unlock()
		return job.SongID == record.ID && job.VideoID == record.VideoID &&
			slices.Contains([]string{"removed", "private", "members_only", "age_restricted", "region_blocked"}, job.ErrorCode)
	})
	job := &Job{URL: record.SourceURL, Title: record.Title, SongID: record.ID, Refresh: true}
	job.Format, job.Quality = samePreset(record, seconds)
	matched := ""
	if source, err := ParseYouTubeURL(record.SourceURL); err != nil || source.VideoID == "" || gone {
		query := record.Title
		if !strings.Contains(syncName(query), syncName(record.Artist)) {
			query += " " + record.Artist
		}
		results, err := searchYouTube(ctx, query)
		if err != nil {
			writeDownloadError(w, err)
			return
		}
		if gone {
			results = slices.DeleteFunc(results, func(item youTubeMatch) bool { return item.ID == record.VideoID })
		}
		match := bestMatch(record.Title, seconds, results)
		if match == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"code": "song_not_found"})
			return
		}
		job.URL, matched = YouTubeLink{VideoID: match.ID}.VideoURL(), match.Title
	}
	if err := s.EnqueueDownload(job); err != nil {
		writeDownloadError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"job": job, "match": matched})
}
