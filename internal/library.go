package internal

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dhowden/tag"
)

type libraryTrack struct {
	File    string    `json:"file"`
	Title   string    `json:"title"`
	Format  string    `json:"format"`
	AddedAt time.Time `json:"addedAt"`
}

var audioTypes = map[string]string{
	".aac":  "audio/aac",
	".flac": "audio/flac",
	".m4a":  "audio/mp4",
	".mp3":  "audio/mpeg",
	".mp4":  "video/mp4",
	".webm": "video/webm",
	".oga":  "audio/ogg",
	".ogg":  "audio/ogg",
	".opus": "audio/ogg",
	".wav":  "audio/wav",
}

func (s *Server) HandleLibrary(w http.ResponseWriter, r *http.Request) {
	if s.Catalog != nil {
		var history []HistoryEntry
		if s.History != nil {
			history = s.History.GetAll()
		}
		songs, err := s.Catalog.Songs(s.Settings.Get().OutputDir, history)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "folder_missing"})
			return
		}
		writeJSON(w, http.StatusOK, songs)
		return
	}
	root, err := os.OpenRoot(s.Settings.Get().OutputDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot open music folder")
		return
	}
	defer root.Close()

	files, _, err := musicFiles(root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot read music folder")
		return
	}
	tracks := make([]libraryTrack, 0)
	for _, item := range files {
		name := item.name
		ext := filepath.Ext(name)
		format := strings.ToLower(ext)
		if !validCatalogFile(name) {
			continue
		}
		info, err := item.entry.Info()
		if err != nil || info.Size() == 0 {
			continue
		}
		tracks = append(tracks, libraryTrack{
			File: name, Title: strings.TrimSuffix(path.Base(name), ext),
			Format: strings.TrimPrefix(format, "."), AddedAt: info.ModTime(),
		})
	}
	sort.SliceStable(tracks, func(i, j int) bool {
		return tracks[i].AddedAt.After(tracks[j].AddedAt)
	})
	writeJSON(w, http.StatusOK, tracks)
}

func (s *Server) openLibraryTrack(name string) (*os.File, os.FileInfo, error) {
	if !validCatalogFile(name) {
		return nil, nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(s.Settings.Get().OutputDir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, os.ErrNotExist
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, os.ErrNotExist
	}
	return file, info, nil
}

func (s *Server) HandleAudio(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("file")
	// The ID still finds a song that was moved after the page loaded it.
	if id := r.URL.Query().Get("id"); id != "" && s.Catalog != nil {
		if record, err := s.Catalog.song(s.Settings.Get().OutputDir, id); err == nil {
			name = record.File
		}
	}
	file, info, err := s.openLibraryTrack(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", audioTypes[strings.ToLower(filepath.Ext(name))])
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, info.ModTime(), file)
}

var artworkSlots = make(chan struct{}, 4)

func embeddedMP3Artwork(file *os.File, size int64) ([]byte, string) {
	metadata, err := readID3Tags(file, size, 8<<20)
	if err != nil || metadata.Picture() == nil {
		return nil, ""
	}
	data := metadata.Picture().Data
	contentType := http.DetectContentType(data)
	switch contentType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return data, contentType
	}
	return nil, ""
}

func syncsafeSize(value []byte) int {
	size := 0
	for _, part := range value {
		if part&0x80 != 0 {
			return -1
		}
		size = size<<7 | int(part)
	}
	return size
}

// ID3 frames can declare their own lengths. Verify those lengths before
// passing local media metadata to the decoder, which allocates per frame.
func readID3Tags(file *os.File, size int64, limit int) (tag.Metadata, error) {
	var header [10]byte
	if _, err := file.ReadAt(header[:], 0); err != nil || string(header[:3]) != "ID3" ||
		header[3] < 2 || header[3] > 4 || header[5] != 0 {
		return nil, tag.ErrNoTagsFound
	}
	tagSize := syncsafeSize(header[6:10])
	if tagSize < 0 || tagSize > limit || int64(tagSize+len(header)) > size {
		return nil, tag.ErrNoTagsFound
	}
	frameHeader := 10
	if header[3] == 2 {
		frameHeader = 6
	}
	end := 10 + tagSize
	for offset := 10; offset+frameHeader <= end; {
		var frame [10]byte
		if _, err := file.ReadAt(frame[:frameHeader], int64(offset)); err != nil {
			return nil, err
		}
		if frame[0] == 0 {
			break
		}
		var frameSize int
		switch header[3] {
		case 2:
			frameSize = int(frame[3])<<16 | int(frame[4])<<8 | int(frame[5])
		case 3:
			frameSize = int(binary.BigEndian.Uint32(frame[4:8]))
		case 4:
			frameSize = syncsafeSize(frame[4:8])
		}
		if frameSize < 0 || frameSize > end-offset-frameHeader || frameHeader == 10 && frame[9] != 0 {
			return nil, tag.ErrNoTagsFound
		}
		offset += frameHeader + frameSize
	}
	return tag.ReadFrom(io.NewSectionReader(file, 0, int64(end)))
}

func (s *Server) HandleArtwork(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("file")
	if s.Catalog != nil {
		dir := s.Settings.Get().OutputDir
		id := r.URL.Query().Get("id")
		if id != "" {
			if s.Catalog.serveCover(w, r, dir, id) {
				return
			}
			record, err := s.Catalog.song(dir, id)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			name = record.File
		}
	}
	file, info, err := s.openLibraryTrack(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	select {
	case artworkSlots <- struct{}{}:
		defer func() { <-artworkSlots }()
	case <-ctx.Done():
		http.Error(w, "artwork temporarily unavailable", http.StatusServiceUnavailable)
		return
	}

	if strings.EqualFold(filepath.Ext(file.Name()), ".mp3") {
		if data, contentType := embeddedMP3Artwork(file, info.Size()); len(data) > 0 {
			serveArtwork(w, r, info.ModTime(), data, contentType)
			return
		}
	}

	// Restrict FFmpeg to the already-open library file and the output pipe.
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-protocol_whitelist", "pipe",
		"-i", "pipe:0", "-map", "0:v:0", "-frames:v", "1",
		"-vf", "scale=320:320:force_original_aspect_ratio=decrease:force_divisible_by=2",
		"-c:v", "mjpeg", "-threads", "1", "-f", "image2pipe", "pipe:1")
	cmd.Stdin = file
	cover, err := cmd.Output()
	if err != nil || len(cover) == 0 {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			http.Error(w, "artwork temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
		return
	}
	serveArtwork(w, r, info.ModTime(), cover, "image/jpeg")
}

func serveArtwork(w http.ResponseWriter, r *http.Request, modified time.Time, cover []byte, contentType string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "artwork", modified, bytes.NewReader(cover))
}
