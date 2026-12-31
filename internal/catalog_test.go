package internal

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func catalogFixture(t *testing.T) (*Catalog, string, string) {
	t.Helper()
	state, songs := t.TempDir(), t.TempDir()
	catalog, err := NewCatalog(state)
	if err != nil {
		t.Fatal(err)
	}
	return catalog, state, songs
}

func testSongFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	filename := filepath.Join(dir, name)
	if err := os.WriteFile(filename, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return filename
}

func requireSong(t *testing.T, catalog *Catalog, dir string) Song {
	t.Helper()
	items, err := catalog.Songs(dir, nil)
	if err != nil || len(items) != 1 {
		t.Fatalf("want one song, got %d, %v", len(items), err)
	}
	return items[0]
}

func TestCatalogKeepsIdentityAndFlagsMissingFiles(t *testing.T) {
	catalog, state, dir := catalogFixture(t)
	file := testSongFile(t, dir, "Nhạc thử.mp3", "fixture audio bytes")
	testSongFile(t, dir, ".hidden.mp3", "hidden")
	testSongFile(t, dir, "notes.txt", "notes")
	testSongFile(t, dir, "empty.mp3", "")
	if err := os.Symlink(file, filepath.Join(dir, "symlink.mp3")); err != nil {
		t.Fatal(err)
	}

	entry := HistoryEntry{
		URL: "https://youtu.be/abcdefghijk", Title: "Bài nhạc", Artist: "Ca sĩ", Seconds: 152,
		Format: "mp3", Quality: "192k", OutputPath: file, CompletedAt: time.Now(),
	}
	items, err := catalog.Songs(dir, []HistoryEntry{entry})
	if err != nil || len(items) != 1 {
		t.Fatalf("expected one real song, got %v, %v", items, err)
	}
	original := items[0]
	if original.VideoID != "abcdefghijk" || original.Current.Kbps != 192 || original.Artist != "Ca sĩ" || original.Seconds != 152 || !catalog.HasVideo(dir, original.VideoID) {
		t.Fatalf("missing provenance: %+v", original)
	}
	if changed, err := catalog.SetLiked(dir, original.ID, true); err != nil || !changed.Liked {
		t.Fatalf("could not favorite song: %v, %v", changed, err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewCatalog(state)
	if err != nil {
		t.Fatal(err)
	}
	missing := requireSong(t, reloaded, dir)
	if missing.ID != original.ID || !missing.AddedAt.Equal(original.AddedAt) || !missing.Liked || !missing.FileMissing || reloaded.HasVideo(dir, original.VideoID) {
		t.Fatalf("lost catalog state after reload: %+v", missing)
	}
	testSongFile(t, dir, original.File, "restored bytes")
	restored := requireSong(t, reloaded, dir)
	if restored.FileMissing || restored.ID != original.ID || restored.Bytes != int64(len("restored bytes")) || !reloaded.HasVideo(dir, original.VideoID) {
		t.Fatalf("lost catalog state after file recovery: %+v", restored)
	}
	if _, err := reloaded.Songs(filepath.Join(dir, "missing-dir"), nil); err == nil {
		t.Fatal("missing directory was treated as an empty library")
	}
	if _, err := reloaded.SetLiked(dir, "unknown", true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unknown ID: %v", err)
	}
}

func TestCatalogTrashRestoreAndConflicts(t *testing.T) {
	catalog, _, dir := catalogFixture(t)
	file := testSongFile(t, dir, "Bài.mp3", "unique bytes")
	old := requireSong(t, catalog, dir)
	if err := catalog.Trash(dir, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("song remained at original path: %v", err)
	}
	if items, err := catalog.Songs(dir, nil); err != nil || len(items) != 0 {
		t.Fatalf("trashed song still in library: %v, %v", items, err)
	}
	testSongFile(t, dir, old.File, "another song")
	if err := catalog.Restore(dir, old.ID); !errors.Is(err, ErrSongConflict) {
		t.Fatalf("restore must refuse an occupied filename: %v", err)
	}
	if contents, _ := os.ReadFile(file); string(contents) != "another song" {
		t.Fatalf("restore replaced unrelated bytes: %q", contents)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Restore(dir, old.ID); err != nil {
		t.Fatal(err)
	}
	restored := requireSong(t, catalog, dir)
	if restored.ID != old.ID || restored.AddedAt != old.AddedAt {
		t.Fatalf("restore did not keep original identity and position: %+v", restored)
	}
	if contents, _ := os.ReadFile(file); string(contents) != "unique bytes" {
		t.Fatalf("restored different bytes: %q", contents)
	}
	if err := catalog.Trash(dir, restored.ID); err != nil {
		t.Fatal(err)
	}
	record := catalog.index(dir).Songs[restored.ID]
	then := time.Now().Add(-songTrashRetention - time.Hour)
	record.DeletedAt = &then
	catalog.index(dir).Songs[restored.ID] = record
	if err := catalog.Restore(dir, restored.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired trash was restored: %v", err)
	}
	if _, err := catalog.Songs(dir, nil); err != nil {
		t.Fatal(err)
	}
	for _, move := range record.Trash {
		if _, err := os.Stat(filepath.Join(dir, move.To)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired file not removed: %v", err)
		}
	}
}

func requireMediaTools(t *testing.T) {
	t.Helper()
	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skip(binary + " not installed")
		}
	}
}

func silentSongFile(t *testing.T, filename string) {
	t.Helper()
	command := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "anullsrc=r=44100:cl=mono", "-t", "0.2", filename)
	if data, err := command.CombinedOutput(); err != nil {
		t.Fatalf("create silent fixture: %v %s", err, data)
	}
}

func TestPublishReplacementPreservesOldFileOnFailureAndIdentityOnSuccess(t *testing.T) {
	requireMediaTools(t)
	for _, keep := range []bool{true, false} {
		name := "trash old file"
		if keep {
			name = "keep old version"
		}
		t.Run(name, func(t *testing.T) {
			catalog, _, dir := catalogFixture(t)
			file := filepath.Join(dir, "original.mp3")
			silentSongFile(t, file)
			if err := catalog.RecordDownload(dir, HistoryEntry{
				OutputPath: file, URL: "https://youtu.be/abcdefghijk", VideoID: "abcdefghijk", Title: "Original title",
				Format: "mp3", Quality: "128k", Artist: "Artist", Seconds: 1,
			}); err != nil {
				t.Fatal(err)
			}
			initial := requireSong(t, catalog, dir)
			if _, err := catalog.SetLiked(dir, initial.ID, true); err != nil {
				t.Fatal(err)
			}
			staging, err := os.MkdirTemp(dir, ".stage-")
			if err != nil {
				t.Fatal(err)
			}
			invalid := testSongFile(t, staging, "broken.mp3", "not an audio file")
			job := &Job{
				SongID: initial.ID, KeepOld: keep, URL: "https://youtu.be/abcdefghijk", VideoID: "abcdefghijk",
				Format: "mp3", Quality: "320k",
			}
			if _, err := catalog.PublishReplacement(dir, job, invalid, false); err == nil {
				t.Fatal("published unreadable replacement")
			}
			if found := requireSong(t, catalog, dir); found.File != initial.File || found.FileMissing {
				t.Fatalf("failed replacement harmed old file: %+v", found)
			}
			val := filepath.Join(staging, "valid.mp3")
			silentSongFile(t, val)
			output, err := catalog.PublishReplacement(dir, job, val, false)
			if err != nil {
				t.Fatal(err)
			}
			found := requireSong(t, catalog, dir)
			if found.File != filepath.Base(output) || found.FileMissing || found.ID != initial.ID ||
				found.AddedAt != initial.AddedAt || found.Title != initial.Title || !found.Liked || found.Current.Kbps != 320 {
				t.Fatalf("replacement changed identity or metadata: %+v", found)
			}
			again := filepath.Join(staging, "again.mp3")
			silentSongFile(t, again)
			job.Refresh = true
			output, err = catalog.PublishReplacement(dir, job, again, false)
			if name := filepath.Base(output); err != nil || strings.Count(name, "(") != 1 || !strings.HasPrefix(name, "original (") {
				t.Fatalf("same version again: %q %v", output, err)
			}
			job.Refresh = false
			if keep {
				found.Older = found.Older[:1]
			}
			_, statErr := os.Stat(file)
			if keep && (statErr != nil || len(found.Older) != 1) || !keep && (!errors.Is(statErr, os.ErrNotExist) || len(found.Older) != 0) {
				t.Fatalf("wrong old file disposition: %v, older=%v", statErr, found.Older)
			}
		})
	}
}
