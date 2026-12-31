package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const songTrashRetention = 30 * 24 * time.Hour

func ensureSongTrash(root *os.Root) error {
	if err := root.Mkdir(".trash", 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := root.Lstat(".trash")
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return os.ErrPermission
	}
	return nil
}

func moveSongFile(root *os.Root, source, dest string) error {
	info, err := root.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return os.ErrPermission
	}

	if err := makeMusicFolder(root, filepath.Dir(dest)); err != nil {
		return err
	}
	return claimFile(root, filepath.Join(root.Name(), source), dest)
}

// claimFile renames source to dest inside root and never replaces a file.
func claimFile(root *os.Root, source, dest string) error {
	// Claim the destination first, so replacing a file is never the fallback
	// when a restore or replacement races with a file copied from outside ytu.
	placeholder, err := root.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := placeholder.Close(); err != nil {
		root.Remove(dest)
		return err
	}
	if err := os.Rename(source, filepath.Join(root.Name(), dest)); err != nil {
		root.Remove(dest)
		return err
	}
	return nil
}

func rollbackTrash(root *os.Root, moves []trashMove, undo bool) error {
	var rollbacks []error
	for i := len(moves) - 1; i >= 0; i-- {
		move := moves[i]
		from, to := move.To, move.File
		if undo {
			from, to = to, from
		}
		if err := moveSongFile(root, from, to); err != nil {
			rollbacks = append(rollbacks, err)
		}
	}
	return errors.Join(rollbacks...)
}

func (c *Catalog) Trash(dir, id string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.index(dir)
	record, ok := index.Songs[id]
	if !ok || record.DeletedAt != nil {
		return os.ErrNotExist
	}
	if err := ensureSongTrash(root); err != nil {
		return err
	}

	var moved []trashMove
	files := []string{record.File}
	for _, version := range record.Older {
		files = append(files, version.File)
	}
	for _, file := range files {
		if !validCatalogFile(file) {
			return errors.Join(os.ErrPermission, rollbackTrash(root, moved, false))
		}
		target := filepath.Join(".trash", newCatalogID()+filepath.Ext(file))
		if err := moveSongFile(root, file, target); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return errors.Join(err, rollbackTrash(root, moved, false))
		}
		moved = append(moved, trashMove{File: file, To: target})
	}
	prior := record
	now := time.Now()
	record.DeletedAt = &now
	record.Trash = moved
	index.Songs[id] = record
	if err := c.save(); err != nil {
		index.Songs[id] = prior
		return errors.Join(err, rollbackTrash(root, moved, false))
	}
	return nil
}

// TrashFile moves one file to the trash. Its song goes with it only when no
// other version is left.
func (c *Catalog) TrashFile(dir, file string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	c.mu.Lock()
	index := c.index(dir)
	id, older := "", -1
	for key, record := range index.Songs {
		at := slices.IndexFunc(record.Older, func(version SongVersion) bool { return version.File == file })
		if record.DeletedAt == nil && (record.File == file || at >= 0) {
			id, older = key, at
			break
		}
	}
	prior, known := index.Songs[id]
	if known && len(prior.Older) == 0 {
		c.mu.Unlock()
		return c.Trash(dir, id)
	}
	defer c.mu.Unlock()
	if err := ensureSongTrash(root); err != nil {
		return err
	}
	target := filepath.Join(".trash", newCatalogID()+filepath.Ext(file))
	if err := moveSongFile(root, file, target); err != nil {
		return err
	}
	if known {
		record := prior
		record.Older = slices.Clone(prior.Older)
		if older < 0 {
			older = len(record.Older) - 1
			record.Current = record.Older[older]
			record.File, record.Format, record.Bytes = record.Current.File, record.Current.Type, record.Current.Bytes
		}
		record.Older = slices.Delete(record.Older, older, older+1)
		index.Songs[id] = record
	}
	index.Retired[target] = time.Now()
	if err := c.save(); err != nil {
		if known {
			index.Songs[id] = prior
		}
		delete(index.Retired, target)
		return errors.Join(err, moveSongFile(root, target, file))
	}
	return nil
}

// Retire schedules a file already in the trash for removal after 30 days.
func (c *Catalog) Retire(dir, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.index(dir).Retired[name] = time.Now()
	return c.save()
}

func (c *Catalog) Restore(dir, id string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.index(dir)
	record, ok := index.Songs[id]
	if !ok || record.DeletedAt == nil || time.Since(*record.DeletedAt) >= songTrashRetention {
		return os.ErrNotExist
	}
	if len(record.Trash) > 0 {
		if err := ensureSongTrash(root); err != nil {
			return err
		}
	}
	var restored []trashMove
	for _, move := range record.Trash {
		if !validCatalogFile(move.File) || filepath.Dir(move.To) != ".trash" {
			return errors.Join(os.ErrPermission, rollbackTrash(root, restored, true))
		}
		if err := moveSongFile(root, move.To, move.File); err != nil {
			if errors.Is(err, os.ErrExist) {
				err = ErrSongConflict
			}
			return errors.Join(err, rollbackTrash(root, restored, true))
		}
		restored = append(restored, move)
	}
	prior := maps.Clone(index.Songs)
	for other, current := range index.Songs {
		if current.DeletedAt != nil {
			continue
		}
		if slices.ContainsFunc(restored, func(move trashMove) bool { return move.File == current.File }) {
			delete(index.Songs, other) // The place was free, so that song lost its file.
		} else if current.File == record.File {
			index.Songs = prior
			return errors.Join(ErrSongConflict, rollbackTrash(root, restored, true))
		}
	}
	record.DeletedAt = nil
	record.Trash = nil
	index.Songs[id] = record
	if err := c.save(); err != nil {
		index.Songs = prior
		return errors.Join(err, rollbackTrash(root, restored, true))
	}
	return nil
}

func (c *Catalog) pruneTrash(root *os.Root, index *libraryIndex, now time.Time) bool {
	if len(index.Retired) == 0 {
		hasExpired := false
		for _, record := range index.Songs {
			if record.DeletedAt != nil && now.Sub(*record.DeletedAt) >= songTrashRetention {
				hasExpired = true
				break
			}
		}
		if !hasExpired {
			return false
		}
	}
	info, err := root.Lstat(".trash")
	if err != nil || !info.IsDir() {
		return false
	}
	remove := func(name string) bool {
		if filepath.Dir(name) != ".trash" || strings.HasPrefix(filepath.Base(name), ".") {
			return false
		}
		err := root.Remove(name)
		return err == nil || errors.Is(err, os.ErrNotExist)
	}
	changed := false
	for id, record := range index.Songs {
		if record.DeletedAt == nil || now.Sub(*record.DeletedAt) < songTrashRetention {
			continue
		}
		remaining := make([]trashMove, 0, len(record.Trash))
		for _, move := range record.Trash {
			if !remove(move.To) {
				remaining = append(remaining, move)
			}
		}
		if len(remaining) == 0 {
			delete(index.Songs, id)
			changed = true
		} else if len(remaining) != len(record.Trash) {
			record.Trash = remaining
			index.Songs[id] = record
			changed = true
		}
	}
	for name, deleted := range index.Retired {
		if now.Sub(deleted) >= songTrashRetention && remove(name) {
			delete(index.Retired, name)
			changed = true
		}
	}
	return changed
}

var replacementSuffix = regexp.MustCompile(`( \([0-9a-f]{8}\))+$`)

// PublishReplacement finalizes a validated, staged download. The worker calls
// this only once after the replacement has been opened successfully.
func (c *Catalog) PublishReplacement(dir string, job *Job, stagedOutputPath string, embed bool) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	stagedAbs, err := filepath.Abs(stagedOutputPath)
	if err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	staged, err := filepath.Rel(rootAbs, stagedAbs)
	if err != nil || !filepath.IsLocal(staged) || filepath.Base(staged) == staged {
		return "", os.ErrPermission
	}
	stagedFile, err := root.Lstat(staged)
	if err != nil {
		return "", err
	}
	if !stagedFile.Mode().IsRegular() || stagedFile.Size() == 0 {
		return "", fmt.Errorf("replacement is empty or unreadable")
	}
	ext := strings.ToLower(filepath.Ext(staged))
	if audioTypes[ext] == "" {
		return "", fmt.Errorf("replacement format is unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := probeReplacement(ctx, stagedAbs, ext); err != nil {
		return "", err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.index(dir)
	old, exists := index.Songs[job.SongID]
	if !exists || old.DeletedAt != nil {
		return "", os.ErrNotExist
	}
	if !validCatalogFile(old.File) {
		return "", os.ErrPermission
	}
	if !job.Refresh && old.Current.Type == job.Format && old.Current.Quality == job.Quality && old.VideoID == job.VideoID {
		if info, statErr := root.Lstat(old.File); statErr == nil && info.Mode().IsRegular() && info.Size() != 0 {
			return "", ErrSongConflict
		}
	}
	if embed && ext == ".mp3" {
		if err := c.embedReplacementCover(ctx, root, staged, old); err != nil {
			return "", err
		}
		stagedFile, err = root.Lstat(staged)
		if err != nil {
			return "", err
		}
	}

	// Keep the catalog's title stable even if the replacement's video has a
	// different title. A unique suffix prevents collisions with other songs.
	base := replacementSuffix.ReplaceAllString(strings.TrimSuffix(old.File, filepath.Ext(old.File)), "")
	name := base + " (" + newCatalogID()[:8] + ")" + ext
	if err := moveSongFile(root, staged, name); err != nil {
		return "", err
	}

	var priorFile string
	if !job.KeepOld {
		if stat, statErr := root.Lstat(old.File); statErr == nil && stat.Mode().IsRegular() {
			if err := ensureSongTrash(root); err != nil {
				return "", errors.Join(err, moveSongFile(root, name, staged))
			}
			priorFile = filepath.Join(".trash", newCatalogID()+filepath.Ext(old.File))
			if err := moveSongFile(root, old.File, priorFile); err != nil {
				return "", errors.Join(err, moveSongFile(root, name, staged))
			}
			index.Retired[priorFile] = time.Now()
		}
	}
	record := old
	record.Older = append([]SongVersion{}, old.Older...)
	if job.KeepOld {
		if stat, statErr := root.Lstat(old.File); statErr == nil && stat.Mode().IsRegular() {
			record.Older = append(record.Older, old.Current)
		}
	}
	record.File = name
	record.Format = strings.TrimPrefix(ext, ".")
	record.Current = SongVersion{File: name, Type: record.Format}
	record.setFileInfo(stagedFile)
	record.applyHistory(HistoryEntry{
		URL: job.URL, Format: job.Format, Quality: job.Quality, Artist: job.Artist,
		Seconds: job.Seconds, VideoID: job.VideoID, ThumbnailURL: job.ThumbnailURL,
	})
	if record.SourceCover == "" {
		record.SourceCover = old.SourceCover
	}
	index.Songs[job.SongID] = record
	if err := c.save(); err != nil {
		index.Songs[job.SongID] = old
		var rollback error
		if priorFile != "" {
			delete(index.Retired, priorFile)
			rollback = moveSongFile(root, priorFile, old.File)
		}
		return "", errors.Join(err, rollback, moveSongFile(root, name, staged))
	}
	return filepath.Join(dir, name), nil
}

func probeReplacement(ctx context.Context, filename, extension string) error {
	format := map[string]string{".mp3": "mp3", ".mp4": "mov", ".webm": "matroska"}[extension]
	if format == "" {
		return fmt.Errorf("unsupported replacement format")
	}
	probe := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file",
		"-f", format, "-select_streams", "a:0", "-show_entries", "stream=codec_name", "-of", "json", filename)
	data, err := probe.Output()
	if err != nil {
		return fmt.Errorf("cannot verify replacement audio: %w", err)
	}
	var result struct {
		Streams []struct {
			Codec string `json:"codec_name"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(data, &result); err != nil || len(result.Streams) != 1 || result.Streams[0].Codec == "" {
		return fmt.Errorf("replacement has no playable audio stream")
	}
	return nil
}

func (c *Catalog) embedReplacementCover(ctx context.Context, root *os.Root, staged string, old catalogSong) error {
	artwork := ""
	if old.CoverKey != "" {
		artwork = filepath.Join(c.covers, old.CoverKey+".jpg")
	} else {
		file, err := root.Open(old.File)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return err
		}
		data, _ := embeddedMP3Artwork(file, info.Size())
		file.Close()
		if len(data) == 0 {
			return nil
		}
		tmp, err := os.CreateTemp(filepath.Join(root.Name(), filepath.Dir(staged)), ".ytu-art-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		_, writeErr := tmp.Write(data)
		if err := errors.Join(writeErr, tmp.Close()); err != nil {
			return err
		}
		artwork = tmp.Name()
	}
	prepared, err := stageCoverMP3(ctx, root, staged, artwork)
	if err != nil {
		return err
	}
	defer os.Remove(prepared)
	return os.Rename(prepared, filepath.Join(root.Name(), staged))
}
