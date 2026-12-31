package internal

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFoldersConfineNavigationAndShowMountLabel(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "Albums"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	settings, err := NewSettingsStore(t.TempDir(), Settings{OutputDir: root})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Settings: settings, OutputRoot: root, OutputLabel: "/Volumes/Locals"}

	for _, tc := range []struct {
		query string
		code  int
		label string
	}{
		{"kind=downloads", 200, "/Volumes/Locals"},
		{"kind=downloads&path=Albums", 200, "/Volumes/Locals/Albums"},
		{"kind=downloads&path=../", 400, ""},
		{"kind=downloads&path=outside", 404, ""},
		{"kind=invalid", 400, ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			response := httptest.NewRecorder()
			srv.HandleFolders(response, httptest.NewRequest(http.MethodGet, "/api/folders?"+tc.query, nil))
			if response.Code != tc.code {
				t.Fatalf("want %d, got %d", tc.code, response.Code)
			}
			if tc.label == "" {
				return
			}
			var folder storageFolder
			if err := json.Unmarshal(response.Body.Bytes(), &folder); err != nil {
				t.Fatal(err)
			}
			if folder.DisplayPath != tc.label {
				t.Fatalf("want %s, got %s", tc.label, folder.DisplayPath)
			}
			if tc.query == "kind=downloads" && (len(folder.Directories) != 1 || folder.Directories[0] != "Albums") {
				t.Fatalf("expected only Albums, got %v", folder.Directories)
			}
		})
	}
}

func TestFolderSettingsCheckBothStorageRoots(t *testing.T) {
	root := t.TempDir()
	music := filepath.Join(root, "Albums", "Local")
	logs := filepath.Join(t.TempDir(), "logs")
	for _, dir := range []string{music, logs} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	state, err := NewSettingsStore(t.TempDir(), Settings{OutputDir: music, LogDir: logs})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Settings: state, OutputRoot: root, OutputLabel: "/volume1/Locals", LogRoot: logs}

	for _, tc := range []struct {
		kind   string
		path   string
		status int
		body   string
	}{
		{"downloads", music, http.StatusOK, `"writable":true`},
		{"logs", logs, http.StatusOK, `"writable":true`},
		{"invalid", logs, http.StatusBadRequest, "invalid folder type"},
		{"downloads", "", http.StatusBadRequest, "invalid folder path"},
		{"downloads", "relative", http.StatusBadRequest, "invalid folder path"},
		{"downloads", logs, http.StatusBadRequest, "outside the storage root"},
		{"downloads", filepath.Join(root, "missing"), http.StatusBadRequest, "folder unavailable"},
	} {
		t.Run(tc.kind+"/"+tc.body, func(t *testing.T) {
			raw, err := json.Marshal(map[string]string{"kind": tc.kind, "path": tc.path})
			if err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			srv.HandleCheckFolder(response, httptest.NewRequest(http.MethodPost, "/api/folders/check", bytes.NewReader(raw)))
			if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.body) {
				t.Fatalf("folder check = %d %s, want %d containing %q", response.Code, response.Body.String(), tc.status, tc.body)
			}
		})
	}

	invalid := httptest.NewRecorder()
	srv.HandleCheckFolder(invalid, httptest.NewRequest(http.MethodPost, "/api/folders/check", strings.NewReader("{")))
	if invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), "invalid folder request") {
		t.Fatalf("malformed request = %d %s", invalid.Code, invalid.Body.String())
	}

	if err := srv.validateSettingsFolders(SettingsPatch{OutputDir: music, LogDir: logs}); err != nil {
		t.Fatalf("valid folder change: %v", err)
	}
	if err := srv.validateSettingsFolders(SettingsPatch{OutputDir: logs}); err == nil {
		t.Fatal("accepted a download folder outside the download root")
	}
	if err := srv.validateSettingsFolders(SettingsPatch{LogDir: music}); err == nil {
		t.Fatal("accepted a log folder outside the log root")
	}
	for _, dir := range []string{music, logs} {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("folder check left artifacts in %s: %v (%v)", dir, entries, err)
		}
	}
}

func TestFolderNavigationUsesCurrentSelection(t *testing.T) {
	root := t.TempDir()
	selection := filepath.Join(root, "Album", "New")
	if err := os.MkdirAll(selection, 0o700); err != nil {
		t.Fatal(err)
	}
	state, err := NewSettingsStore(t.TempDir(), Settings{OutputDir: selection, LogDir: root})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Settings: state, OutputRoot: root, OutputLabel: "/volume1/Locals", LogRoot: root}
	for _, tc := range []struct {
		query   string
		wantRel string
		wantUI  string
	}{
		{"kind=downloads", "Album/New", filepath.Join("/volume1/Locals", "Album", "New")},
		{"kind=downloads&path=Album", "Album", filepath.Join("/volume1/Locals", "Album")},
		{"kind=logs", ".", root},
	} {
		response := httptest.NewRecorder()
		srv.HandleFolders(response, httptest.NewRequest(http.MethodGet, "/api/folders?"+tc.query, nil))
		var folder storageFolder
		if err := json.Unmarshal(response.Body.Bytes(), &folder); err != nil || response.Code != http.StatusOK ||
			folder.Relative != tc.wantRel || folder.DisplayPath != tc.wantUI {
			t.Fatalf("%s: %d %+v (%v)", tc.query, response.Code, folder, err)
		}
	}

	for _, sub := range []struct {
		name string
		root string
	}{
		{"unset", ""},
		{"missing", filepath.Join(t.TempDir(), "absent")},
	} {
		t.Run(sub.name, func(t *testing.T) {
			srv.LogRoot = sub.root
			res := httptest.NewRecorder()
			srv.HandleFolders(res, httptest.NewRequest(http.MethodGet, "/api/folders?kind=logs", nil))
			if res.Code != http.StatusNotFound || !strings.Contains(res.Body.String(), "storage root unavailable") {
				t.Fatalf("missing folder list = %d %s", res.Code, res.Body.String())
			}
			if err := checkStorageFolder(sub.root, sub.root); err == nil {
				t.Fatal("accepted unavailable storage")
			}
		})
	}
	if path := storageDisplayPath(root, "/volume1/Locals", state.path); path != state.path {
		t.Fatalf("rewrote storage label for path outside mount: %s", path)
	}
}
