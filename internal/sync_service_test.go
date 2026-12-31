package internal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type syncTestAPI struct {
	t       *testing.T
	handler http.Handler
	service *SyncService
	dir     string
}

func newSyncTestAPI(t *testing.T) syncTestAPI {
	t.Helper()
	// OAuth configuration belongs to the caller. Keep the USB fixtures isolated.
	for _, key := range []string{"YTU_DRIVE_CLIENT_ID", "YTU_DRIVE_CLIENT_SECRET", "YTU_DRIVE_REDIRECT_URL", "YTU_DRIVE_TOKEN_KEY"} {
		t.Setenv(key, "")
	}
	dir := t.TempDir()
	config := t.TempDir()
	settings, err := NewSettingsStore(config, Settings{OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewSyncService(settings, config)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	service.Register(mux)
	return syncTestAPI{t, mux, service, dir}
}

func (api syncTestAPI) writeFile(name, contents string) {
	api.t.Helper()
	if err := os.WriteFile(filepath.Join(api.dir, name), []byte(contents), 0o600); err != nil {
		api.t.Fatal(err)
	}
}

func (api syncTestAPI) response(method, target string, body io.Reader, client string, status int) *httptest.ResponseRecorder {
	api.t.Helper()
	request := httptest.NewRequest(method, target, body)
	if client != "" {
		request.Header.Set("X-Ytu-Sync", client)
	}
	result := httptest.NewRecorder()
	api.handler.ServeHTTP(result, request)
	if result.Code != status {
		api.t.Fatalf("%s %s: got %d, want %d: %s", method, target, result.Code, status, result.Body.String())
	}
	return result
}

func (api syncTestAPI) json(method, target, client string, data any, status int) *httptest.ResponseRecorder {
	api.t.Helper()
	encoded, err := json.Marshal(data)
	if err != nil {
		api.t.Fatal(err)
	}
	return api.response(method, target, bytes.NewReader(encoded), client, status)
}

func decodeSyncTest[T any](t *testing.T, result *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.NewDecoder(result.Body).Decode(&value); err != nil {
		t.Fatalf("reading sync response: %v", err)
	}
	return value
}

func (api syncTestAPI) requireCode(result *httptest.ResponseRecorder, code string) {
	api.t.Helper()
	value := decodeSyncTest[struct{ Code string }](api.t, result)
	if value.Code != code {
		api.t.Fatalf("error code = %q, want %q", value.Code, code)
	}
}

func testPeerFile(name, contents string) SyncVersion {
	digest := sha256.Sum256([]byte(contents))
	return SyncVersion{
		File: name, Title: strings.TrimSuffix(name, filepath.Ext(name)), Type: syncFileType(name),
		Bytes: int64(len(contents)), Digest: hex.EncodeToString(digest[:]), Stamp: "1",
	}
}

func testUSBInventory(mode string, right ...SyncVersion) syncInventory {
	return syncInventory{Target: "usb", Peer: "Temporary USB", Available: true, Right: right,
		Options: SyncOptions{Mode: mode, Policy: "quality"}}
}

func (api syncTestAPI) getPlan(data syncInventory) SyncPlan {
	api.t.Helper()
	return decodeSyncTest[SyncPlan](api.t, api.json("POST", "/api/sync/plan", "", data, http.StatusOK))
}

type testSyncSession struct {
	Status SyncStatus
	Client string
}

func (api syncTestAPI) start(data syncInventory, plan SyncPlan) testSyncSession {
	api.t.Helper()
	data.PlanID = plan.ID
	started := decodeSyncTest[testSyncSession](api.t, api.json("POST", "/api/sync/run", "", data, http.StatusAccepted))
	if started.Status.ID == "" || started.Client == "" || started.Status.State != "running" {
		api.t.Fatalf("invalid running session: %+v", started)
	}
	return started
}

func (session testSyncSession) endpoint(name string, key ...string) string {
	params := url.Values{"run": {session.Status.ID}}
	if len(key) != 0 {
		params.Set("key", key[0])
	}
	return "/api/sync/" + name + "?" + params.Encode()
}

func syncPlanAction(t *testing.T, plan SyncPlan, action string) SyncPlanItem {
	t.Helper()
	for _, row := range plan.Items {
		if row.Action == action {
			return row
		}
	}
	t.Fatalf("plan has no %s action: %+v", action, plan.Items)
	return SyncPlanItem{}
}

func TestSyncUSBHTTPTransfers(t *testing.T) {
	api := newSyncTestAPI(t)
	api.writeFile("local.mp3", "local file bytes")
	api.writeFile("same.mp3", "same bytes")
	api.writeFile("notes.txt", "not a song")
	api.writeFile("empty.mp3", "")
	api.writeFile(".hidden.mp3", "a hidden file")
	if err := os.Symlink("local.mp3", filepath.Join(api.dir, "alias.mp3")); err != nil {
		t.Fatal(err)
	}
	targets := decodeSyncTest[struct {
		LocalPath string
		Local     SyncCapacity
	}](t, api.response("GET", "/api/sync/targets", nil, "", http.StatusOK))
	if targets.LocalPath != api.dir || !targets.Local.Known || targets.Local.Free <= 0 {
		t.Fatalf("invalid local target: %+v", targets)
	}
	idle := decodeSyncTest[SyncStatus](t, api.response("GET", "/api/sync/status", nil, "", http.StatusOK))
	if idle.State != "idle" {
		t.Fatalf("not initially idle: %+v", idle)
	}

	const remoteBytes = "target file bytes"
	input := testUSBInventory("merge", testPeerFile("remote.mp3", remoteBytes), testPeerFile("same.mp3", "same bytes"))
	plan := api.getPlan(input)
	if len(plan.Items) != 3 || plan.Blocked != "" || plan.Local.Require <= int64(len(remoteBytes)) ||
		plan.Remote.Require <= int64(len("local file bytes")) {
		t.Fatalf("plan did not account for transfers and staging: %+v", plan)
	}
	if repeat := api.getPlan(input); repeat.ID != plan.ID {
		t.Fatalf("unchanged inventory changed the plan ID: %q -> %q", plan.ID, repeat.ID)
	}

	push := syncPlanAction(t, plan, "toRight")
	pull := syncPlanAction(t, plan, "toLeft")
	same := syncPlanAction(t, plan, "skip")
	if push.Left.File != "local.mp3" || pull.Right.File != "remote.mp3" || same.Kind != "same" {
		t.Fatalf("incorrect operation destinations: %+v", plan.Items)
	}
	session := api.start(input, plan)
	if session.Status.Total != 2 {
		t.Errorf("total = %d, want two changed tracks", session.Status.Total)
	}

	input.PlanID = plan.ID
	api.requireCode(api.json("POST", "/api/sync/run", "", input, http.StatusConflict), "sync_running")
	api.requireCode(api.response("GET", session.endpoint("file", push.Key), nil, "other-client", http.StatusConflict), "sync_session_invalid")
	api.requireCode(api.response("GET", session.endpoint("file", "no-such-item"), nil, session.Client, http.StatusNotFound), "sync_item_missing")
	api.requireCode(api.response("GET", session.endpoint("file", pull.Key), nil, session.Client, http.StatusBadRequest), "sync_item_invalid")
	api.requireCode(api.response("PUT", session.endpoint("file", push.Key), nil, session.Client, http.StatusBadRequest), "sync_item_invalid")

	result := api.response("GET", session.endpoint("file", push.Key), nil, session.Client, http.StatusOK)
	if result.Body.String() != "local file bytes" || result.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("transfer returned %q with content type %q", result.Body.String(), result.Header().Get("Content-Type"))
	}
	api.requireCode(api.response("PUT", session.endpoint("file", pull.Key), strings.NewReader("incorrect bytes"), session.Client, http.StatusConflict), "sync_copy_invalid")
	if _, err := os.Stat(filepath.Join(api.dir, "remote.mp3")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an invalid download was published: %v", err)
	}
	api.response("PUT", session.endpoint("file", pull.Key), strings.NewReader(remoteBytes), session.Client, http.StatusOK)
	if got, err := os.ReadFile(filepath.Join(api.dir, "remote.mp3")); err != nil || string(got) != remoteBytes {
		t.Fatalf("transferred bytes = %q, error: %v", got, err)
	}
	staged, err := filepath.Glob(filepath.Join(api.dir, ".ytu-sync-*"))
	if err != nil || len(staged) != 0 {
		t.Fatalf("transfer staging was not cleared: %v, %v", staged, err)
	}

	api.requireCode(api.json("POST", session.endpoint("progress"), session.Client, syncProgress{Completed: 3}, http.StatusConflict), "sync_session_invalid")
	api.requireCode(api.json("POST", session.endpoint("progress"), session.Client, syncProgress{Completed: 0, Failed: []string{"bad"}}, http.StatusConflict), "sync_session_invalid")
	status := decodeSyncTest[SyncStatus](t, api.json("POST", session.endpoint("progress"), session.Client, syncProgress{Completed: 2, Current: "Remote"}, http.StatusOK))
	if status.Completed != 2 || status.Current != "Remote" || status.State != "running" {
		t.Fatalf("invalid progress: %+v", status)
	}
	api.requireCode(api.json("POST", session.endpoint("finish"), session.Client, syncProgress{Completed: 1, State: "done"}, http.StatusConflict), "sync_session_invalid")
	ended := decodeSyncTest[SyncStatus](t, api.json("POST", session.endpoint("finish"), session.Client, syncProgress{Completed: 2, State: "done"}, http.StatusOK))
	if ended.Completed != 2 || ended.State != "done" || ended.Current != "" {
		t.Fatalf("invalid completion: %+v", ended)
	}
	saved := decodeSyncTest[SyncStatus](t, api.response("GET", "/api/sync/status", nil, "", http.StatusOK))
	if saved.State != ended.State || saved.ID != ended.ID {
		t.Fatalf("completion not visible to a second client: %+v", saved)
	}
}

func TestSyncUSBHTTPDeletionRequiresConfirmationAndVerifiedCopies(t *testing.T) {
	api := newSyncTestAPI(t)
	api.writeFile("delete.mp3", "old bytes")
	const remoteBytes = "import bytes"
	input := testUSBInventory("fromTarget", testPeerFile("incoming.mp3", remoteBytes))
	input.Options.Delete = true

	plan := api.getPlan(input)
	if !plan.Wipes || len(plan.Deletes) != 1 || plan.Deletes[0] != "delete" || plan.Blocked != "" {
		t.Fatalf("incorrect deletion warning: %+v", plan)
	}
	trash := syncPlanAction(t, plan, "deleteLeft")
	remote := syncPlanAction(t, plan, "toLeft")

	input.PlanID = plan.ID
	api.requireCode(api.json("POST", "/api/sync/run", "", input, http.StatusConflict), "sync_confirmation_required")
	input.Approve, input.Automatic = true, true
	api.requireCode(api.json("POST", "/api/sync/run", "", input, http.StatusConflict), "sync_confirmation_required")
	input.Automatic = false
	session := api.start(input, plan)

	api.requireCode(api.response("DELETE", session.endpoint("file", remote.Key), nil, session.Client, http.StatusBadRequest), "sync_item_invalid")
	api.requireCode(api.response("DELETE", session.endpoint("file", trash.Key), nil, session.Client, http.StatusConflict), "sync_copies_incomplete")
	api.json("POST", session.endpoint("progress"), session.Client, syncProgress{Completed: 1, Failed: []string{remote.Key}}, http.StatusOK)
	api.requireCode(api.response("DELETE", session.endpoint("file", trash.Key), nil, session.Client, http.StatusConflict), "sync_copies_incomplete")

	api.response("PUT", session.endpoint("file", remote.Key), strings.NewReader(remoteBytes), session.Client, http.StatusOK)
	api.json("POST", session.endpoint("progress"), session.Client, syncProgress{Completed: 1}, http.StatusOK)
	api.response("DELETE", session.endpoint("file", trash.Key), nil, session.Client, http.StatusOK)

	if _, err := os.Stat(filepath.Join(api.dir, "delete.mp3")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source should now be in trash: %v", err)
	}
	versions, err := filepath.Glob(filepath.Join(api.dir, ".trash", "*.mp3"))
	if err != nil || len(versions) != 1 {
		t.Fatalf("recoverable version missing: %v %v", versions, err)
	}
	if got, err := os.ReadFile(versions[0]); err != nil || string(got) != "old bytes" {
		t.Fatalf("trash bytes = %q, error: %v", got, err)
	}

	stopped := decodeSyncTest[SyncStatus](t, api.response("POST", session.endpoint("stop"), nil, session.Client, http.StatusOK))
	if stopped.State != "stopped" {
		t.Fatalf("stop returned %+v", stopped)
	}
	api.requireCode(api.response("POST", session.endpoint("stop"), nil, session.Client, http.StatusConflict), "sync_session_invalid")
}

func TestSyncUSBHTTPRejectsStaleEmptyAndInvalidPlans(t *testing.T) {
	api := newSyncTestAPI(t)
	api.writeFile("song.mp3", "first")

	t.Run("stale after local change", func(t *testing.T) {
		input := testUSBInventory("toTarget")
		input.PlanID = api.getPlan(input).ID
		api.writeFile("song.mp3", "changed")
		result := decodeSyncTest[struct {
			Code string
			Plan SyncPlan
		}](t, api.json("POST", "/api/sync/run", "", input, http.StatusConflict))
		if result.Code != "sync_plan_changed" || result.Plan.ID == input.PlanID || len(result.Plan.Items) != 1 {
			t.Fatalf("invalid replacement plan: %+v", result)
		}
	})

	t.Run("no work when byte-identical", func(t *testing.T) {
		input := testUSBInventory("merge", testPeerFile("song.mp3", "changed"))
		input.PlanID = api.getPlan(input).ID
		api.requireCode(api.json("POST", "/api/sync/run", "", input, http.StatusConflict), "sync_no_changes")
	})

	t.Run("empty peer must not trigger deletion", func(t *testing.T) {
		input := testUSBInventory("fromTarget")
		input.Options.Delete, input.Approve = true, true
		plan := api.getPlan(input)
		if plan.Blocked != "sync_empty_delete" || !plan.Wipes {
			t.Fatalf("unsafe delete plan: %+v", plan)
		}
		input.PlanID = plan.ID
		api.requireCode(api.json("POST", "/api/sync/run", "", input, http.StatusConflict), "sync_empty_delete")
	})

	for _, tc := range []struct {
		name, code string
		mutate     func(*syncInventory)
	}{
		{"direction", "sync_options_invalid", func(input *syncInventory) { input.Options.Mode = "bad" }},
		{"target", "sync_target_invalid", func(input *syncInventory) { input.Target = "bad" }},
		{"disconnected", "usb_unavailable", func(input *syncInventory) { input.Available = false }},
		{"blank label", "usb_unavailable", func(input *syncInventory) { input.Peer = "" }},
		{"traversal", "sync_inventory_invalid", func(input *syncInventory) { input.Right[0].File = "../some.mp3" }},
		{"digest", "sync_inventory_invalid", func(input *syncInventory) { input.Right[0].Digest = "short" }},
		{"zero length", "sync_inventory_invalid", func(input *syncInventory) { input.Right[0].Bytes = 0 }},
		{"duplicates", "sync_inventory_invalid", func(input *syncInventory) { input.Right = append(input.Right, input.Right[0]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := testUSBInventory("merge", testPeerFile("remote.mp3", "remote"))
			tc.mutate(&input)
			api.requireCode(api.json("POST", "/api/sync/plan", "", input, http.StatusBadRequest), tc.code)
		})
	}
	api.requireCode(api.response("POST", "/api/sync/plan", strings.NewReader(`{"extra":true}`), "", http.StatusBadRequest), "sync_request_invalid")
	api.requireCode(api.response("POST", "/api/sync/plan", strings.NewReader(`{} {}`), "", http.StatusBadRequest), "sync_request_invalid")
	if err := os.RemoveAll(api.dir); err != nil {
		t.Fatal(err)
	}
	input := testUSBInventory("merge")
	api.requireCode(api.json("POST", "/api/sync/plan", "", input, http.StatusNotFound), "music_folder_missing")
}

func TestSyncUSBHTTPIdleSessionsExpireAndFileOperationsAreExclusive(t *testing.T) {
	api := newSyncTestAPI(t)
	api.writeFile("song.mp3", "local")
	input := testUSBInventory("toTarget")
	plan := api.getPlan(input)
	item := syncPlanAction(t, plan, "toRight")
	session := api.start(input, plan)
	request := httptest.NewRequest("GET", session.endpoint("file", item.Key), nil)
	request.Header.Set("X-Ytu-Sync", session.Client)
	run, _, release, err := api.service.beginFile(request)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := api.service.beginFile(request); err == nil {
		t.Fatal("second file operation entered while one was in flight")
	}
	run.touched = time.Now().Add(-3 * time.Minute)
	visible := decodeSyncTest[SyncStatus](t, api.response("GET", "/api/sync/status", nil, "", http.StatusOK))
	if visible.State != "running" {
		t.Fatalf("in-flight operation was expired: %+v", visible)
	}
	api.requireCode(api.json("POST", session.endpoint("finish"), session.Client, syncProgress{State: "done"}, http.StatusConflict), "sync_session_invalid")
	release()

	run.touched = time.Now().Add(-3 * time.Minute)
	visible = decodeSyncTest[SyncStatus](t, api.response("GET", "/api/sync/status", nil, "", http.StatusOK))
	if visible.State != "stopped" {
		t.Fatalf("idle operation wasn't expired: %+v", visible)
	}
	after := api.start(input, plan)
	if after.Status.ID == session.Status.ID {
		t.Fatal("expired run ID was reused")
	}
}

func TestSyncServicePlanIncludesCatalogAndKeepsLocalWhenTargetUnreadable(t *testing.T) {
	api := newSyncTestAPI(t)
	api.writeFile("local.m4a", "audio fixture")
	api.writeFile("dash cam.mp4", "video fixture")
	api.service.tracks = func(dir string) ([]SyncVersion, error) {
		if dir != api.dir {
			t.Fatalf("unexpected catalog path: %s", dir)
		}
		return []SyncVersion{{File: "local.m4a", ID: "catalog-entry", VideoID: "example", Title: "Actual title"}}, nil
	}
	plan := api.getPlan(testUSBInventory("merge"))
	if got := syncPlanAction(t, plan, "toRight").Left; got.ID != "catalog-entry" || got.Title != "Actual title" || got.Type != "m4a" || len(plan.Items) != 1 {
		t.Fatalf("catalog data was dropped or a video was planned: %+v", plan.Items)
	}
	api.service.tracks = func(string) ([]SyncVersion, error) {
		return nil, syncErr(409, "sync_changed", true)
	}
	api.requireCode(api.json("POST", "/api/sync/plan", "", testUSBInventory("merge"), http.StatusConflict), "sync_changed")

	api.requireCode(api.json("POST", "/api/sync/plan", "", syncInventory{Target: "drive", Options: SyncOptions{Mode: "merge", Policy: "quality"}}, http.StatusServiceUnavailable), "drive_not_configured")
	_, err := api.service.inventory(filepath.Join(api.dir, "does-not-exist"))
	if err == nil {
		t.Fatal("missing directory looked like an empty inventory")
	}
}

func TestSyncFileServiceReplyClassifiesUnexpectedIO(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeSyncError(recorder, context.DeadlineExceeded)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
	code := decodeSyncTest[struct {
		Code      string
		Retryable bool
	}](t, recorder)
	if code.Code != "sync_io" || !code.Retryable {
		t.Fatalf("unexpected error reply: %+v", code)
	}
}

func TestSyncUSBHTTPRejectsAStaleFileAndMalformedSessionRequests(t *testing.T) {
	api := newSyncTestAPI(t)
	api.writeFile("local.mp3", "original")
	input := testUSBInventory("toTarget", testPeerFile("extra.mp3", "remote"))
	input.Options.Delete = true
	plan := api.getPlan(input)
	if row := syncPlanAction(t, plan, "deleteRight"); row.Right.File != "extra.mp3" || !plan.Wipes {
		t.Fatalf("unexpected USB deletion plan: %+v", plan)
	}
	input.Approve = true
	session := api.start(input, plan)
	push := syncPlanAction(t, plan, "toRight")
	for _, method := range []string{"PUT", "DELETE"} {
		api.requireCode(api.response(method, session.endpoint("file", push.Key), nil, "wrong-client", http.StatusConflict), "sync_session_invalid")
	}
	api.requireCode(api.response("POST", session.endpoint("stop"), nil, "wrong-client", http.StatusConflict), "sync_session_invalid")
	for _, endpoint := range []string{"progress", "finish"} {
		api.requireCode(api.response("POST", session.endpoint(endpoint), strings.NewReader(`{"missing"`), session.Client, http.StatusBadRequest), "sync_request_invalid")
	}
	api.writeFile("local.mp3", "changed during sync")
	api.requireCode(api.response("GET", session.endpoint("file", push.Key), nil, session.Client, http.StatusConflict), "sync_changed")
	api.response("POST", session.endpoint("stop"), nil, session.Client, http.StatusOK)
}

func TestSyncUSBHTTPAutomaticRunsRejectReplacement(t *testing.T) {
	api := newSyncTestAPI(t)
	api.writeFile("shared.mp3", "NAS version")
	api.service.tracks = func(string) ([]SyncVersion, error) {
		return []SyncVersion{{File: "shared.mp3", VideoID: "synthetic"}}, nil
	}
	peer := testPeerFile("shared.mp3", "USB version")
	peer.VideoID = "synthetic"
	input := testUSBInventory("toTarget", peer)
	input.Options.Policy = "local"
	plan := api.getPlan(input)
	if row := syncPlanAction(t, plan, "toRight"); row.Left == nil || row.Right == nil {
		t.Fatalf("plan did not pair conflicting versions: %+v", row)
	}
	input.PlanID, input.Automatic = plan.ID, true
	api.requireCode(api.json("POST", "/api/sync/run", "", input, http.StatusConflict), "sync_confirmation_required")
}

func TestSyncUSBHTTPRejectsOversizedInventoryAndUnavailableMusicFolder(t *testing.T) {
	api := newSyncTestAPI(t)
	input := testUSBInventory("merge", make([]SyncVersion, 10001)...)
	api.requireCode(api.json("POST", "/api/sync/plan", "", input, http.StatusBadRequest), "sync_inventory_too_large")
	api.requireCode(api.response("POST", "/api/sync/run", strings.NewReader(`{"missing"`), "", http.StatusBadRequest), "sync_request_invalid")
	api.service.settings = &SettingsStore{}
	api.requireCode(api.json("POST", "/api/sync/run", "", testUSBInventory("merge"), http.StatusNotFound), "music_folder_missing")
}

func TestSyncSizesCoverTheLibraryAndEarlierVersions(t *testing.T) {
	api := newSyncTestAPI(t)
	api.writeFile("a.mp3", "12345")
	api.writeFile("b.mp3", "54321")
	api.writeFile("video.mp4", "1234567")
	api.service.tracks = func(string) ([]SyncVersion, error) {
		return []SyncVersion{{File: "a.mp3", Known: []SyncVersion{{Bytes: 3}}}}, nil
	}
	if got := strings.TrimSpace(api.json("GET", "/api/sync/sizes", "", nil, http.StatusOK).Body.String()); got != "[3,5]" {
		t.Fatalf("sizes = %s, want [3,5]", got)
	}
}

func TestSyncUSBHTTPReceivesALargeFileInParts(t *testing.T) {
	api := newSyncTestAPI(t)
	const contents = "one two three"
	inventory := testUSBInventory("merge", testPeerFile("Rap/long.mp3", contents))
	plan := api.getPlan(inventory)
	session := api.start(inventory, plan)
	pull := syncPlanAction(t, plan, "toLeft")
	put := func(offset, body string, status int) *httptest.ResponseRecorder {
		return api.response("PUT", session.endpoint("file", pull.Key)+"&offset="+offset, strings.NewReader(body), session.Client, status)
	}
	staged := func(want int) {
		t.Helper()
		if files, _ := filepath.Glob(filepath.Join(api.dir, ".ytu-sync-*")); len(files) != want {
			t.Fatalf("staged files = %v, want %d", files, want)
		}
	}

	api.requireCode(put("x", "one", http.StatusBadRequest), "sync_request_invalid")
	api.requireCode(put("4", "two", http.StatusConflict), "sync_copy_invalid") // No first part.
	put("0", "one ", http.StatusOK)
	staged(1)
	api.requireCode(put("9", "three", http.StatusConflict), "sync_copy_invalid") // A gap.
	staged(0)
	put("0", "one ", http.StatusOK)
	api.requireCode(put("4", "two three and more", http.StatusConflict), "sync_copy_invalid")
	put("0", "one ", http.StatusOK)
	api.requireCode(put("4", "TWO THREE", http.StatusConflict), "sync_copy_invalid") // Wrong bytes.
	staged(0)

	put("0", "stale", http.StatusOK)
	put("0", "one ", http.StatusOK) // Starting over replaces the earlier parts.
	put("4", "two ", http.StatusOK)
	if _, err := os.Stat(filepath.Join(api.dir, "Rap/long.mp3")); !os.IsNotExist(err) {
		t.Fatalf("an unfinished file is in the library: %v", err)
	}
	put("8", "three", http.StatusOK)
	if got, err := os.ReadFile(filepath.Join(api.dir, "Rap/long.mp3")); err != nil || string(got) != contents {
		t.Fatalf("file = %q, %v", got, err)
	}
	staged(0)
}

func TestSyncUSBHTTPStoppingRemovesParts(t *testing.T) {
	api := newSyncTestAPI(t)
	inventory := testUSBInventory("merge", testPeerFile("long.mp3", "one two"))
	plan := api.getPlan(inventory)
	session := api.start(inventory, plan)
	pull := syncPlanAction(t, plan, "toLeft")
	api.response("PUT", session.endpoint("file", pull.Key)+"&offset=0", strings.NewReader("one"), session.Client, http.StatusOK)
	api.json("POST", session.endpoint("stop"), session.Client, map[string]any{}, http.StatusOK)
	if files, _ := filepath.Glob(filepath.Join(api.dir, ".ytu-sync-*")); len(files) != 0 {
		t.Fatalf("staged files left: %v", files)
	}
}
