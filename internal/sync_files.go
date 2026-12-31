package internal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func openSyncSource(dir string, source SyncVersion) (*os.File, error) {
	if !validSyncFile(source.File) || syncFileType(source.File) != source.Type {
		return nil, syncErr(400, "sync_item_invalid", false)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, syncErr(404, "music_folder_missing", false)
	}
	defer root.Close()
	info, err := root.Lstat(source.File)
	if err != nil || !info.Mode().IsRegular() || info.Size() != source.Bytes ||
		info.ModTime().UTC().Format(time.RFC3339Nano) != source.Stamp {
		return nil, syncErr(409, "sync_changed", true)
	}
	file, err := root.Open(source.File)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		_ = file.Close()
		return nil, syncErr(409, "sync_changed", true)
	}
	return file, nil
}

func verifySyncSource(dir string, version SyncVersion) error {
	file, err := openSyncSource(dir, version)
	if err != nil {
		return err
	}
	return file.Close()
}

func syncTrashDir(dir string) (string, error) {
	trash := filepath.Join(dir, ".trash")
	if err := os.Mkdir(trash, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(trash)
	if err != nil || !info.IsDir() {
		return "", syncErr(409, "sync_trash_unavailable", false)
	}
	return trash, nil
}

func syncTrashFile(dir, name string) (string, error) {
	trash, err := syncTrashDir(dir)
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	dest := filepath.Join(trash, "sync-"+strconv.FormatInt(time.Now().Unix(), 10)+"-"+randomSyncID()+ext)
	if err := os.Rename(filepath.Join(dir, name), dest); err != nil {
		return "", err
	}
	return dest, nil
}

func (s *SyncService) deleteLocal(dir string, version SyncVersion) error {
	if err := verifySyncSource(dir, version); err != nil {
		return err
	}
	if s.trash != nil {
		return s.trash(dir, version.File)
	}
	_, err := syncTrashFile(dir, version.File)
	return err
}

// retireLocal moves a replaced file to the trash and returns where it went.
func (s *SyncService) retireLocal(dir string, version SyncVersion) (string, error) {
	if err := verifySyncSource(dir, version); err != nil {
		return "", err
	}
	backup, err := syncTrashFile(dir, version.File)
	if err == nil && s.retire != nil {
		if err := s.retire(dir, filepath.Join(".trash", filepath.Base(backup))); err != nil {
			log.Printf("[sync] schedule trash cleanup: %v", err)
		}
	}
	return backup, err
}

func (s *SyncService) moveLocal(dir string, version SyncVersion, destination string) error {
	if err := verifySyncSource(dir, version); err != nil {
		return err
	}
	if err := checkSyncDestination(dir, destination); err != nil {
		return err
	}
	return s.renameLocal(dir, version.File, destination)
}

func (s *SyncService) renameLocal(dir, from, to string) error {
	if s.move != nil {
		return s.move(dir, from, to)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return moveSongFile(root, from, to)
}

type syncContextReader struct {
	ctx context.Context
	io.Reader
}

func (r syncContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func copyVerified(ctx context.Context, dest io.Writer, source io.Reader, expected SyncVersion) error {
	hash := sha256.New()
	reader := syncContextReader{ctx, io.LimitReader(source, expected.Bytes+1)}
	n, err := io.Copy(io.MultiWriter(dest, hash), reader)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if n != expected.Bytes || expected.Digest != "" && hex.EncodeToString(hash.Sum(nil)) != expected.Digest {
		return syncErr(409, "sync_copy_invalid", true)
	}
	return nil
}

func checkSyncDestination(dir, filename string) error {
	if !validSyncFile(filename) || syncFileType(filename) == "" {
		return syncErr(400, "sync_item_invalid", false)
	}
	if _, err := os.Lstat(filepath.Join(dir, filename)); err == nil {
		return syncErr(409, "sync_name_conflict", false)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *SyncService) receive(ctx context.Context, dir string, row SyncPlanItem, source io.Reader) error {
	incoming := *row.Right
	destination := row.LeftTo
	replace := row.Action == "toLeft" && row.Left != nil
	if replace && row.Left.Type == incoming.Type {
		// Replace in place first, so the song keeps its likes and cover.
		destination = row.Left.File
	}

	if replace {
		if err := verifySyncSource(dir, *row.Left); err != nil {
			return err
		}
	}
	if !replace || destination != row.Left.File {
		if err := checkSyncDestination(dir, destination); err != nil {
			return err
		}
	}
	dirInfo, err := os.Stat(dir)
	if err != nil || !dirInfo.IsDir() {
		return syncErr(404, "music_folder_missing", false)
	}
	staged, err := os.CreateTemp(dir, ".ytu-sync-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	err = copyVerified(ctx, staged, source, incoming)
	if err == nil {
		err = staged.Sync()
	}
	if closeErr := staged.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if now, err := os.Stat(dir); err != nil || !os.SameFile(dirInfo, now) {
		return syncErr(409, "sync_changed", true)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	final := filepath.Join(dir, destination)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := makeMusicFolder(root, musicFolder(destination)); err != nil {
		return err
	}

	if replace && destination == row.Left.File {
		backup, err := s.retireLocal(dir, *row.Left)
		if err != nil {
			return err
		}
		if err := os.Rename(staged.Name(), final); err != nil {
			if restoreErr := os.Rename(backup, final); restoreErr != nil {
				return fmt.Errorf("sync publish failed; recover original from trash: %w", restoreErr)
			}
			return err
		}
	} else {
		if err := claimFile(root, staged.Name(), destination); err != nil {
			if errors.Is(err, os.ErrExist) {
				return syncErr(409, "sync_name_conflict", false)
			}
			return err
		}
		if replace {
			if _, err := s.retireLocal(dir, *row.Left); err != nil {
				// The verified new track is safe. Leave the original untouched.
				return err
			}
		}
	}
	if s.record != nil {
		replaced := ""
		if replace {
			replaced = row.Left.File
		}
		if err := s.record(dir, destination, replaced, incoming); err != nil {
			log.Printf("[sync] save song details: %v", err)
		}
	}
	if destination != row.LeftTo {
		return s.renameLocal(dir, destination, row.LeftTo)
	}
	return nil
}
