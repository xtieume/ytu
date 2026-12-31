package internal

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

type storageFolder struct {
	Path        string   `json:"path"`
	Relative    string   `json:"relative"`
	DisplayPath string   `json:"displayPath"`
	Directories []string `json:"directories"`
}

func storageDisplayPath(root, label, selected string) string {
	if label == "" {
		return selected
	}
	relative, err := filepath.Rel(root, selected)
	if err != nil || !filepath.IsLocal(relative) {
		return selected
	}
	return filepath.Join(label, relative)
}

func (s *Server) HandleFolders(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var root, label, selected string
	cfg := s.Settings.Get()
	switch query.Get("kind") {
	case "downloads":
		root, label, selected = s.OutputRoot, s.OutputLabel, cfg.OutputDir
	case "logs":
		root, selected = s.LogRoot, cfg.LogDir
	default:
		writeError(w, http.StatusBadRequest, "invalid folder type")
		return
	}
	if root == "" {
		writeError(w, http.StatusNotFound, "storage root unavailable")
		return
	}
	relative := query.Get("path")
	if relative == "" {
		relative = "."
		if current, err := filepath.Rel(root, selected); err == nil && filepath.IsLocal(current) {
			relative = filepath.ToSlash(current)
		}
	}
	if !fs.ValidPath(relative) ||
		strings.Contains(relative, "\\") ||
		!filepath.IsLocal(filepath.FromSlash(relative)) {
		writeError(w, http.StatusBadRequest, "invalid folder path")
		return
	}
	boundary, err := os.OpenRoot(root)
	if err != nil {
		writeError(w, http.StatusNotFound, "storage root unavailable")
		return
	}
	defer boundary.Close()

	for part := relative; part != "."; part = path.Dir(part) {
		info, err := boundary.Lstat(filepath.FromSlash(part))
		if err != nil || !info.IsDir() {
			writeError(w, http.StatusNotFound, "folder unavailable")
			return
		}
	}
	entries, err := fs.ReadDir(boundary.FS(), relative)
	if err != nil {
		writeError(w, http.StatusNotFound, "folder unavailable")
		return
	}

	directories := make([]string, 0)
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			directories = append(directories, entry.Name())
		}
	}
	folder := filepath.Join(root, filepath.FromSlash(relative))
	writeJSON(w, http.StatusOK, storageFolder{
		Path: folder, Relative: relative, DisplayPath: storageDisplayPath(root, label, folder),
		Directories: directories,
	})
}

func checkStorageFolder(root, target string) error {
	if root == "" || target == "" || !filepath.IsAbs(target) {
		return fmt.Errorf("invalid folder path")
	}
	relative, err := filepath.Rel(root, target)
	if err != nil || !filepath.IsLocal(relative) {
		return fmt.Errorf("folder is outside the storage root")
	}
	boundary, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("storage root unavailable")
	}
	defer boundary.Close()
	for part := relative; part != "."; part = filepath.Dir(part) {
		info, err := boundary.Lstat(part)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("folder unavailable")
		}
	}
	name := filepath.Join(relative, fmt.Sprintf(".ytu-write-%d", time.Now().UnixNano()))
	file, err := boundary.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("folder is not writable")
	}
	closeErr := file.Close()
	removeErr := boundary.Remove(name)
	if closeErr != nil || removeErr != nil {
		return fmt.Errorf("folder is not writable")
	}
	return nil
}

func (s *Server) validateSettingsFolders(patch SettingsPatch) error {
	if patch.OutputDir != "" {
		if err := checkStorageFolder(s.OutputRoot, patch.OutputDir); err != nil {
			return err
		}
	}
	if patch.LogDir != "" {
		return checkStorageFolder(s.LogRoot, patch.LogDir)
	}
	return nil
}

func (s *Server) HandleCheckFolder(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Kind string `json:"kind"`
		Path string `json:"path"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&request) != nil {
		writeError(w, http.StatusBadRequest, "invalid folder request")
		return
	}
	var root string
	switch request.Kind {
	case "downloads":
		root = s.OutputRoot
	case "logs":
		root = s.LogRoot
	default:
		writeError(w, http.StatusBadRequest, "invalid folder type")
		return
	}
	if err := checkStorageFolder(root, request.Path); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if request.Kind == "downloads" {
		if err := downloadStorage(request.Path); err != nil {
			writeDownloadError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"writable": true})
}
