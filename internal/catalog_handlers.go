package internal

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
)

func catalogError(w http.ResponseWriter, err error) {
	status, code := http.StatusInternalServerError, "library_unavailable"
	switch {
	case errors.Is(err, ErrInvalidCover), errors.Is(err, ErrInvalidRatio):
		status, code = http.StatusBadRequest, "cover_invalid"
	case errors.Is(err, ErrSongConflict), errors.Is(err, os.ErrExist):
		status, code = http.StatusConflict, "song_conflict"
	case errors.Is(err, os.ErrNotExist):
		status, code = http.StatusNotFound, "song_missing"
	case errors.Is(err, os.ErrPermission):
		status, code = http.StatusForbidden, "folder_unwritable"
	}
	writeJSON(w, status, map[string]any{"code": code, "retryable": status >= 500})
}

func (s *Server) HandleSongPatch(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Liked *bool `json:"liked"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if json.NewDecoder(r.Body).Decode(&input) != nil || input.Liked == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_song_patch"})
		return
	}
	song, err := s.Catalog.SetLiked(s.Settings.Get().OutputDir, r.PathValue("id"), *input.Liked)
	if err != nil {
		catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, song)
}

func (s *Server) HandleSongDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.Catalog.Trash(s.Settings.Get().OutputDir, r.PathValue("id")); err != nil {
		catalogError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) HandleSongRestore(w http.ResponseWriter, r *http.Request) {
	if err := s.Catalog.Restore(s.Settings.Get().OutputDir, r.PathValue("id")); err != nil {
		catalogError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) HandleCoverSearch(w http.ResponseWriter, r *http.Request) {
	record, err := s.Catalog.song(s.Settings.Get().OutputDir, r.PathValue("id"))
	if err != nil {
		catalogError(w, err)
		return
	}
	result, err := searchSongCovers(r.Context(), record, strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"code": "cover_network", "retryable": true})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) HandleCoverApply(w http.ResponseWriter, r *http.Request) {
	var choice coverChoice
	var data []byte
	r.Body = http.MaxBytesReader(w, r.Body, coverUploadLimit+(64<<10))
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType == "multipart/form-data" {
		if err := r.ParseMultipartForm(coverUploadLimit + 1); err != nil {
			catalogError(w, ErrInvalidCover)
			return
		}
		defer r.MultipartForm.RemoveAll()
		choice.Ratio = r.FormValue("ratio")
		file, _, err := r.FormFile("image")
		if err != nil {
			catalogError(w, ErrInvalidCover)
			return
		}
		defer file.Close()
		data, err = io.ReadAll(io.LimitReader(file, coverUploadLimit+1))
		if err != nil || !validCoverBytes(data) {
			catalogError(w, ErrInvalidCover)
			return
		}
	} else if err := json.NewDecoder(r.Body).Decode(&choice); err != nil {
		catalogError(w, ErrInvalidCover)
		return
	}
	if choice.URL != "" {
		var err error
		data, err = fetchCover(r.Context(), choice.URL)
		if err != nil {
			if errors.Is(err, ErrInvalidCover) {
				catalogError(w, err)
			} else {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"code": "cover_network", "retryable": true})
			}
			return
		}
	}
	cfg := s.Settings.Get()
	song, err := s.Catalog.ApplyCover(r.Context(), cfg.OutputDir, r.PathValue("id"), choice.Ratio, data, cfg.EmbedThumbnail)
	if err != nil {
		catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, song)
}

func (s *Server) HandleBatchCoverSearch(w http.ResponseWriter, r *http.Request) {
	var input struct {
		IDs []string `json:"ids"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.IDs) > 1000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_cover_batch"})
		return
	}
	type batchResult struct {
		ID string `json:"id"`
		coverSearchResult
		Code string `json:"code,omitempty"`
	}
	output := make([]batchResult, 0, len(input.IDs))
	dir := s.Settings.Get().OutputDir
	for _, id := range input.IDs {
		if r.Context().Err() != nil {
			return
		}
		result := batchResult{ID: id}
		record, err := s.Catalog.song(dir, id)
		if err != nil {
			result.Code = "song_missing"
		} else if result.coverSearchResult, err = searchSongCovers(r.Context(), record, ""); err != nil {
			result.Code = "cover_network"
		}
		output = append(output, result)
	}
	writeJSON(w, http.StatusOK, output)
}

func (s *Server) HandleBatchCoverApply(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Items []coverChoice `json:"items"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Items) > 1000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_cover_batch"})
		return
	}
	type batchResult struct {
		ID   string `json:"id"`
		Song *Song  `json:"song,omitempty"`
		Code string `json:"code,omitempty"`
	}
	output := make([]batchResult, 0, len(input.Items))
	cfg := s.Settings.Get()
	for _, item := range input.Items {
		if r.Context().Err() != nil {
			return
		}
		result := batchResult{ID: item.ID}
		data, err := fetchCover(r.Context(), item.URL)
		if err == nil {
			var song Song
			song, err = s.Catalog.ApplyCover(r.Context(), cfg.OutputDir, item.ID, item.Ratio, data, cfg.EmbedThumbnail)
			if err == nil {
				result.Song = &song
			}
		}
		if err != nil {
			result.Code = "cover_apply_failed"
		}
		output = append(output, result)
	}
	writeJSON(w, http.StatusOK, output)
}

func (s *Server) HandleRedownload(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL     string `json:"url"`
		Format  string `json:"format"`
		Quality string `json:"quality"`
		KeepOld bool   `json:"keepOld"`
		Same    bool   `json:"same"` // Get the same song again, without the other fields.
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if json.NewDecoder(r.Body).Decode(&input) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_replacement"})
		return
	}
	dir := s.Settings.Get().OutputDir
	record, err := s.Catalog.song(dir, r.PathValue("id"))
	if err != nil {
		catalogError(w, err)
		return
	}
	if input.Same {
		s.redownloadSame(w, r, dir, record)
		return
	}
	if input.URL == "" {
		input.URL = record.SourceURL
	}
	source, err := ParseYouTubeURL(input.URL)
	if err != nil || source.VideoID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_link"})
		return
	}
	if !record.FileMissing && source.VideoID == record.VideoID &&
		input.Format == record.Current.Type && input.Quality == record.Current.Quality {
		catalogError(w, ErrSongConflict)
		return
	}
	job := &Job{
		URL: source.VideoURL(), Format: input.Format, Quality: input.Quality,
		Title: record.Title, SongID: record.ID, KeepOld: input.KeepOld,
	}
	if err := s.EnqueueDownload(job); err != nil {
		writeDownloadError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, job)
}
