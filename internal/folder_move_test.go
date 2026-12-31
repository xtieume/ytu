package internal

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func migrationFixture(t *testing.T) (*Server, string, string) {
	t.Helper()
	dir, config := t.TempDir(), t.TempDir()
	destination := filepath.Join(dir, "new")
	for _, folder := range []string{destination, filepath.Join(dir, ".trash")} {
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"first.mp3", "second.mp3", ".trash/old.mp3", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settings, err := NewSettingsStore(config, Settings{OutputDir: dir, MaxConcurrent: 3})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := NewCatalog(config)
	if err != nil {
		t.Fatal(err)
	}
	catalog.index(dir).Songs["track-id"] = catalogSong{Song: Song{ID: "track-id", Liked: true, libraryTrack: libraryTrack{File: "first.mp3"}}}
	return &Server{Settings: settings, Catalog: catalog, OutputRoot: dir, Worker: NewWorker(3, nil, nil, nil, settings)}, dir, destination
}

func TestMusicFolderMoveKeepsCatalogAndTrash(t *testing.T) {
	server, original, destination := migrationFixture(t)
	request := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"moveMusic":true,"outputDir":"`+destination+`"}`))
	recorder := httptest.NewRecorder()
	SerializeLibraryMoves(http.HandlerFunc(server.HandleUpdateSettings)).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || server.Settings.Get().OutputDir != destination {
		t.Fatalf("library did not move: %d %s", recorder.Code, recorder.Body)
	}
	for _, name := range []string{"first.mp3", "second.mp3", ".trash/old.mp3"} {
		bytes, err := os.ReadFile(filepath.Join(destination, name))
		if err != nil || string(bytes) != name {
			t.Fatalf("moved file %s: %q (%v)", name, bytes, err)
		}
		if _, err := os.Stat(filepath.Join(original, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("file remains in original location: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(original, "notes.txt")); err != nil {
		t.Fatalf("unrelated file was moved: %v", err)
	}
	reopened, err := NewCatalog(filepath.Dir(server.Catalog.filename))
	if err != nil || !reopened.index(destination).Songs["track-id"].Liked {
		t.Fatalf("destination lost saved favorites: %v", err)
	}
}

func TestMusicFolderMoveRollsBack(t *testing.T) {
	for _, failure := range []string{"collision", "settings", "catalog", "cancellation"} {
		t.Run(failure, func(t *testing.T) {
			server, original, destination := migrationFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch failure {
			case "collision":
				if err := os.WriteFile(filepath.Join(destination, "second.mp3"), []byte("already there"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "settings":
				if err := os.Mkdir(server.Settings.path+".tmp", 0o700); err != nil {
					t.Fatal(err)
				}
			case "catalog":
				if err := os.Mkdir(server.Catalog.filename, 0o700); err != nil {
					t.Fatal(err)
				}
			case "cancellation":
				cancel()
			}
			_, err := moveMusicFolder(ctx, server.Settings, server.Catalog, SettingsPatch{OutputDir: destination})
			if err == nil || server.Settings.Get().OutputDir != original {
				t.Fatalf("configuration changed on error: %v", err)
			}
			for _, name := range []string{"first.mp3", "second.mp3", ".trash/old.mp3"} {
				if value, err := os.ReadFile(filepath.Join(original, name)); err != nil || string(value) != name {
					t.Fatalf("original file %s changed: %v", name, err)
				}
			}
			if _, err := os.Stat(filepath.Join(destination, "first.mp3")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("partial copy remains: %v", err)
			}
			if failure == "collision" {
				if bytes, err := os.ReadFile(filepath.Join(destination, "second.mp3")); err != nil || string(bytes) != "already there" {
					t.Fatalf("destination file overwritten: %q (%v)", bytes, err)
				}
			}
		})
	}
}

func TestMusicFolderMoveRefusesActiveWork(t *testing.T) {
	server, original, destination := migrationFixture(t)
	server.Worker.running = 1
	request := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"moveMusic":true,"outputDir":"`+destination+`"}`))
	recorder := httptest.NewRecorder()
	server.HandleUpdateSettings(recorder, request)
	if recorder.Code != http.StatusInternalServerError || server.Settings.Get().OutputDir != original {
		t.Fatalf("running worker did not prevent move: %d %s", recorder.Code, recorder.Body)
	}
}
