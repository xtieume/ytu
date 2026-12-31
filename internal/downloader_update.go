package internal

import (
	"context"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var updatedDownloader atomic.Pointer[string]

const runManagedDownloader = `import sys; sys.path.insert(0, sys.argv.pop(1)); import yt_dlp; yt_dlp.main(sys.argv[1:])`

type DownloadUpdateState struct {
	Phase   string `json:"phase"`
	Version string `json:"version,omitempty"`
	Code    string `json:"code,omitempty"`
}

type DownloadUpdater struct {
	root  string
	mu    sync.Mutex
	state DownloadUpdateState
}

func OpenDownloadUpdater(configDir string) *DownloadUpdater {
	update := &DownloadUpdater{root: filepath.Join(configDir, "downloader")}
	selected, err := os.ReadFile(filepath.Join(update.root, "current"))
	if err != nil {
		return update
	}
	name := strings.TrimSpace(string(selected))
	if fs.ValidPath(name) && filepath.Base(name) == name && strings.HasPrefix(name, "release-") {
		dir := filepath.Join(update.root, name)
		if info, err := os.Stat(filepath.Join(dir, "yt_dlp", "__init__.py")); err == nil && info.Mode().IsRegular() {
			updatedDownloader.Store(&dir)
		}
	}
	return update
}

func (u *DownloadUpdater) State() DownloadUpdateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

func (u *DownloadUpdater) Start(ctx context.Context) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.state.Phase == "updating" {
		return false
	}
	u.state = DownloadUpdateState{Phase: "updating"}
	go u.update(ctx)
	return true
}

func (u *DownloadUpdater) update(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	version, err := u.install(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()
	if err != nil {
		log.Printf("update yt-dlp: %v", err)
		u.state = DownloadUpdateState{Phase: "failed", Code: "update_failed"}
		return
	}
	u.state = DownloadUpdateState{Phase: "done", Version: version}
}

func (u *DownloadUpdater) install(ctx context.Context) (string, error) {
	if _, err := exec.LookPath("python3"); err != nil {
		out, err := downloaderCommand(ctx, "--update").CombinedOutput()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	}
	if err := os.MkdirAll(u.root, 0o700); err != nil {
		return "", err
	}
	versionDir, err := os.MkdirTemp(u.root, "release-")
	if err != nil {
		return "", err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(versionDir)
		}
	}()
	pip := newDownloadCommand(ctx, "python3", "-m", "pip", "--isolated", "install",
		"--no-input", "--disable-pip-version-check", "--no-cache-dir", "--index-url",
		"https://pypi.org/simple", "--target", versionDir, "yt-dlp[default]")
	if err := pip.Run(); err != nil {
		return "", err
	}
	versionCmd := newDownloadCommand(ctx, "python3", "-I", "-c", runManagedDownloader, versionDir, "--version")
	version, err := versionCmd.Output()
	if err != nil {
		return "", err
	}
	pending, err := os.CreateTemp(u.root, ".current-")
	if err != nil {
		return "", err
	}
	defer os.Remove(pending.Name())
	if _, err := pending.WriteString(filepath.Base(versionDir)); err != nil {
		pending.Close()
		return "", err
	}
	if err := pending.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(pending.Name(), filepath.Join(u.root, "current")); err != nil {
		return "", err
	}
	published = true
	updatedDownloader.Store(&versionDir)
	return strings.TrimSpace(string(version)), nil
}

func downloaderCommand(ctx context.Context, args ...string) *exec.Cmd {
	if installed := updatedDownloader.Load(); installed != nil {
		args = append([]string{"-I", "-c", runManagedDownloader, *installed}, args...)
		return newDownloadCommand(ctx, "python3", args...)
	}
	return newDownloadCommand(ctx, "yt-dlp", args...)
}

func (s *Server) HandleUpdateDownloader(w http.ResponseWriter, r *http.Request) {
	if s.Updater == nil {
		writeDownloadError(w, downloadFailure("update_unavailable", "This server cannot update yt-dlp in place.", false))
		return
	}
	if !s.Updater.Start(s.Worker.context) {
		writeDownloadError(w, downloadFailure("conflict", "The updater is already running.", false))
		return
	}
	writeJSON(w, http.StatusAccepted, s.Updater.State())
}
