package internal

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func expectCatalogFile(t *testing.T, name, contents string) {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil || string(data) != contents {
		t.Fatalf("%s: got %q, want %q (%v)", filepath.Base(name), data, contents, err)
	}
}

func TestCatalogRecoveryRollsBackTrashAndRestore(t *testing.T) {
	catalog, _, dir := catalogFixture(t)
	active := testSongFile(t, dir, "Current.mp3", "current")
	song := requireSong(t, catalog, dir)
	index := catalog.index(dir)
	record := index.Songs[song.ID]
	record.Older = []SongVersion{{File: "Older.mp3"}, {File: "Missing.mp3"}}
	index.Songs[song.ID] = record
	previous := filepath.Join(dir, "Older.mp3")
	if err := os.Mkdir(previous, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Trash(dir, song.ID); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("non-regular version was moved: %v", err)
	}
	expectCatalogFile(t, active, "current")
	if err := os.Remove(previous); err != nil {
		t.Fatal(err)
	}
	testSongFile(t, dir, "Older.mp3", "older")
	filename := catalog.filename
	catalog.filename = filepath.Join(dir, "missing", "catalog")
	if err := catalog.Trash(dir, song.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("trash did not report unpersisted state: %v", err)
	}
	expectCatalogFile(t, active, "current")
	expectCatalogFile(t, previous, "older")
	if index.Songs[song.ID].DeletedAt != nil {
		t.Fatal("in-memory state retained failed trash")
	}
	catalog.filename = filename
	if err := catalog.Trash(dir, song.ID); err != nil {
		t.Fatal(err)
	}
	deleted := index.Songs[song.ID]
	if deleted.DeletedAt == nil || len(deleted.Trash) != 2 {
		t.Fatalf("trash should retain two available versions: %+v", deleted)
	}
	catalog.filename = filepath.Join(dir, "missing", "catalog")
	if err := catalog.Restore(dir, song.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore did not report unpersisted state: %v", err)
	}
	for _, move := range deleted.Trash {
		if _, err := os.Stat(filepath.Join(dir, move.File)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unpersisted restore left %s visible: %v", move.File, err)
		}
	}
	for i, content := range []string{"current", "older"} {
		expectCatalogFile(t, filepath.Join(dir, deleted.Trash[i].To), content)
	}
	catalog.filename = filename
	if err := catalog.Restore(dir, song.ID); err != nil {
		t.Fatal(err)
	}
	expectCatalogFile(t, active, "current")
	expectCatalogFile(t, previous, "older")
}

func TestCatalogRecoveryPrunesOnlyExpiredManagedFiles(t *testing.T) {
	catalog, _, dir := catalogFixture(t)
	testSongFile(t, dir, "Unmanaged.mp3", "untouched")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	now := time.Now()
	expired := now.Add(-songTrashRetention - time.Hour)
	fresh := now.Add(-time.Hour)
	index := catalog.index(dir)
	index.Retired[".trash/retired.mp3"] = expired
	if catalog.pruneTrash(root, index, now) {
		t.Fatal("pruning changed state with no trash folder")
	}
	if err := ensureSongTrash(root); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".trash/retired.mp3", ".trash/fresh.mp3", ".trash/expired.mp3", ".trash/.hidden.mp3"} {
		testSongFile(t, dir, name, name)
	}
	index.Retired[".trash/fresh.mp3"] = fresh
	index.Songs["old"] = catalogSong{DeletedAt: &expired, Trash: []trashMove{{To: ".trash/expired.mp3"}, {To: "Unmanaged.mp3"}, {To: ".trash/.hidden.mp3"}}}
	index.Songs["new"] = catalogSong{DeletedAt: &fresh, Trash: []trashMove{{To: ".trash/fresh.mp3"}}}
	if !catalog.pruneTrash(root, index, now) || len(index.Retired) != 1 ||
		len(index.Songs["old"].Trash) != 2 || len(index.Songs["new"].Trash) != 1 {
		t.Fatalf("unexpected pruning state: %+v", index)
	}
	for _, name := range []string{".trash/retired.mp3", ".trash/expired.mp3"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired managed file remains: %s (%v)", name, err)
		}
	}
	for _, name := range []string{".trash/fresh.mp3", ".trash/.hidden.mp3"} {
		expectCatalogFile(t, filepath.Join(dir, name), name)
	}
	expectCatalogFile(t, filepath.Join(dir, "Unmanaged.mp3"), "untouched")
}

func TestCatalogRecoveryReplacementPreservesCandidateAndOriginalOnFailure(t *testing.T) {
	requireMediaTools(t)
	catalog, _, dir := catalogFixture(t)
	original := testSongFile(t, dir, "Original.mp3", "original")
	if err := catalog.RecordDownload(dir, HistoryEntry{OutputPath: original, VideoID: "abcdefghijk", Format: "mp3", Quality: "128k"}); err != nil {
		t.Fatal(err)
	}
	song := requireSong(t, catalog, dir)
	staging, err := os.MkdirTemp(dir, ".stage-")
	if err != nil {
		t.Fatal(err)
	}
	candidate := filepath.Join(staging, "Candidate.mp3")
	silentSongFile(t, candidate)
	source, err := os.ReadFile(candidate)
	if err != nil {
		t.Fatal(err)
	}
	job := Job{SongID: song.ID, VideoID: song.VideoID, Format: "mp3", Quality: song.Current.Quality}
	if _, err := catalog.PublishReplacement(dir, &job, candidate, false); !errors.Is(err, ErrSongConflict) {
		t.Fatalf("same source/preset should conflict: %v", err)
	}
	job.Quality = "320k"
	index := catalog.index(dir)
	for _, tc := range []struct {
		name    string
		prepare func()
		restore func()
		want    error
	}{
		{"trash unavailable", func() { testSongFile(t, dir, ".trash", "ordinary file") },
			func() {
				if err := os.Remove(filepath.Join(dir, ".trash")); err != nil {
					t.Fatal(err)
				}
			}, os.ErrPermission},
		{"metadata cannot be saved", func() {}, func() {}, os.ErrNotExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.prepare()
			defer tc.restore()
			filename := catalog.filename
			if tc.want == os.ErrNotExist {
				catalog.filename = filepath.Join(staging, "missing", "catalog")
			}
			defer func() { catalog.filename = filename }()
			if output, err := catalog.PublishReplacement(dir, &job, candidate, false); output != "" || !errors.Is(err, tc.want) {
				t.Fatalf("output=%q error=%v, want %v", output, err, tc.want)
			}
			expectCatalogFile(t, original, "original")
			if retry, err := os.ReadFile(candidate); err != nil || !bytes.Equal(retry, source) {
				t.Fatalf("candidate lost after failure: %v", err)
			}
			if record := index.Songs[song.ID]; record.File != song.File || len(index.Retired) != 0 {
				t.Fatalf("metadata changed after failed replacement: %+v", record)
			}
		})
	}
}

func TestCatalogRecoveryReplacementCarriesArtwork(t *testing.T) {
	requireMediaTools(t)
	for _, kind := range []string{"catalog artwork", "embedded artwork", "no artwork", "old file missing", "cover file missing"} {
		t.Run(kind, func(t *testing.T) {
			catalog, _, dir := catalogFixture(t)
			oldPath := filepath.Join(dir, "Old.mp3")
			silentSongFile(t, oldPath)
			song := requireSong(t, catalog, dir)
			hasCover := strings.Contains(kind, "artwork") && kind != "no artwork"
			hasCatalog := kind == "catalog artwork" || kind == "cover file missing"
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if hasCover || hasCatalog {
				_, err := catalog.ApplyCover(context.Background(), dir, song.ID, "1:1", testCoverPNG(t, 10, 12), !hasCatalog)
				if err != nil {
					t.Fatal(err)
				}
				record := catalog.index(dir).Songs[song.ID]
				switch kind {
				case "embedded artwork":
					record.CoverKey = ""
					catalog.index(dir).Songs[song.ID] = record
				case "cover file missing":
					if err := os.Remove(filepath.Join(catalog.covers, record.CoverKey+".jpg")); err != nil {
						t.Fatal(err)
					}
				}
			}
			if kind == "old file missing" {
				if err := os.Remove(oldPath); err != nil {
					t.Fatal(err)
				}
			}
			dirStaged, err := os.MkdirTemp(dir, ".stage-")
			if err != nil {
				t.Fatal(err)
			}
			candidate := filepath.Join(dirStaged, "Candidate.mp3")
			silentSongFile(t, candidate)
			job := Job{SongID: song.ID, Format: "mp3", Quality: "320k", KeepOld: true}
			output, err := catalog.PublishReplacement(dir, &job, candidate, true)
			if kind == "cover file missing" {
				if err == nil || output != "" {
					t.Fatalf("missing managed cover should fail publication: %q %v", output, err)
				}
				if got := requireSong(t, catalog, dir); got.File != song.File || got.FileMissing {
					t.Fatalf("lost original on failure: %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(output)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(output)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			art, _ := embeddedMP3Artwork(file, info.Size())
			if (len(art) > 0) != hasCover {
				t.Fatalf("unexpected artwork length %d", len(art))
			}
		})
	}
}

func TestCatalogRecoveryRecordingAndScanRollback(t *testing.T) {
	catalog, state, dir := catalogFixture(t)
	file := testSongFile(t, dir, "Track.mp3", "generated media")
	song := requireSong(t, catalog, dir)
	missingDir := filepath.Join(dir, "unmounted")
	initial := HistoryEntry{OutputPath: file, Title: "Provenance", URL: fixtureVideoURL, Format: "mp3", Quality: "128k"}
	if catalog.HasVideo(dir, "") || catalog.HasVideo(missingDir, "abcdefghijk") {
		t.Fatal("video found without an ID or storage")
	}
	if err := os.Mkdir(filepath.Join(dir, "directory.mp3"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want error
	}{
		{filepath.Join(dir, "unsupported.txt"), os.ErrNotExist},
		{filepath.Join(state, "outside.mp3"), os.ErrPermission},
		{filepath.Join(dir, "missing.mp3"), os.ErrNotExist},
		{filepath.Join(dir, "directory.mp3"), os.ErrNotExist},
	} {
		if err := catalog.RecordDownload(dir, HistoryEntry{OutputPath: tc.path}); !errors.Is(err, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.path, err, tc.want)
		}
	}
	if err := catalog.RecordDownload(missingDir, HistoryEntry{OutputPath: filepath.Join(missingDir, "Track.mp3")}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unmounted destination accepted: %v", err)
	}
	if _, err := catalog.song(missingDir, song.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unmounted song found: %v", err)
	}
	metadataBefore, err := os.ReadFile(catalog.filename)
	if err != nil {
		t.Fatal(err)
	}
	replacedFilename := catalog.filename
	catalog.filename = filepath.Join(missingDir, "catalog.json")
	if err := catalog.RecordDownload(dir, initial); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("catalog update without persistence accepted: %v", err)
	}
	if _, err := catalog.SetLiked(dir, song.ID, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("favorite update without persistence accepted: %v", err)
	}
	second := testSongFile(t, dir, "Second.mp3", "new generated media")
	if err := catalog.RecordDownload(dir, HistoryEntry{OutputPath: second, URL: fixtureVideoURL}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new record without persistence accepted: %v", err)
	}
	if _, err := catalog.Songs(dir, []HistoryEntry{initial}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("catalog scan without persistence accepted: %v", err)
	}
	index := catalog.index(dir)
	if current := index.Songs[song.ID]; len(index.Songs) != 1 || current.Liked || current.Title != song.Title || current.SourceURL != "" {
		t.Fatalf("failed operations mutated index: %+v", index)
	}
	if data, err := os.ReadFile(replacedFilename); err != nil || !bytes.Equal(data, metadataBefore) {
		t.Fatalf("failed operations changed persisted state: %v", err)
	}
	catalog.filename = replacedFilename
	if err := catalog.RecordDownload(dir, initial); err != nil {
		t.Fatal(err)
	}
	if found, err := catalog.song(dir, song.ID); err != nil || found.SourceURL != fixtureVideoURL || found.Current.Quality != "128k" {
		t.Fatalf("provenance not added to existing record: %+v (%v)", found, err)
	}
}

func TestCatalogRecoveryOpensLegacyStateAndReportsCorruption(t *testing.T) {
	dir := t.TempDir()
	filename := filepath.Join(dir, "catalog.json")
	if _, err := NewCatalog(testSongFile(t, dir, "not-a-directory", "plain file")); err == nil {
		t.Fatal("accepted catalog folder that is a plain file")
	}
	if err := os.Mkdir(filename, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := NewCatalog(dir); err == nil {
		t.Fatal("accepted catalog state that is a directory")
	}
	if err := os.Remove(filename); err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"{", "null", "{}"} {
		if err := os.WriteFile(filename, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		catalog, err := NewCatalog(dir)
		if content == "{" {
			if err == nil || !strings.Contains(err.Error(), "read song catalog") {
				t.Fatalf("corrupt catalog: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		library := t.TempDir()
		testSongFile(t, library, "Imported.mp3", "test bytes")
		legacy := &libraryIndex{}
		catalog.indexes[library] = legacy
		got := requireSong(t, catalog, library)
		if got.File != "Imported.mp3" || legacy.Retired == nil {
			t.Fatalf("legacy catalog did not initialize: %+v", got)
		}
	}
}
