package internal

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSettingsPatchPersistsAndRejectsInvalidChanges(t *testing.T) {
	dir := t.TempDir()
	defaults := Settings{DefaultFormat: "mp3", DefaultQuality: "192k", EmbedThumbnail: true, Genres: defaultGenres}
	store, err := NewSettingsStore(dir, defaults)
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	expected := Settings{
		OutputDir: "/music", LogDir: "/logs", DefaultFormat: "mp4", DefaultQuality: "720p",
		MaxConcurrent: 10, LogRetentionDays: 90, Language: "vi", Genres: defaultGenres,
	}
	err = store.Patch(SettingsPatch{
		OutputDir: expected.OutputDir, LogDir: expected.LogDir,
		DefaultFormat: expected.DefaultFormat, DefaultQuality: expected.DefaultQuality,
		MaxConcurrent: expected.MaxConcurrent, LogRetentionDays: expected.LogRetentionDays,
		Language: expected.Language, EmbedThumbnail: &disabled,
	})
	if err != nil || !reflect.DeepEqual(store.Get(), expected) {
		t.Fatalf("patch: settings=%+v, err=%v", store.Get(), err)
	}
	for _, invalid := range []SettingsPatch{
		{MaxConcurrent: -1}, {MaxConcurrent: 11},
		{LogRetentionDays: -1}, {LogRetentionDays: 91}, {Language: "fr"},
		{DefaultFormat: "mp3", DefaultQuality: "720p"}, {DefaultQuality: "320k"},
		{DefaultFormat: "ogg"},
	} {
		if err := store.Patch(invalid); err == nil || !reflect.DeepEqual(store.Get(), expected) {
			t.Fatalf("invalid patch %+v changed settings or returned nil: %v", invalid, err)
		}
	}
	if err := os.Mkdir(store.path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.Patch(SettingsPatch{Language: "en"}); err == nil || !reflect.DeepEqual(store.Get(), expected) {
		t.Fatalf("failed write: settings=%+v, err=%v", store.Get(), err)
	}
	reloaded, err := NewSettingsStore(dir, defaults)
	if err != nil || !reflect.DeepEqual(reloaded.Get(), expected) {
		t.Fatalf("reload: err=%v", err)
	}
	if _, err := NewSettingsStore(filepath.Join(store.path, "config"), defaults); err == nil {
		t.Fatal("accepted a file as config parent")
	}
	if err := os.WriteFile(store.path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	recovered, err := NewSettingsStore(dir, defaults)
	if err != nil || !reflect.DeepEqual(recovered.Get(), defaults) {
		t.Fatalf("invalid settings file did not fall back to defaults: %v", err)
	}
}
