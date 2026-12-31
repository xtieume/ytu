package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"ytu/internal"
)

//go:embed all:static
var staticFiles embed.FS

type appOptions struct {
	port           int
	outputDir      string
	maxConcurrency int
	noBrowser      bool
	dataDir        string
	explicitOutput bool
}

func parseAppOptions(args []string, diagnostics io.Writer) (appOptions, error) {
	var options appOptions
	flags := flag.NewFlagSet("ytu", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	flags.IntVar(&options.port, "port", 8080, "HTTP server port")
	flags.StringVar(&options.outputDir, "output", defaultOutputDir(), "Download output directory")
	flags.IntVar(&options.maxConcurrency, "concurrency", 3, "Max concurrent downloads")
	flags.BoolVar(&options.noBrowser, "no-browser", false, "Do not open browser automatically")
	flags.StringVar(&options.dataDir, "data-dir", "", "Directory for settings, history and default logs")
	if err := flags.Parse(args); err != nil {
		return options, err
	}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "output" {
			options.explicitOutput = true
		}
	})
	return options, nil
}

func main() {
	options, err := parseAppOptions(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", options.port))
	if err != nil {
		// Closing the browser tab leaves ytu running, so a second launch returns to it.
		address := fmt.Sprintf("http://localhost:%d", options.port)
		if !isYtu(address) {
			log.Fatalf("cannot use port %d: %v\nTo use another port, run: ytu -port %d", options.port, err, options.port+1)
		}
		log.Printf("ytu is already running on %s", address)
		if !options.noBrowser {
			openBrowser(ctx, address)
		}
		return
	}
	if err := run(ctx, listener, options); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, listener net.Listener, options appOptions) error {
	defer listener.Close()
	authUser := os.Getenv("YTU_AUTH_USER")
	authPassword := os.Getenv("YTU_AUTH_PASSWORD")
	if (authUser == "") != (authPassword == "") || strings.Contains(authUser, ":") {
		return errors.New("set both YTU_AUTH_USER and YTU_AUTH_PASSWORD, and use a username without a colon")
	}

	// Settings live next to the binary (resolved, not CWD)
	configDir := "."
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		configDir = filepath.Dir(exe)
	}

	// Dependency checks
	if !internal.HasYtdlp() {
		log.Println("[warn] yt-dlp not found in PATH. Install: pip install yt-dlp")
	}
	if !internal.HasFFmpeg() {
		log.Println("[warn] ffmpeg not found in PATH. Thumbnail embedding will be skipped.")
	}

	// History lives in ~/.config/ytu/ (persistent across reinstalls).
	home, _ := os.UserHomeDir()
	historyDir := filepath.Join(home, ".config", "ytu")
	if options.dataDir != "" {
		configDir = options.dataDir
		historyDir = options.dataDir
	}

	// Create the default on first launch. Treat an explicitly selected path or
	// a missing directory for an existing library as unavailable.
	if !options.explicitOutput && !hasLibraryState(configDir, historyDir) {
		if err := os.MkdirAll(options.outputDir, 0o755); err != nil {
			return fmt.Errorf("cannot create output dir %s: %w", options.outputDir, err)
		}
	}

	history, err := internal.NewHistoryStore(historyDir)
	if err != nil {
		return fmt.Errorf("history store: %w", err)
	}

	defaultLogDir, _ := filepath.Abs(filepath.Join(configDir, "logs"))
	settings, err := internal.NewSettingsStore(configDir, internal.Settings{
		OutputDir:        options.outputDir,
		MaxConcurrent:    options.maxConcurrency,
		DefaultFormat:    "mp3",
		DefaultQuality:   "128k",
		EmbedThumbnail:   true,
		Language:         "vi",
		LogDir:           defaultLogDir,
		LogRetentionDays: 15,
	})
	if err != nil {
		return fmt.Errorf("settings store: %w", err)
	}

	// Start daily-rotating logger
	cfg := settings.Get()
	logMgr, err := internal.NewLogManager(cfg.LogDir, cfg.LogRetentionDays)
	if err != nil {
		log.Printf("[warn] cannot initialize log manager: %v", err)
	} else {
		previous := log.Writer()
		log.SetOutput(io.MultiWriter(previous, logMgr))
		defer func() {
			log.SetOutput(previous)
			_ = logMgr.Close()
		}()
	}

	catalog, err := internal.NewCatalog(historyDir)
	if err != nil {
		return fmt.Errorf("library catalog: %w", err)
	}
	queue, err := internal.OpenJobQueue(configDir)
	if err != nil {
		return fmt.Errorf("download queue: %w", err)
	}
	hub := internal.NewHub()
	worker := internal.NewWorker(cfg.MaxConcurrent, queue, hub, history, settings)
	worker.Catalog = catalog
	worker.Resume()
	defer worker.Close()
	syncService, err := internal.NewSyncService(settings, configDir)
	if err != nil {
		return fmt.Errorf("sync service: %w", err)
	}

	outputRoot, err := filepath.Abs(options.outputDir)
	if err != nil {
		return fmt.Errorf("resolve output root: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	srv := &internal.Server{
		Queue:       queue,
		Worker:      worker,
		Hub:         hub,
		History:     history,
		Settings:    settings,
		Catalog:     catalog,
		Updater:     internal.OpenDownloadUpdater(configDir),
		Sync:        syncService,
		LogManager:  logMgr,
		Port:        port,
		OutputRoot:  outputRoot,
		OutputLabel: os.Getenv("YTU_OUTPUT_LABEL"),
		LogRoot:     defaultLogDir,
	}

	mux := http.NewServeMux()

	syncService.DisplayPath = srv.OutputDisplayPath
	syncService.UseCatalog(catalog, history)
	syncService.Register(mux)
	mux.HandleFunc("GET /api/arrange", srv.HandleArrange)
	mux.HandleFunc("POST /api/arrange", srv.HandleArrangeApply)
	mux.HandleFunc("POST /api/genres", srv.HandleGenres)
	mux.HandleFunc("PATCH /api/songs/{id}", srv.HandleSongPatch)
	mux.HandleFunc("DELETE /api/songs/{id}", srv.HandleSongDelete)
	mux.HandleFunc("POST /api/songs/{id}/restore", srv.HandleSongRestore)
	mux.HandleFunc("GET /api/songs/{id}/covers", srv.HandleCoverSearch)
	mux.HandleFunc("PUT /api/songs/{id}/cover", srv.HandleCoverApply)
	mux.HandleFunc("POST /api/songs/{id}/redownload", srv.HandleRedownload)
	mux.HandleFunc("POST /api/covers/search", srv.HandleBatchCoverSearch)
	mux.HandleFunc("POST /api/covers/apply", srv.HandleBatchCoverApply)
	mux.HandleFunc("GET /api/download-system", srv.HandleDownloadSystem)
	mux.HandleFunc("POST /api/download-system/update", srv.HandleUpdateDownloader)
	mux.HandleFunc("DELETE /api/history/{id}", srv.HandleDeleteHistory)
	mux.HandleFunc("POST /api/folders/check", srv.HandleCheckFolder)

	mux.HandleFunc("/api/pick-dir", method("GET", srv.HandlePickDir))
	mux.HandleFunc("GET /api/library", srv.HandleLibrary)
	mux.HandleFunc("GET /api/artwork", srv.HandleArtwork)
	mux.HandleFunc("GET /api/folders", srv.HandleFolders)
	mux.HandleFunc("GET /api/audio", srv.HandleAudio)
	mux.HandleFunc("/api/info", method("POST", srv.HandleInfo))
	mux.HandleFunc("/api/playlist", method("POST", srv.HandlePlaylist))
	mux.HandleFunc("/api/download", method("POST", srv.HandleDownload))
	mux.HandleFunc("/api/jobs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			srv.HandleJobs(w, r)
		} else {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/jobs/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			srv.HandleCancelJob(w, r)
		} else if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/retry") {
			srv.HandleRetryJob(w, r)
		} else {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/history", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			srv.HandleGetHistory(w, r)
		case http.MethodDelete:
			srv.HandleClearHistory(w, r)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			srv.HandleGetSettings(w, r)
		case http.MethodPost, http.MethodPatch:
			srv.HandleUpdateSettings(w, r)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/ws/", srv.HandleWebSocket)

	staticFS, _ := fs.Sub(staticFiles, "static")
	mux.Handle("/", http.FileServer(http.FS(staticFS)))

	var handler http.Handler = internal.SerializeLibraryMoves(mux)
	if authUser != "" {
		handler = requireBasicAuth(handler, authUser, authPassword)
	}
	httpServer := &http.Server{Handler: handler}

	address := fmt.Sprintf("http://localhost:%d", port)
	log.Printf("ytu listening on %s  (output: %s)", address, settings.Get().OutputDir)
	if !options.noBrowser {
		browserContext, cancelBrowser := context.WithCancel(ctx)
		defer cancelBrowser()
		go openBrowser(browserContext, address)
	}

	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(listener) }()
	select {
	case err := <-served:
		return fmt.Errorf("server error: %w", err)
	case <-ctx.Done():
		log.Println("shutting down...")
		drain, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(drain); err != nil {
			_ = httpServer.Close()
			return fmt.Errorf("server shutdown: %w", err)
		}
		log.Println("bye")
		return nil
	}
}

// isYtu reports whether the program that answers at address is ytu, with or without Basic Auth.
func isYtu(address string) bool {
	client := http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(address)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	page, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	return strings.Contains(string(page), "<title>ytu") || strings.HasPrefix(response.Header.Get("WWW-Authenticate"), `Basic realm="ytu"`)
}

func hasLibraryState(configDir, historyDir string) bool {
	for _, name := range []string{
		filepath.Join(configDir, "settings.json"),
		filepath.Join(configDir, "jobs.json"),
		filepath.Join(historyDir, "history.json"),
		filepath.Join(historyDir, "catalog.json"),
	} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func requireBasicAuth(next http.Handler, username, password string) http.Handler {
	expectedUser := sha256.Sum256([]byte(username))
	expectedPassword := sha256.Sum256([]byte(password))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		user, pass, ok := r.BasicAuth()
		userHash := sha256.Sum256([]byte(user))
		passwordHash := sha256.Sum256([]byte(pass))
		userMatch := subtle.ConstantTimeCompare(userHash[:], expectedUser[:])
		passwordMatch := subtle.ConstantTimeCompare(passwordHash[:], expectedPassword[:])
		if !ok || userMatch&passwordMatch != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="ytu", charset="UTF-8"`)
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			originURL, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(originURL.Host, r.Host) {
				http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func method(m string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != m {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h(w, r)
	}
}

func defaultOutputDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads", "ytu")
}

func openBrowser(ctx context.Context, url string) {
	var cmd string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		cmd = "open"
		args = []string{url}
	case "windows":
		cmd = "rundll32"
		args = []string{"url.dll,FileProtocolHandler", url}
	default:
		cmd = "xdg-open"
		args = []string{url}
	}
	_ = exec.CommandContext(ctx, cmd, args...).Run()
}
