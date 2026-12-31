package internal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func localTestVersion(t *testing.T, dir, name, contents string) SyncVersion {
	t.Helper()
	filename := filepath.Join(dir, name)
	if err := os.WriteFile(filename, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	version := testPeerFile(name, contents)
	version.Stamp = info.ModTime().UTC().Format(time.RFC3339Nano)
	return version
}

func assertSyncError(t *testing.T, err error, code string) {
	t.Helper()
	var failure *syncAPIError
	if !errors.As(err, &failure) || failure.code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}

func assertSyncContents(t *testing.T, filename, want string) {
	t.Helper()
	got, err := os.ReadFile(filename)
	if err != nil || string(got) != want {
		t.Fatalf("file %s = %q, error %v", filepath.Base(filename), got, err)
	}
}

func assertNoSyncStaging(t *testing.T, dir string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, ".ytu-sync-*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("staged files remain: %v, %v", files, err)
	}
}

func TestSyncFilesServeOnlyThePlannedRegularVersion(t *testing.T) {
	dir := t.TempDir()
	version := localTestVersion(t, dir, "track.mp3", "audio")
	if err := verifySyncSource(dir, version); err != nil {
		t.Fatal(err)
	}
	file, err := openSyncSource(dir, version)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(file)
	file.Close()
	if err != nil || string(body) != "audio" {
		t.Fatalf("source file contains %q, %v", body, err)
	}

	unsafe := version
	unsafe.File = "../track.mp3"
	_, err = openSyncSource(dir, unsafe)
	assertSyncError(t, err, "sync_item_invalid")
	unsafe.File = version.File
	unsafe.Type = "webm"
	_, err = openSyncSource(dir, unsafe)
	assertSyncError(t, err, "sync_item_invalid")
	_, err = openSyncSource(filepath.Join(dir, "missing"), version)
	assertSyncError(t, err, "music_folder_missing")

	if err := os.Rename(filepath.Join(dir, version.File), filepath.Join(dir, "original.mp3")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("original.mp3", filepath.Join(dir, version.File)); err != nil {
		t.Fatal(err)
	}
	_, err = openSyncSource(dir, version)
	assertSyncError(t, err, "sync_changed")
}

func TestSyncFilesReceiveVerifiesBeforeReplacingAndRetainsOriginal(t *testing.T) {
	dir := t.TempDir()
	left := localTestVersion(t, dir, "older.mp3", "older bytes")
	right := testPeerFile("newer.mp3", "new bytes")
	row := SyncPlanItem{Left: &left, Right: &right, Action: "toLeft", LeftTo: left.File}

	var saved string
	service := &SyncService{record: func(root, name, replaced string, source SyncVersion) error {
		if root != dir || source.Digest != right.Digest {
			t.Fatalf("record called with wrong source: %s %+v", root, source)
		}
		saved = name
		return nil
	}}

	err := service.receive(context.Background(), dir, row, strings.NewReader("bad bytes"))
	assertSyncError(t, err, "sync_copy_invalid")
	assertSyncContents(t, filepath.Join(dir, left.File), "older bytes")
	assertNoSyncStaging(t, dir)
	if _, err := os.Stat(filepath.Join(dir, ".trash")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failure created a trash folder: %v", err)
	}
	if saved != "" {
		t.Fatalf("failure recorded the new file: %s", saved)
	}

	if err := service.receive(context.Background(), dir, row, strings.NewReader("new bytes")); err != nil {
		t.Fatal(err)
	}
	if saved != left.File {
		t.Fatalf("recorded filename = %q, want %q", saved, left.File)
	}
	assertSyncContents(t, filepath.Join(dir, left.File), "new bytes")
	backups, err := filepath.Glob(filepath.Join(dir, ".trash", "*.mp3"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("recoverable original missing: %v, %v", backups, err)
	}
	assertSyncContents(t, backups[0], "older bytes")
	assertNoSyncStaging(t, dir)
}

func TestSyncFilesReceiveKeepsBothOrRecordsCrossFormatReplacement(t *testing.T) {
	t.Run("keep both creates a quality-suffixed version", func(t *testing.T) {
		dir := t.TempDir()
		left := localTestVersion(t, dir, "song.mp3", "low")
		right := testPeerFile("song.mp3", "higher quality audio")
		right.Kbps = 320
		service := &SyncService{}
		row := SyncPlanItem{Left: &left, Right: &right, Action: "both", LeftTo: "song (MP3 320).mp3"}
		if err := service.receive(context.Background(), dir, row, strings.NewReader("higher quality audio")); err != nil {
			t.Fatal(err)
		}
		assertSyncContents(t, filepath.Join(dir, "song.mp3"), "low")
		assertSyncContents(t, filepath.Join(dir, "song (MP3 320).mp3"), "higher quality audio")
		err := service.receive(context.Background(), dir, row, strings.NewReader("higher quality audio"))
		assertSyncError(t, err, "sync_name_conflict")
	})

	t.Run("cross-format replacement is published before trashing the old file", func(t *testing.T) {
		dir := t.TempDir()
		left := localTestVersion(t, dir, "old.mp3", "audio")
		left.ID = "catalog-entry"
		right := testPeerFile("new.webm", "video")

		called := false
		service := &SyncService{retire: func(root, name string) error {
			called = true
			if root != dir {
				t.Fatalf("unexpected folder: %s", root)
			}
			assertSyncContents(t, filepath.Join(root, right.File), "video")
			assertSyncContents(t, filepath.Join(root, name), "audio")
			return nil
		}}
		if err := service.receive(context.Background(), dir, SyncPlanItem{Left: &left, Right: &right, Action: "toLeft", LeftTo: right.File}, strings.NewReader("video")); err != nil {
			t.Fatal(err)
		}
		if !called {
			t.Fatal("catalog did not receive replacement notification")
		}
		if _, err := os.Stat(filepath.Join(dir, left.File)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("original should be trashed: %v", err)
		}
	})
}

func TestSyncFilesInterruptedCopyNeverPublishesPartialData(t *testing.T) {
	dir := t.TempDir()
	target := testPeerFile("interrupted.mp3", "whole")
	row := SyncPlanItem{Right: &target, Action: "toLeft", LeftTo: target.File}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader := &cancelSyncReader{Reader: strings.NewReader("whole"), cancel: cancel}

	service := &SyncService{}
	err := service.receive(ctx, dir, row, reader)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("copy did not honor cancellation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, target.File)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted file escaped staging: %v", err)
	}
	assertNoSyncStaging(t, dir)

	var dest bytes.Buffer
	extra := strings.NewReader("whole plus extra bytes")
	err = copyVerified(context.Background(), &dest, extra, target)
	assertSyncError(t, err, "sync_copy_invalid")
	if dest.Len() != int(target.Bytes)+1 {
		t.Fatalf("oversized copy read %d bytes, expected bounded read", dest.Len())
	}

	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if err := copyVerified(ctx, io.Discard, strings.NewReader("whole"), target); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled before copy: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	reader = &cancelSyncReader{Reader: strings.NewReader(""), cancel: cancel}
	if err := copyVerified(ctx, io.Discard, reader, target); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled on final read: %v", err)
	}
}

type cancelSyncReader struct {
	io.Reader
	cancel func()
}

func (r *cancelSyncReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.cancel()
	return n, err
}

func TestSyncFilesRejectsUnavailableTrashAndInvalidDestination(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".trash"), []byte("ordinary file"), 0o600); err != nil {
		t.Fatal(err)
	}
	left := localTestVersion(t, dir, "existing.mp3", "untouched")
	service := &SyncService{}
	assertSyncError(t, service.deleteLocal(dir, left), "sync_trash_unavailable")
	assertSyncContents(t, filepath.Join(dir, left.File), "untouched")
	assertSyncError(t, checkSyncDestination(dir, "some.txt"), "sync_item_invalid")
	assertSyncError(t, checkSyncDestination(dir, "../some.mp3"), "sync_item_invalid")
	assertSyncError(t, checkSyncDestination(dir, left.File), "sync_name_conflict")

	left.Stamp = "old"
	assertSyncError(t, service.deleteLocal(dir, left), "sync_changed")
	if _, err := syncTrashFile(t.TempDir(), "missing.mp3"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("trash reported success for a missing source: %v", err)
	}
}

type syncActionReader struct {
	io.Reader
	beforeRead func()
}

func (r *syncActionReader) Read(p []byte) (int, error) {
	if r.beforeRead != nil {
		r.beforeRead()
		r.beforeRead = nil
	}
	return r.Reader.Read(p)
}

func TestSyncFilesNeverOverwritesAChangeDuringCopy(t *testing.T) {
	t.Run("new file claims the proposed destination", func(t *testing.T) {
		dir := t.TempDir()
		target := testPeerFile("incoming.mp3", "copy")
		filename := filepath.Join(dir, target.File)
		reader := &syncActionReader{Reader: strings.NewReader("copy"), beforeRead: func() {
			localTestVersion(t, dir, target.File, "already claimed")
		}}
		service := &SyncService{}
		err := service.receive(context.Background(), dir, SyncPlanItem{Right: &target, Action: "toLeft", LeftTo: target.File}, reader)
		assertSyncError(t, err, "sync_name_conflict")
		assertSyncContents(t, filename, "already claimed")
		assertNoSyncStaging(t, dir)
	})

	t.Run("original changes while replacement is staged", func(t *testing.T) {
		dir := t.TempDir()
		left := localTestVersion(t, dir, "track.mp3", "old")
		right := testPeerFile("track.mp3", "replacement")
		reader := &syncActionReader{Reader: strings.NewReader("replacement"), beforeRead: func() {
			localTestVersion(t, dir, left.File, "user's edit")
		}}
		service := &SyncService{}
		row := SyncPlanItem{Left: &left, Right: &right, Action: "toLeft", LeftTo: left.File}
		assertSyncError(t, service.receive(context.Background(), dir, row, reader), "sync_changed")
		assertSyncContents(t, filepath.Join(dir, left.File), "user's edit")
		assertSyncError(t, service.receive(context.Background(), dir, row, strings.NewReader("replacement")), "sync_changed")
		assertNoSyncStaging(t, dir)
	})

	t.Run("export directory is swapped during copy", func(t *testing.T) {
		base := t.TempDir()
		dir := filepath.Join(base, "music")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		moved := filepath.Join(base, "detached")
		target := testPeerFile("incoming.mp3", "copy")
		reader := &syncActionReader{Reader: strings.NewReader("copy"), beforeRead: func() {
			if err := os.Rename(dir, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}}
		service := &SyncService{}
		err := service.receive(context.Background(), dir, SyncPlanItem{Right: &target, Action: "toLeft", LeftTo: target.File}, reader)
		assertSyncError(t, err, "sync_changed")
		for _, directory := range []string{dir, moved} {
			if _, err := os.Stat(filepath.Join(directory, target.File)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("copy was published in a stale directory: %v", err)
			}
		}
	})
}

func TestSyncFilesLeaveRecoverableDataWhenTrashFails(t *testing.T) {
	dir := t.TempDir()
	left := localTestVersion(t, dir, "track.mp3", "original")
	sameFormat := testPeerFile(left.File, "replacement")
	differentFormat := testPeerFile("track.webm", "incoming video")
	if err := os.WriteFile(filepath.Join(dir, ".trash"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	service := &SyncService{}
	for _, incoming := range []struct {
		version SyncVersion
		body    string
	}{{sameFormat, "replacement"}, {differentFormat, "incoming video"}} {
		row := SyncPlanItem{Left: &left, Right: &incoming.version, Action: "toLeft", LeftTo: incoming.version.File}
		assertSyncError(t, service.receive(context.Background(), dir, row, strings.NewReader(incoming.body)), "sync_trash_unavailable")
		assertSyncContents(t, filepath.Join(dir, left.File), "original")
		assertNoSyncStaging(t, dir)
	}
	assertSyncContents(t, filepath.Join(dir, differentFormat.File), "incoming video")
	assertSyncError(t, service.receive(context.Background(), filepath.Join(dir, "unmounted"), SyncPlanItem{Right: &sameFormat, Action: "toLeft", LeftTo: sameFormat.File}, strings.NewReader("replacement")), "music_folder_missing")
}
