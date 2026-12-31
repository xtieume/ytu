package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func isolateAppEnvironment(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	for _, name := range []string{
		"YTU_AUTH_USER", "YTU_AUTH_PASSWORD", "YTU_OUTPUT_LABEL",
		"YTU_DRIVE_CLIENT_ID", "YTU_DRIVE_CLIENT_SECRET", "YTU_DRIVE_REDIRECT_URL",
		"YTU_DRIVE_FOLDER_ID", "YTU_DRIVE_TOKEN_KEY",
	} {
		t.Setenv(name, "")
	}
	return home
}

func TestParseAppOptions(t *testing.T) {
	home := isolateAppEnvironment(t)
	got, err := parseAppOptions(nil, io.Discard)
	want := appOptions{port: 8080, outputDir: filepath.Join(home, "Downloads", "ytu"), maxConcurrency: 3}
	if err != nil || got != want {
		t.Fatalf("defaults = %+v, %v, want %+v", got, err, want)
	}

	got, err = parseAppOptions([]string{"-port=0", "-output=/music", "-concurrency=7", "-no-browser", "-data-dir=/state"}, io.Discard)
	want = appOptions{port: 0, outputDir: "/music", maxConcurrency: 7, noBrowser: true, dataDir: "/state", explicitOutput: true}
	if err != nil || got != want {
		t.Fatalf("options = %+v, %v, want %+v", got, err, want)
	}

	var diagnostics strings.Builder
	if _, err := parseAppOptions([]string{"-help"}, &diagnostics); !errors.Is(err, flag.ErrHelp) ||
		!strings.Contains(diagnostics.String(), "-data-dir") {
		t.Fatalf("help: %v, %q", err, diagnostics.String())
	}
	if _, err := parseAppOptions([]string{"-port=bad"}, io.Discard); err == nil {
		t.Fatal("accepted invalid numeric flag")
	}
}

func appTestListener(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func appTestWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func startTestApp(t *testing.T, options appOptions) *testApp {
	t.Helper()
	listener := appTestListener(t)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- run(ctx, listener, options) }()

	app := &testApp{
		t: t, url: "http://" + listener.Addr().String(),
		client: &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{}},
	}
	app.stop = func() {
		if app.stopped {
			return
		}
		app.stopped = true
		app.client.CloseIdleConnections()
		cancel()
		select {
		case err := <-result:
			if err != nil {
				t.Errorf("run: %v", err)
			}
		case <-time.After(6 * time.Second):
			t.Error("server did not shut down")
		}
	}
	t.Cleanup(app.stop)
	return app
}

type testApp struct {
	t       *testing.T
	url     string
	client  *http.Client
	stop    func()
	stopped bool
	user    string
	pass    string
}

func (a *testApp) request(method, path, input string, headers http.Header, status int) (http.Header, string) {
	a.t.Helper()
	req, err := http.NewRequest(method, a.url+path, strings.NewReader(input))
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header = headers.Clone()
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	if a.user != "" {
		req.SetBasicAuth(a.user, a.pass)
	}
	if input != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.client.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != status {
		a.t.Fatalf("%s %s: status %d, want %d, read error %v, body %s", method, path, res.StatusCode, status, err, body)
	}
	return res.Header, string(body)
}

func TestRunServesAuthenticatedApp(t *testing.T) {
	isolateAppEnvironment(t)
	t.Setenv("YTU_AUTH_USER", "tester")
	t.Setenv("YTU_AUTH_PASSWORD", "test-password")
	t.Setenv("YTU_OUTPUT_LABEL", "NAS Library")
	outputDir := t.TempDir()
	appTestWrite(t, filepath.Join(outputDir, "Recorded fixture.mp3"), "synthetic fixture bytes")
	app := startTestApp(t, appOptions{outputDir: outputDir, explicitOutput: true, maxConcurrency: 3, noBrowser: true, dataDir: t.TempDir()})

	headers, _ := app.request("GET", "/", "", nil, http.StatusUnauthorized)
	if !strings.HasPrefix(headers.Get("WWW-Authenticate"), "Basic ") || headers.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("authentication headers: %v", headers)
	}
	app.user, app.pass = "tester", "incorrect"
	app.request("GET", "/api/library", "", nil, http.StatusUnauthorized)
	app.pass = "test-password"
	for _, origin := range []string{"https://other.invalid", "http://%broken"} {
		app.request("DELETE", "/api/history", "", http.Header{"Origin": {origin}}, http.StatusForbidden)
	}

	_, page := app.request("GET", "/", "", http.Header{"Origin": {app.url}}, http.StatusOK)
	if !strings.Contains(page, "<title>ytu · Music Library</title>") {
		t.Fatal("index page is missing the app title")
	}

	for _, tc := range []struct {
		method string
		path   string
		input  string
		status int
	}{
		{"GET", "/api/jobs", "", 200},
		{"POST", "/api/jobs", "", 405},
		{"DELETE", "/api/jobs/missing", "", 404},
		{"POST", "/api/jobs/missing/retry", "", 404},
		{"PUT", "/api/jobs/missing", "", 405},
		{"GET", "/api/history", "", 200},
		{"DELETE", "/api/history", "", 204},
		{"PUT", "/api/history", "", 405},
		{"GET", "/api/settings", "", 200},
		{"PUT", "/api/settings", "", 405},
		{"POST", "/api/settings", `{"maxConcurrent":4}`, 200},
		{"GET", "/api/info", "", 405},
		{"POST", "/api/info", `{"url":"https://example.invalid/watch"}`, 400},
		{"GET", "/api/sync/targets", "", 200},
	} {
		app.request(tc.method, tc.path, tc.input, nil, tc.status)
	}

	_, body := app.request("PATCH", "/api/settings", `{"language":"en"}`, nil, http.StatusOK)
	var settings struct {
		Language          string `json:"language"`
		Port              int    `json:"port"`
		MaxDL             int    `json:"maxDL"`
		OutputDisplayPath string `json:"outputDisplayPath"`
	}
	if err := json.Unmarshal([]byte(body), &settings); err != nil || settings.Language != "en" ||
		settings.MaxDL != 4 || settings.Port <= 0 || settings.OutputDisplayPath != "NAS Library" {
		t.Fatalf("updated settings %s: %v", body, err)
	}

	_, library := app.request("GET", "/api/library", "", nil, http.StatusOK)
	if !strings.Contains(library, "Recorded fixture.mp3") {
		t.Fatalf("library did not include local fixture: %s", library)
	}
	headers, portion := app.request("GET", "/api/audio?file=Recorded%20fixture.mp3", "", http.Header{"Range": {"bytes=0-8"}}, http.StatusPartialContent)
	if portion != "synthetic" || headers.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("audio byte range: %q (%s)", portion, headers.Get("Content-Type"))
	}

	wsReq, err := http.NewRequest("GET", app.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	wsReq.SetBasicAuth(app.user, app.pass)
	dialer := websocket.Dialer{HandshakeTimeout: time.Second}
	socket, _, err := dialer.Dial("ws"+strings.TrimPrefix(app.url, "http")+"/ws/test-job", wsReq.Header)
	if err != nil {
		t.Fatalf("websocket connection: %v", err)
	}
	_ = socket.Close()
}

func TestRunKeepsUnavailableStorageMissing(t *testing.T) {
	home := isolateAppEnvironment(t)
	initial, err := parseAppOptions([]string{"-no-browser", "-data-dir", t.TempDir()}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	initialApp := startTestApp(t, initial)
	initialApp.request("POST", "/api/settings", `{"language":"en"}`, nil, http.StatusOK)
	initialApp.stop()
	if err := os.Remove(filepath.Join(home, "Downloads", "ytu")); err != nil {
		t.Fatalf("initial launch did not create default downloads directory: %v", err)
	}

	restarted := startTestApp(t, initial)
	status, body := restarted.request("GET", "/api/download-system", "", nil, http.StatusOK)
	if !strings.Contains(body, `"storageCode":"folder_missing"`) || status.Get("WWW-Authenticate") != "" {
		t.Fatalf("download system after restart: %s (%v)", body, status)
	}
	restarted.request("GET", "/api/library", "", nil, http.StatusServiceUnavailable)
	restarted.stop()
	if _, err := os.Stat(initial.outputDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing library root was recreated: %v", err)
	}

	initial.dataDir = t.TempDir()
	initial.outputDir = filepath.Join(t.TempDir(), "not-mounted")
	initial.explicitOutput = true
	explicit := startTestApp(t, initial)
	explicit.request("GET", "/api/library", "", nil, http.StatusServiceUnavailable)
	if _, err := os.Stat(initial.outputDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing configured mount was created: %v", err)
	}
}

func TestRunStartupErrors(t *testing.T) {
	isolateAppEnvironment(t)
	cases := []struct {
		name  string
		want  string
		setup func(*testing.T, *appOptions, net.Listener)
	}{
		{"auth-pair", "set both YTU_AUTH_USER", func(t *testing.T, _ *appOptions, _ net.Listener) {
			t.Setenv("YTU_AUTH_USER", "tester")
		}},
		{"auth-username", "without a colon", func(t *testing.T, _ *appOptions, _ net.Listener) {
			t.Setenv("YTU_AUTH_USER", "tester:invalid")
			t.Setenv("YTU_AUTH_PASSWORD", "test-password")
		}},
		{"output-dir", "cannot create output dir", func(t *testing.T, opts *appOptions, _ net.Listener) {
			opts.explicitOutput = false
			opts.outputDir = filepath.Join(t.TempDir(), "file")
			appTestWrite(t, opts.outputDir, "fixture")
		}},
		{"history", "history store", func(t *testing.T, opts *appOptions, _ net.Listener) {
			appTestWrite(t, filepath.Join(opts.dataDir, "history.json"), "{bad json")
		}},
		{"catalog", "library catalog", func(t *testing.T, opts *appOptions, _ net.Listener) {
			appTestWrite(t, filepath.Join(opts.dataDir, "catalog.json"), "{bad json")
		}},
		{"queue", "download queue", func(t *testing.T, opts *appOptions, _ net.Listener) {
			appTestWrite(t, filepath.Join(opts.dataDir, "jobs.json"), "{bad json")
		}},
		{"sync-config", "sync service", func(t *testing.T, _ *appOptions, _ net.Listener) {
			t.Setenv("YTU_DRIVE_CLIENT_ID", "partial-test-config")
		}},
		{"listener", "server error", func(t *testing.T, _ *appOptions, listener net.Listener) {
			if err := listener.Close(); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			listener := appTestListener(t)
			options := appOptions{dataDir: t.TempDir(), outputDir: t.TempDir(), explicitOutput: true, maxConcurrency: 3, noBrowser: true}
			tc.setup(t, &options, listener)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := run(ctx, listener, options); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestIsYtuRecognisesARunningCopy(t *testing.T) {
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "static/index.html") })
	other := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "<title>Another app</title>") })
	for name, test := range map[string]struct {
		handler http.Handler
		want    bool
	}{
		"open": {page, true}, "with Basic Auth": {requireBasicAuth(page, "user", "password"), true}, "another app": {other, false},
	} {
		server := httptest.NewServer(test.handler)
		if got := isYtu(server.URL); got != test.want {
			t.Errorf("%s: isYtu = %v, want %v", name, got, test.want)
		}
		server.Close()
		if isYtu(server.URL) {
			t.Errorf("%s: a stopped server was reported as running", name)
		}
	}
}

func TestCLIHelp(t *testing.T) {
	isolateAppEnvironment(t)
	previous := os.Args
	t.Cleanup(func() { os.Args = previous })
	os.Args = []string{"ytu", "-help"}
	main()
}

func TestBrowserLauncher(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell launcher")
	}
	isolateAppEnvironment(t)
	browser := "xdg-open"
	if runtime.GOOS == "darwin" {
		browser = "open"
	}
	path := filepath.Join(os.Getenv("PATH"), browser)
	appTestWrite(t, path, "#!/bin/sh\nprintf %s \"$1\" > \"$YTU_TEST_BROWSER_MARKER\"\n")
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "browser-url")
	t.Setenv("YTU_TEST_BROWSER_MARKER", marker)
	dataDir := t.TempDir()
	logPath := filepath.Join(dataDir, "logs")
	appTestWrite(t, logPath, "log destination is a regular file")
	app := startTestApp(t, appOptions{outputDir: t.TempDir(), explicitOutput: true, maxConcurrency: 3, dataDir: dataDir})
	app.request("GET", "/", "", nil, http.StatusOK)
	address := strings.Replace(app.url, "127.0.0.1", "localhost", 1)

	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline:
			t.Fatalf("launcher did not record %s", address)
		case <-tick.C:
			data, err := os.ReadFile(marker)
			if err == nil && string(data) == address {
				return
			}
		}
	}
}
