package internal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type libraryMoveFile struct {
	name string
	info fs.FileInfo
}

func migrationFiles(source *os.Root) ([]libraryMoveFile, error) {
	var files []libraryMoveFile
	add := func(name string, entry fs.DirEntry) error {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("cannot move %s safely", name)
		}
		files = append(files, libraryMoveFile{name, info})
		return nil
	}
	err := fs.WalkDir(source.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return fmt.Errorf("cannot read music folder %s", name)
		case entry.IsDir() && name != "." && hiddenFolder(entry.Name()):
			return fs.SkipDir
		case entry.IsDir() || !validCatalogFile(name):
			return nil
		}
		return add(name, entry)
	})
	if err != nil {
		return nil, err
	}
	info, err := source.Lstat(".trash")
	if errors.Is(err, fs.ErrNotExist) {
		return files, nil
	}
	if err != nil || !info.IsDir() {
		return nil, errors.New("cannot read music folder .trash")
	}
	entries, err := fs.ReadDir(source.FS(), ".trash")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if err := add(filepath.Join(".trash", entry.Name()), entry); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// removeEmptyFolders removes folders the files left behind, deepest first.
func removeEmptyFolders(root *os.Root, files []libraryMoveFile) {
	folders := make(map[string]bool)
	for _, item := range files {
		for folder := musicFolder(item.name); folder != "" && folder != ".trash"; folder = musicFolder(folder) {
			folders[folder] = true
		}
	}
	names := slices.Sorted(maps.Keys(folders))
	for _, folder := range slices.Backward(names) {
		_ = root.Remove(folder) // Fails when another program's files are still there.
	}
}

func sameMigrationFile(current, original fs.FileInfo) bool {
	return os.SameFile(current, original) && current.Size() == original.Size() &&
		current.ModTime().Equal(original.ModTime())
}

func copyMigrationFile(source, target *os.Root, item libraryMoveFile) (created bool, err error) {
	input, err := source.Open(item.name)
	if err != nil {
		return false, err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !sameMigrationFile(info, item.info) {
		return false, fmt.Errorf("source changed while moving %s", item.name)
	}
	output, err := target.OpenFile(item.name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, item.info.Mode().Perm())
	if err != nil {
		return false, err
	}
	written, copyErr := io.Copy(output, input)
	err = errors.Join(copyErr, output.Sync(), output.Close())
	if err != nil {
		return true, err
	}
	info, err = input.Stat()
	if err != nil || !sameMigrationFile(info, item.info) || written != item.info.Size() {
		return true, fmt.Errorf("source changed while moving %s", item.name)
	}
	// The library uses the time to see that a file is unchanged.
	_ = os.Chtimes(filepath.Join(target.Name(), item.name), time.Time{}, item.info.ModTime())
	return true, nil
}

func moveMusicFolder(ctx context.Context, settings *SettingsStore, catalog *Catalog, patch SettingsPatch) (retained int, err error) {
	old := settings.Get().OutputDir
	next := filepath.Clean(patch.OutputDir)
	if filepath.Clean(old) == next {
		return 0, settings.Patch(patch)
	}
	source, err := os.OpenRoot(old)
	if err != nil {
		return 0, err
	}
	defer source.Close()
	target, err := os.OpenRoot(next)
	if err != nil {
		return 0, err
	}
	defer target.Close()

	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	old = filepath.Clean(old)
	if prior := catalog.indexes[next]; prior != nil && (len(prior.Songs) > 0 || len(prior.Retired) > 0) {
		return 0, errors.New("destination already has a music catalog")
	}
	files, err := migrationFiles(source)
	if err != nil {
		return 0, err
	}
	var need uint64
	for _, item := range files {
		need += uint64(item.info.Size())
	}
	if free, known := downloadFreeBytes(next); known && need > free {
		return 0, errors.New("destination has insufficient space to move the music library")
	}
	var copied []libraryMoveFile
	committed := false
	defer func() {
		if !committed {
			for _, item := range copied {
				err = errors.Join(err, target.Remove(item.name))
			}
			removeEmptyFolders(target, copied)
		}
	}()
	for _, item := range files {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if filepath.Dir(item.name) == ".trash" {
			if err := ensureSongTrash(target); err != nil {
				return 0, err
			}
		} else if err := makeMusicFolder(target, musicFolder(item.name)); err != nil {
			return 0, err
		}
		created, err := copyMigrationFile(source, target, item)
		if created {
			copied = append(copied, item)
		}
		if err != nil {
			return 0, err
		}
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}
	prior := catalog.indexes[next]
	catalog.indexes[next] = catalog.index(old)
	if err := catalog.save(); err != nil {
		catalog.indexes[next] = prior
		return 0, err
	}
	if err := settings.Patch(patch); err != nil {
		catalog.indexes[next] = prior
		return 0, errors.Join(err, catalog.save())
	}
	committed = true
	// The source remains intact until the copies, catalog, and settings are durable.
	for _, item := range files {
		info, statErr := source.Lstat(item.name)
		if statErr != nil || !sameMigrationFile(info, item.info) || source.Remove(item.name) != nil {
			retained++
		}
	}
	removeEmptyFolders(source, files)
	delete(catalog.indexes, old)
	// The destination index was saved before the settings changed.
	// A cleanup write failure leaves an unused source index on disk.
	_ = catalog.save()
	return retained, nil
}

func (s *Server) moveFolder(r *http.Request, patch SettingsPatch) (int, error) {
	if s.Catalog == nil || patch.OutputDir == "" {
		return 0, errors.New("choose a music folder to move into")
	}
	if s.Sync != nil {
		s.Sync.mu.Lock()
		defer s.Sync.mu.Unlock()
		if s.Sync.activeLocked() != nil {
			return 0, errors.New("wait until synchronization finishes before moving the library")
		}
	}
	s.Worker.mu.Lock()
	defer s.Worker.mu.Unlock()
	if s.Worker.running > 0 {
		return 0, errors.New("wait until downloads finish before moving the library")
	}
	if err := checkStorageFolder(s.OutputRoot, s.Settings.Get().OutputDir); err != nil {
		return 0, err
	}
	return moveMusicFolder(r.Context(), s.Settings, s.Catalog, patch)
}

// SerializeLibraryMoves keeps HTTP operations from using a stale library path
// while a settings request publishes a new folder.
func SerializeLibraryMoves(next http.Handler) http.Handler {
	var gate sync.RWMutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case path == "/api/settings" && (r.Method == http.MethodPost || r.Method == http.MethodPatch):
			gate.Lock()
			defer gate.Unlock()
		case path == "/api/library", path == "/api/artwork", path == "/api/download", path == "/api/arrange", path == "/api/genres", strings.HasPrefix(path, "/api/songs/"):
			gate.RLock()
			defer gate.RUnlock()
		}
		next.ServeHTTP(w, r)
	})
}
