package internal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type driveTestTransport func(*http.Request) (*http.Response, error)

func (f driveTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func driveTestEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("YTU_DRIVE_CLIENT_ID", "test-client")
	t.Setenv("YTU_DRIVE_CLIENT_SECRET", "test-client-secret")
	t.Setenv("YTU_DRIVE_REDIRECT_URL", "https://ytu.test/api/google/callback")
	t.Setenv("YTU_DRIVE_FOLDER_ID", "")
	t.Setenv("YTU_DRIVE_TOKEN_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
}

func newDriveTest(t *testing.T) (*SyncService, string) {
	t.Helper()
	driveTestEnvironment(t)
	data := t.TempDir()
	dir := t.TempDir()
	settings, err := NewSettingsStore(data, Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewSyncService(settings, data)
	if err != nil {
		t.Fatal(err)
	}
	return service, dir
}

// Preserve the URL seen by the implementation and route only its configured
// Google hosts to the in-process HTTP server. No live endpoint is contacted.
func fakeDrive(t *testing.T, drive *syncDrive, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	drive.client.Transport = driveTestTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Hostname() {
		case "www.googleapis.com", "oauth2.googleapis.com":
		default:
			return nil, fmt.Errorf("unexpected destination: %s", r.URL.Hostname())
		}
		clone := r.Clone(r.Context())
		clone.URL.Scheme, clone.URL.Host = endpoint.Scheme, endpoint.Host
		clone.Host = r.URL.Host
		return server.Client().Transport.RoundTrip(clone)
	})
}

func expectDriveError(t *testing.T, err error, code string, status int, retryable bool) {
	t.Helper()
	var result *syncAPIError
	if !errors.As(err, &result) || result.code != code || result.status != status || result.retryable != retryable {
		t.Fatalf("got error %v, want %s (%d), retryable=%v", err, code, status, retryable)
	}
}

func driveResponse(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func TestDriveOAuthLifecycle(t *testing.T) {
	service, dir := newDriveTest(t)
	drive := service.drive
	var refreshed, revoked atomic.Int32
	fakeDrive(t, drive, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "oauth2.googleapis.com" || r.Method != http.MethodPost || r.ParseForm() != nil ||
			r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("unexpected OAuth request %v %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/token":
			if r.Form.Get("client_id") != "test-client" || r.Form.Get("client_secret") != "test-client-secret" {
				t.Error("missing client credentials")
			}
			switch r.Form.Get("grant_type") {
			case "authorization_code":
				if r.Form.Get("code") != "authorized" || r.Form.Get("redirect_uri") != drive.redirect {
					t.Error("wrong authorization parameters")
				}
				driveResponse(w, map[string]any{"access_token": "first-access", "refresh_token": "first-refresh", "expires_in": 3600})
			case "refresh_token":
				if r.Form.Get("refresh_token") != "first-refresh" {
					t.Error("wrong refresh token")
				}
				refreshed.Add(1)
				driveResponse(w, map[string]any{"access_token": "updated-access", "refresh_token": "updated-refresh", "expires_in": 3600})
			default:
				t.Errorf("unknown grant %s", r.Form.Get("grant_type"))
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/revoke":
			if r.Form.Get("token") != "updated-refresh" {
				t.Error("did not revoke the current token")
			}
			revoked.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			driveResponse(w, map[string]string{"error": "invalid_token"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	// Use the public HTTP routes to exercise authorization state and token persistence.
	mux := http.NewServeMux()
	service.Register(mux)
	callback := func(rawQuery string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/google/callback?"+rawQuery, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	if state := drive.status(); !state.Configured || state.Connected || state.Expired {
		t.Fatalf("unexpected initial state: %+v", state)
	}
	_, err := drive.access(context.Background())
	expectDriveError(t, err, "drive_login", 401, false)
	if response := callback("state=forged&code=authorized", nil); response.Code != 400 {
		t.Fatalf("forged callback accepted: %d", response.Code)
	}
	login := httptest.NewRecorder()
	mux.ServeHTTP(login, httptest.NewRequest(http.MethodGet, "/api/google/login", nil))
	cookies := login.Result().Cookies()
	if login.Code != http.StatusFound || len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure ||
		cookies[0].Path != "/api/google/callback" {
		t.Fatalf("wrong login redirect or state cookie: status=%d, cookies=%v", login.Code, cookies)
	}
	redirect, err := url.Parse(login.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	params := redirect.Query()
	if redirect.Host != "accounts.google.com" || params.Get("scope") != driveScope ||
		params.Get("state") != cookies[0].Value || params.Get("access_type") != "offline" {
		t.Fatalf("incorrect authorize URL: %s", redirect)
	}
	query := url.Values{"state": {cookies[0].Value}, "code": {"authorized"}}.Encode()
	accepted := callback(query, cookies[0])
	if accepted.Code != 200 || accepted.Header().Get("Cache-Control") != "no-store" || !drive.status().Connected ||
		!strings.Contains(accepted.Body.String(), "Đã kết nối") {
		t.Fatalf("callback not accepted: %d %s", accepted.Code, accepted.Body.String())
	}
	if replay := callback(query, cookies[0]); replay.Code != 400 {
		t.Fatalf("OAuth state could be replayed: %d", replay.Code)
	}
	stored, err := os.ReadFile(drive.file)
	if err != nil || bytes.Contains(stored, []byte("first-refresh")) {
		t.Fatalf("unexpected persisted token: read error %v, bytes %d", err, len(stored))
	}
	if info, err := os.Stat(drive.file); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credentials are not private: %v %v", info, err)
	}
	reloaded, err := newSyncDrive(filepath.Dir(drive.file))
	if err != nil || !reloaded.status().Connected {
		t.Fatalf("encrypted credentials did not reload: %v", err)
	}
	if access, err := drive.access(context.Background()); err != nil || access != "first-access" || refreshed.Load() != 0 {
		t.Fatalf("current access token not reused: %v", err)
	}
	drive.token.Expiry = time.Now().Add(-time.Minute)
	if access, err := drive.access(context.Background()); err != nil || access != "updated-access" || refreshed.Load() != 1 {
		t.Fatalf("access token did not refresh: %v", err)
	}
	reloaded, err = newSyncDrive(filepath.Dir(drive.file))
	if err != nil || reloaded.token.Refresh != "updated-refresh" {
		t.Fatalf("rotated token did not persist: %v", err)
	}
	stop := func() {}
	service.active = &syncRun{status: SyncStatus{Target: "drive"}, stop: stop, dir: dir}
	logout := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/google/logout", nil))
		return w
	}
	if w := logout(); w.Code != 409 || revoked.Load() != 0 {
		t.Fatalf("logout during active sync was not blocked: %d", w.Code)
	}
	service.active = nil
	if w := logout(); w.Code != 200 || revoked.Load() != 1 || drive.status().Connected {
		t.Fatalf("logout did not revoke and clear the token: %d", w.Code)
	}
	if _, err := os.Stat(drive.file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("token file remained after logout: %v", err)
	}
	if w := logout(); w.Code != 200 || revoked.Load() != 1 {
		t.Fatalf("second logout should be idempotent: %d", w.Code)
	}
}

func TestDriveConfigurationAndCorruptState(t *testing.T) {
	for _, key := range []string{"YTU_DRIVE_CLIENT_ID", "YTU_DRIVE_CLIENT_SECRET", "YTU_DRIVE_REDIRECT_URL", "YTU_DRIVE_FOLDER_ID", "YTU_DRIVE_TOKEN_KEY"} {
		t.Setenv(key, "")
	}
	t.Run("disabled", func(t *testing.T) {
		d, err := newSyncDrive(t.TempDir())
		if err != nil || d.status().Configured {
			t.Fatalf("unconfigured provider should remain disabled: %v", err)
		}
		_, err = d.access(context.Background())
		expectDriveError(t, err, "drive_not_configured", 503, false)
		s := &SyncService{drive: d}
		w := httptest.NewRecorder()
		s.handleDriveLogin(w, httptest.NewRequest("GET", "/api/google/login", nil))
		if w.Code != 503 {
			t.Fatalf("disabled login returned %d", w.Code)
		}
	})
	for _, tc := range []struct{ key, value, issue string }{
		{"YTU_DRIVE_CLIENT_ID", "", "Drive needs"},
		{"YTU_DRIVE_TOKEN_KEY", "not-base64", "Drive needs"},
		{"YTU_DRIVE_TOKEN_KEY", base64.StdEncoding.EncodeToString([]byte{1}), "Drive needs"},
		{"YTU_DRIVE_REDIRECT_URL", "http://ytu.test/api/google/callback", "REDIRECT"},
		{"YTU_DRIVE_REDIRECT_URL", "https://ytu.test/api/google/callback?foo=bar", "REDIRECT"},
		{"YTU_DRIVE_REDIRECT_URL", "https://me:pw@ytu.test/api/google/callback", "REDIRECT"},
		{"YTU_DRIVE_FOLDER_ID", "../x", "FOLDER_ID"},
	} {
		t.Run(tc.key+" "+tc.value, func(t *testing.T) {
			driveTestEnvironment(t)
			t.Setenv(tc.key, tc.value)
			if _, err := newSyncDrive(t.TempDir()); err == nil || !strings.Contains(err.Error(), tc.issue) {
				t.Fatalf("invalid config accepted: %v", err)
			}
		})
	}
	t.Run("corrupt token", func(t *testing.T) {
		driveTestEnvironment(t)
		dir := t.TempDir()
		tokenPath := filepath.Join(dir, "drive-sync-token.enc")
		for _, input := range [][]byte{[]byte("short"), bytes.Repeat([]byte{2}, 40)} {
			if err := os.WriteFile(tokenPath, input, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := newSyncDrive(dir); err == nil || !strings.Contains(err.Error(), "encrypted Drive credentials") {
				t.Fatalf("corrupt token accepted: %v", err)
			}
		}
	})
}

func TestDriveExpiredGrantAndOAuthFailures(t *testing.T) {
	service, _ := newDriveTest(t)
	d := service.drive
	var mode atomic.Int32
	fakeDrive(t, d, func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			driveResponse(w, map[string]any{"access_token": "access", "expires_in": 3600})
		case 1:
			w.WriteHeader(400)
			driveResponse(w, map[string]string{"error": "invalid_grant"})
		case 2:
			_, _ = io.WriteString(w, "not json")
		case 3:
			w.WriteHeader(502)
			driveResponse(w, map[string]string{"error": "upstream_error"})
		}
	})
	expectDriveError(t, d.login(context.Background(), "code"), "drive_refresh_missing", 409, false)
	d.token = driveCredentials{Access: "expired", Refresh: "expired-refresh", Expiry: time.Now().Add(-time.Hour)}
	mode.Store(1)
	_, err := d.access(context.Background())
	expectDriveError(t, err, "drive_expired", 401, false)
	if state := d.status(); !state.Expired || state.Connected {
		t.Fatalf("invalid grant did not expire the session: %+v", state)
	}
	mode.Store(2)
	_, err = d.access(context.Background())
	expectDriveError(t, err, "drive_expired", 401, false)
	expectDriveError(t, d.login(context.Background(), "code"), "drive_network", 503, true)
	mode.Store(3)
	expectDriveError(t, d.login(context.Background(), "code"), "drive_network", 503, true)

	mux := http.NewServeMux()
	service.Register(mux)
	nextLogin := func() *http.Cookie {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/google/login", nil))
		return w.Result().Cookies()[0]
	}
	for _, tc := range []struct {
		name  string
		code  string
		stale bool
		want  int
	}{
		{"canceled", "", false, 200},
		{"failed", "code", false, 503},
		{"stale", "code", true, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cookie := nextLogin()
			if tc.stale {
				d.pendingState[cookie.Value] = time.Now().Add(-time.Minute)
			}
			req := httptest.NewRequest(http.MethodGet, "/api/google/callback?"+url.Values{"state": {cookie.Value}, "code": {tc.code}}.Encode(), nil)
			req.AddCookie(cookie)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

func driveDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestDriveAccount(t *testing.T) {
	service, _ := newDriveTest(t)
	drive := service.drive
	var asked atomic.Int32
	broken, revoked := true, false
	fakeDrive(t, drive, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" && revoked {
			w.WriteHeader(http.StatusBadRequest)
			driveResponse(w, map[string]string{"error": "invalid_grant"})
			return
		}
		if broken {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		asked.Add(1)
		driveResponse(w, map[string]any{"user": map[string]string{"displayName": "An", "emailAddress": "an@example.com"}})
	})
	mux := http.NewServeMux()
	service.Register(mux)
	read := func(status int, want driveAccount) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/google/account", nil))
		var got driveAccount
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != status || got != want {
			t.Fatalf("got %d %+v, want %d %+v", w.Code, got, status, want)
		}
	}
	read(200, driveAccount{})
	drive.token = driveCredentials{Access: "test-access", Refresh: "first", Expiry: time.Now().Add(time.Hour)}
	read(503, driveAccount{})
	broken = false
	owner := driveAccount{Connected: true, Name: "An", Email: "an@example.com"}
	read(200, owner)
	read(200, owner)
	drive.token.Refresh = "second"
	read(200, owner)
	if asked.Load() != 2 {
		t.Fatalf("asked Google %d times, want once per sign-in", asked.Load())
	}
	revoked, drive.token.Expiry = true, time.Time{}
	read(200, driveAccount{Expired: true})
	read(200, driveAccount{Expired: true})
}

func TestDriveInventoryCopyAndTrash(t *testing.T) {
	service, dir := newDriveTest(t)
	drive := service.drive
	drive.token = driveCredentials{Access: "test-access", Expiry: time.Now().Add(time.Hour)}
	localBytes := []byte("generated local transport fixture")
	remoteBytes := []byte("generated remote transport fixture")
	remoteDigest := driveDigest(remoteBytes)
	remoteStamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	remoteFile := driveFile{
		ID: "remote-track", Name: "Remote.mp3", Size: strconv.Itoa(len(remoteBytes)), Modified: remoteStamp,
		SHA256: remoteDigest, Properties: map[string]string{
			"seconds": "3.5", "quality": "320k", "videoId": "abcdefg", "kbps": "320", "title": "Remote title", "artist": "Test artist",
		},
	}
	var created, searched, pages, uploads, patches, media, trashed, rateLimits atomic.Int32
	fakeDrive(t, drive, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "www.googleapis.com" || r.Header.Get("Authorization") != "Bearer test-access" {
			t.Error("missing authenticated Drive request")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /drive/v3/files":
			q := r.URL.Query().Get("q")
			if strings.Contains(q, driveMIME) {
				searched.Add(1)
				driveResponse(w, driveList{})
			} else if strings.Contains(q, "'music-folder' in parents") {
				pages.Add(1)
				switch r.URL.Query().Get("pageToken") {
				case "":
					driveResponse(w, driveList{Files: []driveFile{remoteFile, {ID: "bad", Name: "file.txt", Size: "1"}}, Next: "next"})
				case "next":
					driveResponse(w, driveList{Files: []driveFile{{ID: "second-track", Name: "Another.ogg", Size: "2", Modified: remoteStamp, Properties: map[string]string{"sha256": "fallback"}}}})
				default:
					t.Error("did not carry Drive's page token forward")
					w.WriteHeader(http.StatusBadRequest)
				}
			} else {
				t.Errorf("wrong inventory filter: %q", q)
				w.WriteHeader(400)
			}
		case "POST /drive/v3/files":
			var value struct {
				Name, MimeType string
				AppProperties  map[string]string
			}
			_ = json.NewDecoder(r.Body).Decode(&value)
			if value.Name != "ytu" || value.MimeType != driveMIME || value.AppProperties["ytuSyncFolder"] != "true" {
				t.Errorf("wrong new folder: %+v", value)
			}
			created.Add(1)
			driveResponse(w, driveFile{ID: "music-folder"})
		case "GET /drive/v3/files/music-folder":
			driveResponse(w, map[string]any{"name": "ytu", "mimeType": driveMIME, "trashed": false})
		case "GET /drive/v3/about":
			driveResponse(w, map[string]any{"storageQuota": map[string]string{"limit": "4000", "usage": "1000"}, "user": map[string]string{"displayName": "An", "emailAddress": "an@example.com"}})
		case "GET /drive/v3/files/generateIds":
			driveResponse(w, map[string][]string{"ids": {"staged-track"}})
		case "GET /drive/v3/files/remote-track":
			if r.URL.Query().Get("alt") == "media" {
				media.Add(1)
				_, _ = w.Write(remoteBytes)
			} else {
				driveResponse(w, remoteFile)
			}
		case "POST /upload/drive/v3/files", "PATCH /upload/drive/v3/files/remote-track":
			body := map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if r.URL.Query().Get("uploadType") != "resumable" ||
				r.Header.Get("X-Upload-Content-Type") != "audio/mpeg" ||
				r.Header.Get("X-Upload-Content-Length") != strconv.Itoa(len(localBytes)) ||
				body["mimeType"] != "audio/mpeg" {
				t.Errorf("invalid resumable upload setup: %v", body)
			}
			if r.Method == http.MethodPost {
				if parents, ok := body["parents"].([]any); !ok || len(parents) != 1 || parents[0] != "music-folder" ||
					body["id"] != "staged-track" || !strings.Contains(fmt.Sprint(body["name"]), "MP3") {
					t.Errorf("create would not preserve both versions: %v", body)
				}
			} else {
				patches.Add(1)
				if body["name"] != "Remote.mp3" || body["id"] != nil {
					t.Errorf("wrong replacement metadata: %v", body)
				}
			}
			w.Header().Set("Location", "https://www.googleapis.com/upload/drive/v3/resume")
		case "PUT /upload/drive/v3/resume":
			data, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Equal(data, localBytes) {
				t.Errorf("retry did not send complete original data: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if rateLimits.Add(1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			uploads.Add(1)
			w.WriteHeader(http.StatusCreated)
		case "PATCH /drive/v3/files/remote-track":
			data := map[string]bool{}
			_ = json.NewDecoder(r.Body).Decode(&data)
			if !data["trashed"] {
				t.Error("remote file was not moved to Drive trash")
			}
			trashed.Add(1)
		default:
			t.Errorf("unexpected Drive call: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	sourcePath := filepath.Join(dir, "Local.mp3")
	if err := os.WriteFile(sourcePath, localBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	left := SyncVersion{
		File: "Local.mp3", Type: "mp3", Title: "Local", Quality: "128k", Kbps: 128, Bytes: info.Size(),
		Digest: driveDigest(localBytes), Stamp: info.ModTime().UTC().Format(time.RFC3339Nano),
	}
	library, quota, place, err := drive.inventory(context.Background())
	if err != nil || len(library) != 2 || place != "Google Drive / ytu" ||
		!quota.Known || quota.Total != 4000 || quota.Free != 3000 {
		t.Fatalf("unexpected inventory: %v %+v %+v %q", err, library, quota, place)
	}
	right := library[0]
	if right.ID != "remote-track" || right.Title != "Remote title" || right.Artist != "Test artist" ||
		right.Kbps != 320 || right.Seconds != 3.5 || right.Digest != remoteDigest || right.Stamp != remoteStamp.Format(time.RFC3339Nano) ||
		library[1].Title != "Another" || library[1].Digest != "fallback" || created.Load() != 1 || searched.Load() != 1 || pages.Load() != 2 {
		t.Fatalf("metadata or pagination lost: %+v", library)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := &syncRun{status: SyncStatus{ID: "run", Target: "drive", Total: 3}, dir: dir, stop: cancel, plan: SyncPlan{
		Items: []SyncPlanItem{
			{Action: "deleteRight", Right: &right},
			{Action: "skip", Right: &right},
			{Action: "both", Left: &left, Right: &right, LeftTo: syncVersionName(right), RightTo: syncVersionName(left)},
			{Action: "toRight", Left: &left, Right: &right, RightTo: right.File},
		},
	}}
	service.active = run
	service.runDrive(ctx, run)
	if service.active != nil || service.last.State != "done" || service.last.Completed != 3 ||
		len(service.last.Failed) != 0 || uploads.Load() != 2 || patches.Load() != 1 || media.Load() != 1 || trashed.Load() != 1 {
		t.Fatalf("wrong completion status or transport activity: %+v", service.last)
	}
	downloaded, err := os.ReadFile(filepath.Join(dir, syncVersionName(right)))
	if err != nil || !bytes.Equal(downloaded, remoteBytes) {
		t.Fatalf("remote version was not retained locally: %v", err)
	}
	original, err := os.ReadFile(sourcePath)
	if err != nil || !bytes.Equal(original, localBytes) {
		t.Fatalf("keep-both changed local file: %v", err)
	}
}

func TestDriveRequestErrorsAndCanceledDelete(t *testing.T) {
	service, dir := newDriveTest(t)
	drive := service.drive
	drive.token = driveCredentials{Access: "access", Expiry: time.Now().Add(time.Hour), Folder: "music-folder"}
	var patchCalls atomic.Int32
	fakeDrive(t, drive, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/drive/v3/forbidden":
			w.WriteHeader(http.StatusForbidden)
		case "/drive/v3/missing", "/drive/v3/files/unavailable":
			w.WriteHeader(http.StatusNotFound)
		case "/drive/v3/limit":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"errors":[{"reason":"userRateLimitExceeded"}]}}`)
		case "/drive/v3/quota":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"errors":[{"reason":"storageQuotaExceeded"}]}}`)
		case "/drive/v3/unexpected":
			w.WriteHeader(http.StatusBadGateway)
		case "/drive/v3/expired":
			w.WriteHeader(http.StatusUnauthorized)
		case "/drive/v3/files/music-folder":
			_, _ = io.WriteString(w, `{"name":"ytu","mimeType":"application/vnd.google-apps.folder","trashed":true}`)
		case "/drive/v3/files":
			_, _ = io.WriteString(w, `{"incompleteSearch":true}`)
		default:
			if r.Method == http.MethodPatch {
				patchCalls.Add(1)
			}
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	for _, tc := range []struct {
		path, code string
		status     int
		retry      bool
	}{
		{"forbidden", "drive_permission", 403, false},
		{"missing", "drive_missing", 404, false},
		{"limit", "drive_rate_limit", 429, true},
		{"quota", "sync_remote_space", 409, false},
		{"unexpected", "drive_network", 503, true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			_, err := drive.request(context.Background(), http.MethodGet, driveAPI+tc.path, nil, -1, nil)
			expectDriveError(t, err, tc.code, tc.status, tc.retry)
		})
	}
	_, _, _, err := drive.inventory(context.Background())
	expectDriveError(t, err, "drive_missing", 404, false)
	_, err = drive.list(context.Background(), "items", "id")
	expectDriveError(t, err, "drive_inventory_partial", 503, true)
	_, err = drive.checkVersion(context.Background(), SyncVersion{ID: "../bad"})
	expectDriveError(t, err, "sync_item_invalid", 400, false)

	victimPath := filepath.Join(dir, "Keep.mp3")
	victimBytes := []byte("untouched after a failed copy")
	if err := os.WriteFile(victimPath, victimBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	victim := SyncVersion{ID: "victim", Type: "mp3", File: "Keep.mp3", Title: "Keep"}
	missing := SyncVersion{ID: "unavailable", File: "Missing.mp3", Title: "Missing"}
	row := []SyncPlanItem{{Action: "deleteRight", Right: &victim}, {Action: "deleteLeft", Left: &victim}, {Action: "toLeft", Right: &missing}}
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if canceled {
			cancel()
		}
		run := &syncRun{status: SyncStatus{Target: "drive", Total: len(row)}, plan: SyncPlan{Items: row}, stop: cancel, dir: dir}
		service.active = run
		service.runDrive(ctx, run)
		if canceled {
			if service.last.State != "stopped" || service.last.Completed != 0 {
				t.Fatalf("canceled run moved data: %+v", service.last)
			}
		} else if service.last.State != "done" || len(service.last.Failed) != 3 || service.last.Code != "sync_copies_incomplete" {
			t.Fatalf("failed copies did not block all deletions: %+v", service.last)
		}
	}
	if actual, err := os.ReadFile(victimPath); err != nil || !bytes.Equal(actual, victimBytes) || patchCalls.Load() != 0 {
		t.Fatalf("file was removed after failed copies: %v", err)
	}
	_, err = drive.request(context.Background(), http.MethodGet, driveAPI+"expired", nil, -1, nil)
	expectDriveError(t, err, "drive_expired", 401, false)
	if !drive.token.Expiry.IsZero() {
		t.Fatal("401 should force a new access token on the next request")
	}
}

func TestDriveRetryStopsPromptly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	attempts := 0
	err := retryDrive(ctx, func() error {
		attempts++
		cancel()
		return syncErr(429, "drive_rate_limit", true)
	})
	if !errors.Is(err, context.Canceled) || attempts != 1 {
		t.Fatalf("canceled backoff should not retry, attempts=%d error=%v", attempts, err)
	}
}

func TestDriveInventoryRejectsAnIncompleteOrUnavailableFolder(t *testing.T) {
	for _, tc := range []struct {
		name, folder, code    string
		status, expectedPages int
		retryable             bool
	}{
		{"unavailable folder", "saved-folder", "drive_missing", 404, 0, false},
		{"trashed folder", "saved-folder", "drive_missing", 404, 0, false},
		{"cannot discover folder", "", "drive_permission", 403, 1, false},
		{"cannot create folder", "", "drive_permission", 403, 1, false},
		{"invalid discovered folder", "", "drive_network", 503, 1, true},
		{"partial listing", "", "drive_inventory_partial", 503, 2, true},
		{"excessive listing", "saved-folder", "sync_inventory_too_large", 400, 40, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, _ := newDriveTest(t)
			d := service.drive
			d.token = driveCredentials{Access: "test-access", Expiry: time.Now().Add(time.Hour), Folder: tc.folder}
			var pages atomic.Int32
			fakeDrive(t, d, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /drive/v3/files/saved-folder":
					switch tc.name {
					case "unavailable folder":
						w.WriteHeader(http.StatusNotFound)
					case "trashed folder":
						driveResponse(w, map[string]any{"name": "ytu", "mimeType": driveMIME, "trashed": true})
					default:
						driveResponse(w, map[string]any{"name": "ytu", "mimeType": driveMIME})
					}
				case "GET /drive/v3/files":
					pages.Add(1)
					if strings.Contains(r.URL.Query().Get("q"), driveMIME) {
						switch tc.name {
						case "cannot discover folder":
							w.WriteHeader(http.StatusForbidden)
						case "cannot create folder":
							driveResponse(w, driveList{})
						case "invalid discovered folder":
							driveResponse(w, driveList{Files: []driveFile{{ID: "../not-a-folder"}}})
						default:
							driveResponse(w, driveList{Files: []driveFile{{ID: "saved-folder"}}})
						}
						return
					}
					driveResponse(w, driveList{Incomplete: tc.name == "partial listing", Next: "further-page",
						Files: []driveFile{{ID: "track", Name: "Track.mp3", Size: "128"}}})
				case "POST /drive/v3/files":
					w.WriteHeader(http.StatusForbidden)
				default:
					t.Errorf("unexpected Drive request: %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			files, space, place, err := d.inventory(context.Background())
			expectDriveError(t, err, tc.code, tc.status, tc.retryable)
			if files != nil || space.Known || place != "" || int(pages.Load()) != tc.expectedPages {
				t.Fatalf("unexpected inventory for %s, files=%v space=%+v place=%q pages=%d", tc.name, files, space, place, pages.Load())
			}
		})
	}
}

func TestDriveLogoutKeepsCredentialsOnFailure(t *testing.T) {
	service, _ := newDriveTest(t)
	d := service.drive
	d.token = driveCredentials{Access: "original-access", Refresh: "original-refresh", Expiry: time.Now().Add(time.Hour)}
	if err := d.persist(d.token); err != nil {
		t.Fatal(err)
	}
	var refuses atomic.Bool
	fakeDrive(t, d, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/revoke" {
			t.Errorf("unexpected OAuth request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if refuses.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		driveResponse(w, map[string]string{"error": "invalid_token"})
	})
	logout := func(ctx context.Context, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		service.handleDriveLogout(w, httptest.NewRequest(http.MethodPost, "/api/google/logout", nil).WithContext(ctx))
		if w.Code != status {
			t.Fatalf("got status %d, want %d: %s", w.Code, status, w.Body.String())
		}
	}
	checkStored := func() {
		t.Helper()
		if _, err := os.Stat(d.file); err != nil || !d.status().Connected {
			t.Fatalf("transient remote failure lost stored credentials: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	logout(ctx, http.StatusServiceUnavailable)
	checkStored()
	refuses.Store(true)
	logout(context.Background(), http.StatusForbidden)
	checkStored()
	refuses.Store(false)
	logout(context.Background(), http.StatusOK)
	if _, err := os.Stat(d.file); !errors.Is(err, os.ErrNotExist) || d.status().Connected {
		t.Fatalf("already invalid credentials should have been cleared: %v", err)
	}
}

func TestDriveLoginLimitsPendingStatesAndRequiresDurableTokens(t *testing.T) {
	service, _ := newDriveTest(t)
	d := service.drive
	future := time.Now().Add(time.Hour)
	for i := 0; i < 64; i++ {
		d.pendingState[strconv.Itoa(i)] = future
	}
	request := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		service.handleDriveLogin(w, httptest.NewRequest(http.MethodGet, "/api/google/login", nil))
		return w
	}
	if w := request(); w.Code != http.StatusTooManyRequests || w.Header().Get("Location") != "" {
		t.Fatalf("state limit should prevent additional auth redirects: %d", w.Code)
	}
	d.pendingState["0"] = time.Now().Add(-time.Hour)
	if w := request(); w.Code != http.StatusFound || len(d.pendingState) != 64 {
		t.Fatalf("expired state should free a slot: %d, pending=%d", w.Code, len(d.pendingState))
	}
	if _, found := d.pendingState["0"]; found {
		t.Fatal("expired state still pending")
	}
	fakeDrive(t, d, func(w http.ResponseWriter, r *http.Request) {
		driveResponse(w, map[string]any{"access_token": "unpersisted-access", "refresh_token": "unpersisted-refresh", "expires_in": 3600})
	})
	d.file = filepath.Join(t.TempDir(), "missing", "drive-token")
	if err := d.login(context.Background(), "code"); !errors.Is(err, os.ErrNotExist) || d.status().Connected {
		t.Fatalf("login should fail when credentials cannot be saved: %v", err)
	}
	d.token = driveCredentials{Access: "old-access", Refresh: "old-refresh", Expiry: time.Now().Add(-time.Hour)}
	if _, err := d.access(context.Background()); !errors.Is(err, os.ErrNotExist) || d.token.Access != "old-access" {
		t.Fatalf("failed refresh should preserve prior credentials: %v", err)
	}
}
