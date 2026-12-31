package internal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tests for docs/specs/F-0003/spec.md. Each test covers one REQ and each subtest one TC.

type folderAPI struct {
	syncTestAPI
	server *Server
}

func newFolderAPI(t *testing.T, files ...string) folderAPI {
	t.Helper()
	api := newSyncTestAPI(t)
	state := t.TempDir()
	catalog, err := NewCatalog(state)
	if err != nil {
		t.Fatal(err)
	}
	history, err := NewHistoryStore(state)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{Catalog: catalog, Settings: api.service.settings, History: history, Sync: api.service,
		Worker: NewWorker(1, nil, nil, history, api.service.settings)}
	api.service.UseCatalog(catalog, history)
	mux := api.handler.(*http.ServeMux)
	mux.HandleFunc("GET /api/arrange", server.HandleArrange)
	mux.HandleFunc("POST /api/arrange", server.HandleArrangeApply)
	mux.HandleFunc("POST /api/genres", server.HandleGenres)
	mux.HandleFunc("GET /api/library", server.HandleLibrary)
	mux.HandleFunc("GET /api/audio", server.HandleAudio)
	mux.HandleFunc("GET /api/artwork", server.HandleArtwork)
	mux.HandleFunc("DELETE /api/songs/{id}", server.HandleSongDelete)
	mux.HandleFunc("POST /api/songs/{id}/restore", server.HandleSongRestore)
	result := folderAPI{api, server}
	for _, file := range files {
		result.put(file, file)
	}
	return result
}

func (api folderAPI) put(name, contents string) {
	api.t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(api.dir, name)), 0o755); err != nil {
		api.t.Fatal(err)
	}
	api.writeFile(name, contents)
}

func (api folderAPI) read(name string) string {
	data, err := os.ReadFile(filepath.Join(api.dir, name))
	if err != nil {
		return "missing"
	}
	return string(data)
}

func (api folderAPI) song(file string) Song {
	api.t.Helper()
	for _, song := range api.songs() {
		if song.File == file {
			return song
		}
	}
	api.t.Fatalf("%q is not in the library", file)
	return Song{}
}

// keepVersion makes the file older a kept version of the song in file.
func (api folderAPI) keepVersion(file, older string) {
	api.t.Helper()
	index := api.server.Catalog.index(api.dir)
	record := index.Songs[api.song(file).ID]
	delete(index.Songs, api.song(older).ID)
	record.Older = []SongVersion{{File: older, Type: syncFileType(older)}}
	index.Songs[record.ID] = record
}

func (api folderAPI) edit(file string, change func(*catalogSong)) string {
	api.t.Helper()
	index := api.server.Catalog.index(api.dir)
	record := index.Songs[api.song(file).ID]
	change(&record)
	index.Songs[record.ID] = record
	return record.ID
}

func (api folderAPI) songs() []Song {
	api.t.Helper()
	songs, err := api.server.Catalog.Songs(api.dir, api.server.History.GetAll())
	if err != nil {
		api.t.Fatal(err)
	}
	return songs
}

func songFiles(songs []Song) []string {
	files := []string{}
	for _, song := range songs {
		if !song.FileMissing {
			files = append(files, song.File)
		}
	}
	slices.Sort(files)
	return files
}

type arrangeResult struct {
	Moved  []struct{ ID, Folder, Name string }
	Failed []struct{ ID, Code string }
}

func (api folderAPI) arrange(items ...map[string]string) arrangeResult {
	api.t.Helper()
	return decodeSyncTest[arrangeResult](api.t, api.json("POST", "/api/arrange", "", map[string]any{"items": items}, 200))
}

func (api folderAPI) genre(from, to string, status int) string {
	api.t.Helper()
	return decodeSyncTest[struct{ Code string }](api.t, api.json("POST", "/api/genres", "", map[string]string{"from": from, "to": to}, status)).Code
}

func (api folderAPI) suggestion(title string) arrangeItem {
	api.t.Helper()
	list := decodeSyncTest[struct{ Items []arrangeItem }](api.t, api.response("GET", "/api/arrange", nil, "", 200))
	for _, item := range list.Items {
		if item.Title == title {
			return item
		}
	}
	api.t.Fatalf("no suggestion for %q", title)
	return arrangeItem{}
}

func expectFiles(t *testing.T, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
}

// planOf summarizes a plan as "action left right leftTo rightTo" lines.
func planOf(items []SyncPlanItem) string {
	lines := []string{}
	for _, item := range items {
		line := item.Action
		if item.Left != nil {
			line += " L:" + item.Left.File
		}
		if item.Right != nil {
			line += " R:" + item.Right.File
		}
		if item.LeftTo != "" {
			line += " >L:" + item.LeftTo
		}
		if item.RightTo != "" {
			line += " >R:" + item.RightTo
		}
		lines = append(lines, line)
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

func expectPlan(t *testing.T, items []SyncPlanItem, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := planOf(items); got != strings.Join(want, "\n") {
		t.Fatalf("plan:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

// track is a file whose content, not its name, decides whether two copies are the same.
func track(file, content string) SyncVersion {
	version := testPeerFile(file, content)
	version.Title = content
	return version
}

func options(mode string) SyncOptions { return SyncOptions{Mode: mode, Policy: "quality"} }

func coverMP3(t *testing.T, picture []byte) string {
	t.Helper()
	body := "\x00image/png\x00\x03\x00" + string(picture)
	size := len(body) + 10
	return "ID3" + string([]byte{3, 0, 0, 0, 0, byte(size >> 7), byte(size & 127)}) +
		"APIC" + string([]byte{0, 0, byte(len(body) >> 8), byte(len(body)), 0, 0}) + body + "audio"
}

// settle carries out a plan on lists of files and returns the plan of the next sync.
func settle(left, right []SyncVersion, options SyncOptions) []SyncPlanItem {
	replace := func(side []SyncVersion, old, added *SyncVersion, file string, hashed bool) []SyncVersion {
		side = slices.DeleteFunc(side, func(version SyncVersion) bool { return old != nil && version.File == old.File })
		if added != nil {
			version := *added
			version.File, version.Digest = file, ""
			if hashed || version.Bytes <= 32<<20 {
				version.Digest = version.Title
			}
			side = append(side, version)
		}
		return side
	}
	left, right = slices.Clone(left), slices.Clone(right)
	for _, side := range [][]SyncVersion{left, right} {
		for i := range side {
			if side[i].Digest != "" {
				side[i].Digest = side[i].Title
			}
		}
	}
	nextLeft, nextRight := slices.Clone(left), slices.Clone(right)
	for _, item := range BuildSyncPlan(left, right, options) {
		if item.LeftTo != "" {
			old, added := item.Left, item.Right
			if item.Action == "both" || item.Action == "keepOnLeft" {
				old = nil
			} else if item.Action == "moveLeft" {
				added = item.Left
			}
			nextLeft = replace(nextLeft, old, added, item.LeftTo, true)
		}
		if item.RightTo != "" {
			old, added := item.Right, item.Left
			if item.Action == "both" || item.Action == "keepOnRight" {
				old = nil
			} else if item.Action == "moveRight" {
				added = item.Right
			}
			nextRight = replace(nextRight, old, added, item.RightTo, false)
		}
	}
	return BuildSyncPlan(nextLeft, nextRight, options)
}

func expectSettled(t *testing.T, left, right []SyncVersion, options SyncOptions) {
	t.Helper()
	for _, item := range settle(left, right, options) {
		if item.Action != "skip" {
			t.Fatalf("%s/%s: the next sync still has work:\n%s", options.Mode, options.Policy, planOf(settle(left, right, options)))
		}
	}
}

func TestReq0003_01_LibraryReadsSubfolders(t *testing.T) {
	api := newFolderAPI(t, "top.mp3", "Rap/one.mp3", "Albums/2020/Live/deep.mp3", "Rap/notes.txt")
	t.Run("TC-01 lists audio at every depth", func(t *testing.T) {
		expectFiles(t, songFiles(api.songs()), "top.mp3", "Rap/one.mp3", "Albums/2020/Live/deep.mp3")
		if title := api.song("Albums/2020/Live/deep.mp3").Title; title != "deep" {
			t.Fatalf("title = %q", title)
		}
	})
	t.Run("TC-02 plays a deep track", func(t *testing.T) {
		body := api.response("GET", "/api/audio?file="+url.QueryEscape("Albums/2020/Live/deep.mp3"), nil, "", 200).Body.String()
		if body != "Albums/2020/Live/deep.mp3" {
			t.Fatalf("audio = %q", body)
		}
		picture := testCoverPNG(t, 2, 2)
		api.put("Albums/2020/cover.mp3", coverMP3(t, picture))
		if art := api.response("GET", "/api/artwork?file="+url.QueryEscape("Albums/2020/cover.mp3"), nil, "", 200).Body.String(); art != string(picture) {
			t.Fatalf("cover = %q", art)
		}
		if err := os.Remove(filepath.Join(api.dir, "Albums/2020/cover.mp3")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("TC-03 the list without a catalog reads the same files", func(t *testing.T) {
		server := &Server{Settings: api.server.Settings}
		recorder := httptest.NewRecorder()
		server.HandleLibrary(recorder, httptest.NewRequest("GET", "/api/library", nil))
		expectFiles(t, songFiles(decodeSyncTest[[]Song](t, recorder)), "top.mp3", "Rap/one.mp3", "Albums/2020/Live/deep.mp3")
	})
}

func systemFolderFixture(t *testing.T) folderAPI {
	api := newFolderAPI(t, "Rap/real.mp3", "@eaDir/a.mp3", "Rap/@eaDir/b.mp3", "#recycle/c.mp3", "$RECYCLE.BIN/d.mp3",
		"System Volume Information/e.mp3", "lost+found/f.mp3", ".hidden/g.mp3", "Rap/._real.mp3")
	outside := t.TempDir()
	testSongFile(t, outside, "secret.mp3", "outside")
	for link, target := range map[string]string{"Linked": outside, "Rap/loop": api.dir} {
		if err := os.Symlink(target, filepath.Join(api.dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	return api
}

func TestReq0003_01_OnlyAudioFilesCount(t *testing.T) {
	api := newFolderAPI(t, "Rap/a.mp3", "Rap/cover.jpg", "folder.mp3/inside.mp3")
	t.Run("TC-98 a folder with an audio name and other files are not tracks", func(t *testing.T) {
		expectFiles(t, songFiles(api.songs()), "Rap/a.mp3", "folder.mp3/inside.mp3")
		api.response("GET", "/api/audio?file=folder.mp3", nil, "", 404)
		api.response("GET", "/api/audio?file=Rap%2Fgone.mp3", nil, "", 404)
	})
}

func TestReq0003_02_SystemFoldersStayOut(t *testing.T) {
	api := systemFolderFixture(t)
	t.Run("TC-04 the library skips them", func(t *testing.T) {
		expectFiles(t, songFiles(api.songs()), "Rap/real.mp3")
	})
	t.Run("TC-05 a sync that deletes extras never names them", func(t *testing.T) {
		input := testUSBInventory("fromTarget", track("other.mp3", "other"))
		input.Options.Delete = true
		expectPlan(t, api.getPlan(input).Items, "deleteLeft L:Rap/real.mp3", "toLeft R:other.mp3 >L:other.mp3")
	})
	t.Run("TC-152 every system folder is skipped at every depth", func(t *testing.T) {
		// @eaDir and #recycle come from Synology, @Recycle from QNAP, the others from Windows, Linux and snapshots.
		for _, folder := range []string{"@eaDir", "#recycle", "#snapshot", "@Recycle", "$RECYCLE.BIN", "RECYCLER", "System Volume Information", "lost+found", ".Trashes"} {
			api := newFolderAPI(t, folder+"/a.mp3", "Rap/"+folder+"/b.mp3", "Rap/real.mp3")
			expectFiles(t, songFiles(api.songs()), "Rap/real.mp3")
			expectPlan(t, api.getPlan(testUSBInventory("merge")).Items, "toRight L:Rap/real.mp3 >R:Rap/real.mp3")
		}
	})
	t.Run("TC-06 a peer cannot send one", func(t *testing.T) {
		input := testUSBInventory("merge", track("Rap/@eaDir/x.mp3", "x"))
		api.requireCode(api.json("POST", "/api/sync/plan", "", input, 400), "sync_inventory_invalid")
	})
}

func TestReq0003_03_PathsStayInside(t *testing.T) {
	api := systemFolderFixture(t)
	// api.dir is a numbered folder inside this test's own temporary folder.
	testSongFile(t, filepath.Dir(api.dir), "secret.mp3", "outside")
	bad := []string{"../secret.mp3", "Rap/../../secret.mp3", "/etc/passwd.mp3", ".hidden/g.mp3", "Rap/@eaDir/b.mp3", "Linked/secret.mp3", "Rap//real.mp3", "Rap/./real.mp3"}
	t.Run("TC-07 audio and artwork refuse", func(t *testing.T) {
		for _, name := range bad {
			for _, endpoint := range []string{"/api/audio?file=", "/api/artwork?file="} {
				recorder := httptest.NewRecorder()
				api.handler.ServeHTTP(recorder, httptest.NewRequest("GET", endpoint+url.QueryEscape(name), nil))
				if recorder.Code < 400 || strings.Contains(recorder.Body.String(), "outside") {
					t.Fatalf("%s%s: %d %s", endpoint, name, recorder.Code, recorder.Body)
				}
			}
		}
	})
	t.Run("TC-08 sync refuses to write there", func(t *testing.T) {
		linked, err := filepath.EvalSymlinks(filepath.Join(api.dir, "Linked"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range append(bad, "Rap\\x.mp3", "Linked/new.mp3", "../new.mp3", "Rap/@eaDir/new.mp3") {
			incoming := testPeerFile(name, "data")
			row := SyncPlanItem{Right: &incoming, Action: "toLeft", LeftTo: name}
			if err := api.service.receive(context.Background(), api.dir, row, strings.NewReader("data")); err == nil {
				t.Fatalf("%s was accepted", name)
			}
		}
		for _, name := range []string{filepath.Join(linked, "new.mp3"), filepath.Join(filepath.Dir(api.dir), "new.mp3"), filepath.Join(api.dir, "Rap/@eaDir/new.mp3")} {
			if _, err := os.Lstat(name); !os.IsNotExist(err) {
				t.Fatalf("%s was written", name)
			}
		}
	})
	t.Run("TC-09 the music folder itself still plays", func(t *testing.T) {
		api.put("a.mp3", "top level")
		for name, want := range map[string]string{"a.mp3": "top level", "Rap/real.mp3": "Rap/real.mp3"} {
			if body := api.response("GET", "/api/audio?file="+url.QueryEscape(name), nil, "", 200).Body.String(); body != want {
				t.Fatal(body)
			}
		}
	})
}

func TestReq0003_04_SyncKeepsFolders(t *testing.T) {
	left := []SyncVersion{track("A/B/C/x.mp3", "x"), track("Nhạc trẻ/b.mp3", "b")}
	right := []SyncVersion{track("D/E/y.mp3", "y"), track("nhac tre/c.mp3", "c")}
	t.Run("TC-10 both directions copy into the same folder", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan(left, right, options("merge")),
			"toRight L:A/B/C/x.mp3 >R:A/B/C/x.mp3", "toLeft R:D/E/y.mp3 >L:D/E/y.mp3",
			// A folder with another spelling is reused, not duplicated.
			"toRight L:Nhạc trẻ/b.mp3 >R:nhac tre/b.mp3", "toLeft R:nhac tre/c.mp3 >L:Nhạc trẻ/c.mp3")
	})
	t.Run("TC-11 a different song with the same name keeps both", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan([]SyncVersion{track("Rap/intro.mp3", "one")}, []SyncVersion{track("Rap/INTRO.mp3", "two")}, options("merge")),
			"toRight L:Rap/intro.mp3 >R:Rap/intro (2).mp3", "toLeft R:Rap/INTRO.mp3 >L:Rap/INTRO (2).mp3")
	})
	t.Run("TC-12 the server writes the received folder", func(t *testing.T) {
		api := newFolderAPI(t)
		input := testUSBInventory("fromTarget", track("D/E/y.mp3", "y"))
		plan := api.getPlan(input)
		session := api.start(input, plan)
		api.response("PUT", session.endpoint("file", plan.Items[0].Key), strings.NewReader("y"), session.Client, 200)
		if api.read("D/E/y.mp3") != "y" {
			t.Fatal("track is not in its folder")
		}
	})
	t.Run("TC-114 Drive copies keep nested folders in both directions", testDriveCopies)
	t.Run("TC-104 two Drive files with one name are separate rows", func(t *testing.T) {
		first, second := track("Rap/a.mp3", "one"), track("Rap/a.mp3", "two")
		first.ID, second.ID = "first", "second"
		items := BuildSyncPlan(nil, []SyncVersion{first, second}, options("merge"))
		if len(items) != 2 || items[0].Key == items[1].Key || items[0].LeftTo == items[1].LeftTo {
			t.Fatalf("rows are mixed up:\n%s", planOf(items))
		}
	})
	t.Run("TC-13 characters a USB drive rejects are removed from each folder", func(t *testing.T) {
		safe := options("merge")
		safe.SafeNames = true
		expectPlan(t, BuildSyncPlan([]SyncVersion{track("Hits: 90s/a?.mp3", "a")}, nil, safe), "toRight L:Hits: 90s/a?.mp3 >R:Hits 90s/a.mp3")
		api := newFolderAPI(t, "Hits: 90s/a?.mp3")
		if to := api.getPlan(testUSBInventory("merge")).Items[0].RightTo; to != "Hits 90s/a.mp3" {
			t.Fatalf("a real USB plan asks for %q", to)
		}
	})
}

func TestReq0003_05_MoveInsteadOfCopy(t *testing.T) {
	left, right := []SyncVersion{track("Remix/a.mp3", "a")}, []SyncVersion{track("Bolero/a.mp3", "a")}
	t.Run("TC-14 the server layout wins", func(t *testing.T) {
		for _, mode := range []string{"merge", "toTarget"} {
			expectPlan(t, BuildSyncPlan(left, right, options(mode)), "moveRight L:Remix/a.mp3 R:Bolero/a.mp3 >R:Remix/a.mp3")
		}
	})
	t.Run("TC-15 the target layout wins when copying in", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan(left, right, options("fromTarget")), "moveLeft L:Remix/a.mp3 R:Bolero/a.mp3 >L:Bolero/a.mp3")
	})
	t.Run("TC-16 another spelling of the folder is not a move", func(t *testing.T) {
		for _, folder := range []string{"Nhạc trẻ", "NHAC TRE", "Nha\u0323c tre\u0309"} {
			items := BuildSyncPlan([]SyncVersion{track("Nhạc trẻ/a.mp3", "a")}, []SyncVersion{track(folder+"/a.mp3", "a")}, options("merge"))
			if items[0].Kind != "same" || items[0].Action != "skip" {
				t.Fatalf("%q: %+v", folder, items[0])
			}
		}
	})
	t.Run("TC-17 a second sync has nothing to do", func(t *testing.T) {
		version := func(file, digest string, kbps int) SyncVersion {
			fixture := syncFixture(file, "v", digest, kbps, int64(kbps))
			fixture.Title = digest
			return fixture
		}
		low, high := []SyncVersion{version("Remix/b.mp3", "low", 128)}, []SyncVersion{version("Rap/b.mp3", "high", 320)}
		for _, mode := range []string{"merge", "toTarget", "fromTarget"} {
			expectSettled(t, left, right, options(mode))
			for _, policy := range []string{"local", "target", "both", "quality"} {
				choice := SyncOptions{Mode: mode, Policy: policy}
				if mode == "merge" && policy != "local" {
					// The target's better file stays in Rap this time. The next sync only moves it.
					for _, item := range settle(low, high, choice) {
						if item.Action != "skip" && (item.Action != "moveRight" || item.RightTo != "Remix/b.mp3") {
							t.Fatalf("%s: %+v", policy, item)
						}
					}
					continue
				}
				expectSettled(t, low, high, choice)
			}
		}
	})
	t.Run("TC-18 a better version replaces and lands in the right folder", func(t *testing.T) {
		low, high := syncFixture("Rap/a.mp3", "v", "low", 128, 2), syncFixture("Remix/a.mp3", "v", "high", 320, 4)
		expectPlan(t, BuildSyncPlan([]SyncVersion{high}, []SyncVersion{low}, options("merge")), "toRight L:Remix/a.mp3 R:Rap/a.mp3 >R:Remix/a.mp3")
	})
	t.Run("TC-124 the server stores a better version in the right folder", func(t *testing.T) {
		api := newFolderAPI(t, "Remix/a.mp3")
		id := api.edit("Remix/a.mp3", func(record *catalogSong) { record.VideoID, record.Liked = "abcdefghijk", true })
		better := track("Bolero/a.mp3", "better version")
		better.VideoID, better.Kbps = "abcdefghijk", 320
		input := testUSBInventory("fromTarget", better)
		plan := api.getPlan(input)
		session := api.start(input, plan)
		api.response("PUT", session.endpoint("file", plan.Items[0].Key), strings.NewReader("better version"), session.Client, 200)
		if song := api.song("Bolero/a.mp3"); song.ID != id || !song.Liked || len(api.songs()) != 1 || api.read("Bolero/a.mp3") != "better version" {
			t.Fatalf("song = %+v", song)
		}
	})
	t.Run("TC-125 Drive stores a better version in the right folder", func(t *testing.T) {
		service, dir, drive := nestedDrive(t)
		if err := os.Mkdir(filepath.Join(dir, "Rap"), 0o700); err != nil {
			t.Fatal(err)
		}
		testSongFile(t, dir, "Rap/a.mp3", "better version")
		service.tracks = func(string) ([]SyncVersion, error) {
			return []SyncVersion{{File: "Rap/a.mp3", VideoID: "abcdefghijk", Kbps: 320}}, nil
		}
		drive.nodes["one"].Video = "abcdefghijk"
		syncDriveOnce(t, service, dir, syncInventory{Target: "drive", Options: options("toTarget")})
		if node := drive.nodes["one"]; node.Data != "better version" || drive.nodes[node.Parent].Name != "Rap" {
			t.Fatalf("on Drive: %+v", node)
		}
	})
}

func TestReq0003_06_UnsortedNeverWins(t *testing.T) {
	top, sorted := []SyncVersion{track("a.mp3", "a")}, []SyncVersion{track("Rap/a.mp3", "a")}
	t.Run("TC-19 merge moves the unsorted side", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan(top, sorted, options("merge")), "moveLeft L:a.mp3 R:Rap/a.mp3 >L:Rap/a.mp3")
		expectPlan(t, BuildSyncPlan(sorted, top, options("merge")), "moveRight L:Rap/a.mp3 R:a.mp3 >R:Rap/a.mp3")
	})
	t.Run("TC-20 a one-way sync that cannot sort the other side skips", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan(top, sorted, options("toTarget")), "skip L:a.mp3 R:Rap/a.mp3")
		expectPlan(t, BuildSyncPlan(sorted, top, options("fromTarget")), "skip L:Rap/a.mp3 R:a.mp3")
	})
	t.Run("TC-123 a better unsorted version is stored in the sorted folder", func(t *testing.T) {
		high, low := syncFixture("a.mp3", "v", "high", 320, 4), syncFixture("Rap/a.mp3", "v", "low", 128, 2)
		for _, mode := range []string{"merge", "toTarget"} {
			expectPlan(t, BuildSyncPlan([]SyncVersion{high}, []SyncVersion{low}, options(mode)), "toRight L:a.mp3 R:Rap/a.mp3 >R:Rap/a.mp3")
		}
		for _, mode := range []string{"merge", "fromTarget"} {
			expectPlan(t, BuildSyncPlan([]SyncVersion{low}, []SyncVersion{high}, options(mode)), "toLeft L:Rap/a.mp3 R:a.mp3 >L:Rap/a.mp3")
		}
	})
	t.Run("TC-117 a one-way sync sorts the side it may change", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan(sorted, top, options("toTarget")), "moveRight L:Rap/a.mp3 R:a.mp3 >R:Rap/a.mp3")
		expectPlan(t, BuildSyncPlan(top, sorted, options("fromTarget")), "moveLeft L:a.mp3 R:Rap/a.mp3 >L:Rap/a.mp3")
	})
}

func TestReq0003_07_MovedTracksAreNotExtras(t *testing.T) {
	left, right := []SyncVersion{track("Rap/a.mp3", "a"), track("only-left.mp3", "l")}, []SyncVersion{track("Remix/a.mp3", "a"), track("only-right.mp3", "r")}
	for _, tc := range []struct{ name, mode, want string }{
		{"TC-21 push", "toTarget", "deleteRight R:only-right.mp3"}, {"TC-22 pull", "fromTarget", "deleteLeft L:only-left.mp3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remove := options(tc.mode)
			remove.Delete = true
			deletes := []string{}
			for _, line := range strings.Split(planOf(BuildSyncPlan(left, right, remove)), "\n") {
				if strings.HasPrefix(line, "delete") {
					deletes = append(deletes, line)
				}
			}
			if !slices.Equal(deletes, []string{tc.want}) {
				t.Fatalf("deletes = %q", deletes)
			}
		})
	}
	t.Run("TC-118 removing extras keeps one of two identical copies", func(t *testing.T) {
		remove := options("toTarget")
		remove.Delete = true
		one, two := []SyncVersion{track("Rap/a.mp3", "a")}, []SyncVersion{track("Rap/a.mp3", "a"), track("Remix/a.mp3", "a")}
		expectPlan(t, BuildSyncPlan(one, two, remove), "skip L:Rap/a.mp3 R:Rap/a.mp3", "deleteRight R:Remix/a.mp3")
	})
	t.Run("TC-113 a Drive folder that cannot be listed stops the sync", func(t *testing.T) {
		service, dir, drive := nestedDrive(t)
		testSongFile(t, dir, "z.mp3", "z")
		drive.broken = "bolero"
		if _, _, err := service.plan(context.Background(), syncInventory{Target: "drive", Options: options("merge")}); err == nil {
			t.Fatal("a folder that cannot be listed looked empty")
		}
	})
	t.Run("TC-23 an unreadable folder stops the sync", func(t *testing.T) {
		api := newFolderAPI(t, "Rap/a.mp3", "b.mp3")
		folder := filepath.Join(api.dir, "Rap")
		if err := os.Chmod(folder, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
		if _, err := api.service.inventory(api.dir); err == nil {
			t.Fatal("an unreadable folder looked empty")
		}
	})
}

func TestReq0003_08_ExtraCopiesStay(t *testing.T) {
	left := []SyncVersion{track("Rap/a.mp3", "a"), track("Remix/a.mp3", "a")}
	t.Run("TC-24 a second identical copy is not sent", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan(left, []SyncVersion{track("Rap/a.mp3", "a")}, options("merge")), "skip L:Rap/a.mp3 R:Rap/a.mp3", "skip L:Remix/a.mp3")
		expectPlan(t, BuildSyncPlan([]SyncVersion{track("Rap/a.mp3", "a")}, left, options("merge")), "skip L:Rap/a.mp3 R:Rap/a.mp3", "skip R:Remix/a.mp3")
	})
	t.Run("TC-25 the copy in the same folder is the match", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan(left, []SyncVersion{track("Remix/a.mp3", "a")}, options("toTarget")), "skip L:Remix/a.mp3 R:Remix/a.mp3", "skip L:Rap/a.mp3")
	})
	t.Run("TC-103 the first sync to an empty side sends one copy, from a folder if it can", func(t *testing.T) {
		copies := []SyncVersion{track("a.mp3", "a"), track("Remix/a.mp3", "a"), track("Rap/a.mp3", "a")}
		expectPlan(t, BuildSyncPlan(copies, nil, options("merge")), "skip L:a.mp3", "toRight L:Remix/a.mp3 >R:Remix/a.mp3", "skip L:Rap/a.mp3")
		expectPlan(t, BuildSyncPlan(nil, copies, options("merge")), "skip R:a.mp3", "toLeft R:Remix/a.mp3 >L:Remix/a.mp3", "skip R:Rap/a.mp3")
	})
}

func TestReq0003_09_MovesOnServerAndDrive(t *testing.T) {
	t.Run("TC-26 the server moves without overwriting", func(t *testing.T) {
		api := newFolderAPI(t)
		api.put("a.mp3", "a")
		api.put("Rap/a.mp3", "another song")
		id := api.song("a.mp3").ID
		input := testUSBInventory("merge", track("Rap/a.mp3", "a"))
		plan := api.getPlan(input)
		row := syncPlanAction(t, plan, "moveLeft")
		if row.LeftTo != "Rap/a (2).mp3" {
			t.Fatalf("destination = %q", row.LeftTo)
		}
		session := api.start(input, plan)
		api.response("PATCH", session.endpoint("file", row.Key), nil, session.Client, 200)
		if api.read("Rap/a.mp3") != "another song" || api.read("Rap/a (2).mp3") != "a" || api.read("a.mp3") != "missing" {
			t.Fatal("move lost or replaced a track")
		}
		if api.song("Rap/a (2).mp3").ID != id {
			t.Fatal("the moved song lost its identity")
		}
	})
	t.Run("TC-27 a source that changed after the plan is not moved", func(t *testing.T) {
		api := newFolderAPI(t)
		api.put("a.mp3", "a")
		plan := api.getPlan(testUSBInventory("merge", track("Rap/a.mp3", "a")))
		api.put("a.mp3", "edited later")
		row := syncPlanAction(t, plan, "moveLeft")
		assertSyncError(t, api.service.moveLocal(api.dir, *row.Left, row.LeftTo), "sync_changed")
		if api.read("a.mp3") != "edited later" {
			t.Fatal("changed track was touched")
		}
	})
	t.Run("TC-28 Drive changes the parent and creates a folder once", func(t *testing.T) { testDriveMove(t) })
}

type driveNode struct {
	Name, MIME, Parent string
	Data               string
	Video              string
}

// drivePeer is a fake Google Drive with folders. broken is a folder whose listing fails.
type drivePeer struct {
	mu      sync.Mutex
	nodes   map[string]*driveNode
	created int
	broken  string
}

func nestedDrive(t *testing.T) (*SyncService, string, *drivePeer) {
	service, dir := newDriveTest(t)
	drive := service.drive
	drive.token = driveCredentials{Access: "test-access", Expiry: time.Now().Add(time.Hour), Folder: "root"}
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	nodes := map[string]*driveNode{
		"root": {Name: "ytu", MIME: driveMIME}, "bolero": {Name: "Bolero", MIME: driveMIME, Parent: "root"},
		"system": {Name: "@eaDir", MIME: driveMIME, Parent: "root"}, "hiddenTrack": {Name: "h.mp3", Parent: "system", Data: "h"},
		"slash": {Name: "x/y.mp3", Parent: "root", Data: "s"},
		"one":   {Name: "a.mp3", Parent: "bolero", Data: "a"}, "two": {Name: "b.mp3", Parent: "root", Data: "b"},
	}
	peer := &drivePeer{nodes: nodes}
	upload := &driveNode{}
	fakeDrive(t, drive, func(w http.ResponseWriter, r *http.Request) {
		peer.mu.Lock()
		defer peer.mu.Unlock()
		file := func(id string) driveFile {
			node := nodes[id]
			return driveFile{ID: id, Name: node.Name, MIME: node.MIME, Size: strconv.Itoa(len(node.Data)), Modified: stamp, SHA256: driveDigest([]byte(node.Data)), Parents: []string{node.Parent},
				Properties: map[string]string{"videoId": node.Video}}
		}
		change := func(node *driveNode) {
			var value struct{ Name string }
			_ = json.NewDecoder(r.Body).Decode(&value)
			node.Name = value.Name
			if parent := r.URL.Query().Get("addParents"); parent != "" {
				if r.URL.Query().Get("removeParents") != node.Parent {
					t.Errorf("%s would keep its old folder: %s", node.Name, r.URL.RawQuery)
				}
				node.Parent = parent
			}
		}
		id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
		switch {
		case r.URL.Path == "/drive/v3/about":
			driveResponse(w, map[string]any{})
		case r.Method == "GET" && r.URL.Path == "/drive/v3/files":
			query := r.URL.Query().Get("q")
			if peer.broken != "" && strings.HasPrefix(query, "'"+peer.broken+"'") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			found := driveList{}
			for id, node := range nodes {
				if strings.HasPrefix(query, "'"+node.Parent+"' in parents") && (!strings.Contains(query, "mimeType") || node.MIME == driveMIME) {
					found.Files = append(found.Files, file(id))
				}
			}
			driveResponse(w, found)
		case r.URL.Path == "/drive/v3/files/generateIds":
			driveResponse(w, map[string][]string{"ids": {"uploaded"}})
		case r.Method == "GET" && nodes[id] != nil && r.URL.Query().Get("alt") == "media":
			_, _ = w.Write([]byte(nodes[id].Data))
		case r.Method == "POST" && r.URL.Path == "/upload/drive/v3/files":
			var value struct {
				ID, Name string
				Parents  []string
			}
			_ = json.NewDecoder(r.Body).Decode(&value)
			upload = &driveNode{Name: value.Name, Parent: value.Parents[0]}
			nodes[value.ID] = upload
			w.Header().Set("Location", "https://www.googleapis.com/upload/drive/v3/resume")
		case r.Method == "PATCH" && nodes[strings.TrimPrefix(r.URL.Path, "/upload/drive/v3/files/")] != nil:
			upload = nodes[strings.TrimPrefix(r.URL.Path, "/upload/drive/v3/files/")]
			change(upload)
			w.Header().Set("Location", "https://www.googleapis.com/upload/drive/v3/resume")
		case r.Method == "PUT" && r.URL.Path == "/upload/drive/v3/resume":
			data, _ := io.ReadAll(r.Body)
			upload.Data = string(data)
		case r.Method == "GET" && nodes[id] != nil:
			driveResponse(w, file(id))
		case r.Method == "POST" && r.URL.Path == "/drive/v3/files":
			var value struct {
				Name, MimeType string
				Parents        []string
			}
			_ = json.NewDecoder(r.Body).Decode(&value)
			peer.created++
			nodes["new"+strconv.Itoa(peer.created)] = &driveNode{Name: value.Name, MIME: value.MimeType, Parent: value.Parents[0]}
			driveResponse(w, driveFile{ID: "new" + strconv.Itoa(peer.created)})
		case r.Method == "PATCH" && nodes[id] != nil:
			change(nodes[id])
			driveResponse(w, driveFile{ID: id})
		default:
			t.Errorf("unexpected Drive call: %s %s", r.Method, r.URL)
			w.WriteHeader(400)
		}
	})
	return service, dir, peer
}

// syncDriveOnce carries out one sync and returns the plan it followed.
func syncDriveOnce(t *testing.T, service *SyncService, dir string, request syncInventory) SyncPlan {
	t.Helper()
	plan, _, err := service.plan(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := &syncRun{status: SyncStatus{ID: "run", Target: "drive", Total: len(plan.Items)}, dir: dir, stop: cancel, plan: plan}
	service.active = run
	service.runDrive(ctx, run)
	if service.last.State != "done" || len(service.last.Failed) != 0 {
		t.Fatalf("status = %+v", service.last)
	}
	return plan
}

func testDriveCopies(t *testing.T) {
	service, dir, drive := nestedDrive(t)
	if err := os.MkdirAll(filepath.Join(dir, "Mix/Live"), 0o700); err != nil {
		t.Fatal(err)
	}
	testSongFile(t, dir, "Mix/Live/new.mp3", "from server")
	request := syncInventory{Target: "drive", Options: options("merge")}
	syncDriveOnce(t, service, dir, request)
	assertSyncContents(t, filepath.Join(dir, "Bolero/a.mp3"), "a")
	assertSyncContents(t, filepath.Join(dir, "b.mp3"), "b")
	sent := drive.nodes["uploaded"]
	if sent == nil || sent.Name != "new.mp3" || sent.Data != "from server" || drive.nodes[sent.Parent].Name != "Live" || drive.nodes[drive.nodes[sent.Parent].Parent].Name != "Mix" {
		t.Fatalf("uploaded = %+v", sent)
	}
	for _, item := range syncDriveOnce(t, service, dir, request).Items {
		if item.Action != "skip" {
			t.Fatalf("the next sync still has work: %+v", item)
		}
	}
}

func testDriveMove(t *testing.T) {
	service, dir, drive := nestedDrive(t)
	if err := os.Mkdir(filepath.Join(dir, "Rap"), 0o700); err != nil {
		t.Fatal(err)
	}
	testSongFile(t, dir, "Rap/a.mp3", "a")
	testSongFile(t, dir, "Rap/b.mp3", "b")
	request := syncInventory{Target: "drive", Options: options("toTarget")}
	plan := syncDriveOnce(t, service, dir, request)
	expectPlan(t, plan.Items, "moveRight L:Rap/a.mp3 R:Bolero/a.mp3 >R:Rap/a.mp3", "moveRight L:Rap/b.mp3 R:b.mp3 >R:Rap/b.mp3")
	nodes := drive.nodes
	if drive.created != 1 || nodes["one"].Parent != "new1" || nodes["two"].Parent != "new1" || nodes["new1"].Name != "Rap" {
		t.Fatalf("created %d folders; a in %s, b in %s", drive.created, nodes["one"].Parent, nodes["two"].Parent)
	}
	plan, _, err := service.plan(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	expectPlan(t, plan.Items, "skip L:Rap/a.mp3 R:Rap/a.mp3", "skip L:Rap/b.mp3 R:Rap/b.mp3")
}

func taggedMP3(genre string) string {
	frame := func(id, value string) string {
		size := len(value) + 1
		return id + string([]byte{0, 0, byte(size >> 8), byte(size), 0, 0, 0}) + value
	}
	body := frame("TCON", genre)
	return "ID3" + string([]byte{3, 0, 0, 0, 0, byte(len(body) >> 7), byte(len(body) & 127)}) + body + strings.Repeat("x", 64)
}

func TestReq0003_10_Suggestions(t *testing.T) {
	setArtist := func(api folderAPI, file, artist string) {
		record := api.server.Catalog.index(api.dir).Songs[api.song(file).ID]
		record.Artist = artist
		api.server.Catalog.index(api.dir).Songs[record.ID] = record
	}
	expect := func(t *testing.T, item arrangeItem, genre, reason string) {
		t.Helper()
		if item.Genre != genre || item.Reason != reason {
			t.Fatalf("%s: %s (%s), want %s (%s)", item.Title, item.Genre, item.Reason, genre, reason)
		}
	}
	t.Run("TC-29 artist, then tag, then keyword, then Khác", func(t *testing.T) {
		api := newFolderAPI(t, "Bolero/old.mp3")
		api.put("New remix.mp3", taggedMP3("Rap"))
		api.put("Plain remix.mp3", "x")
		api.put("Something.mp3", "y")
		setArtist(api, "Bolero/old.mp3", "Ca Sĩ A")
		setArtist(api, "New remix.mp3", "ca si a")
		expect(t, api.suggestion("New remix"), "Bolero", "artist")
		setArtist(api, "New remix.mp3", "Someone else")
		expect(t, api.suggestion("New remix"), "Rap", "tag")
		expect(t, api.suggestion("Plain remix"), "Remix", "keyword")
		expect(t, api.suggestion("Something"), fallbackGenre, "unsure")
	})
	t.Run("TC-136 an artist whose tracks are in Khác gives no clue", func(t *testing.T) {
		api := newFolderAPI(t, "Khác/old.mp3", "Party remix.mp3")
		setArtist(api, "Khác/old.mp3", "Ca sĩ A")
		setArtist(api, "Party remix.mp3", "Ca sĩ A")
		expect(t, api.suggestion("Party remix"), "Remix", "keyword")
	})
	t.Run("TC-30 keywords match whole words with the right accents", func(t *testing.T) {
		for title, want := range map[string]string{
			"Trapped": "", "Wrapped in rain": "", "Rạp hát": "", "Rap Việt": "Rap", "LK NHAC TRU TINH": "Bolero",
			"Lofi remix": "Lofi", "Nhạc không lời": "Không lời", "[Ballad] X": "Nhạc trẻ",
		} {
			if got := matchGenre(defaultGenres, title); got != want {
				t.Errorf("%s: %q, want %q", title, got, want)
			}
		}
	})
	t.Run("TC-31 a genre the user added is a keyword and a deleted one is not used", func(t *testing.T) {
		genres := []string{"Thiếu nhi", fallbackGenre}
		if matchGenre(genres, "Nhac thieu nhi remix") != "Thiếu nhi" || matchGenre(genres, "Party remix") != "" {
			t.Fatal("keywords ignore the genre list")
		}
	})
	t.Run("TC-32 looking changes nothing", func(t *testing.T) {
		api := newFolderAPI(t, "Party remix.mp3")
		api.suggestion("Party remix")
		expectFiles(t, songFiles(api.songs()), "Party remix.mp3")
		if entries, _ := os.ReadDir(api.dir); len(entries) != 1 {
			t.Fatal("a folder was created before Apply")
		}
	})
}

func TestReq0003_11_ApplyKeepsSongs(t *testing.T) {
	api := newFolderAPI(t, "a.mp3", "a old.mp3", "Rap/a.mp3", "b.mp3", "c.mp3", "d.mp3")
	catalog := api.server.Catalog
	song := api.song("a.mp3")
	index := catalog.index(api.dir)
	delete(index.Songs, api.song("a old.mp3").ID)
	record := index.Songs[song.ID]
	record.Liked, record.CoverKey = true, "cover"
	record.Older = []SongVersion{{File: "a old.mp3", Type: "mp3"}}
	index.Songs[song.ID] = record
	b, gone, d := api.song("b.mp3"), api.song("c.mp3"), api.song("d.mp3")
	if err := os.Remove(filepath.Join(api.dir, "c.mp3")); err != nil {
		t.Fatal(err)
	}
	result := api.arrange(map[string]string{"id": song.ID, "folder": "Rap"}, map[string]string{"id": gone.ID, "folder": "Rap"},
		map[string]string{"id": d.ID, "folder": "Not a genre"}, map[string]string{"id": b.ID, "folder": "Remix"})
	t.Run("TC-33 the song keeps its identity, like, cover and older version", func(t *testing.T) {
		moved := api.song("Rap/a (2).mp3")
		if moved.ID != song.ID || !moved.Liked || !strings.Contains(moved.CoverURL, "v=cover") || moved.Older[0].File != "Rap/a old.mp3" {
			t.Fatalf("moved song = %+v", moved)
		}
	})
	t.Run("TC-137 a song that lost its file does not share the place with another", func(t *testing.T) {
		for _, bySync := range []bool{false, true} {
			api := newFolderAPI(t, "Rap/a.mp3")
			lost := api.song("Rap/a.mp3").ID
			if err := os.Remove(filepath.Join(api.dir, "Rap/a.mp3")); err != nil {
				t.Fatal(err)
			}
			api.put("a.mp3", "new song")
			id := api.song("a.mp3").ID
			if bySync {
				if err := api.server.Catalog.MoveFile(api.dir, "a.mp3", "Rap/a.mp3"); err != nil {
					t.Fatal(err)
				}
			} else {
				api.arrange(map[string]string{"id": id, "folder": "Rap"})
			}
			if songs := api.songs(); len(songs) != 1 || songs[0].ID != id || songs[0].File != "Rap/a.mp3" {
				t.Fatalf("songs = %+v", songs)
			}
			api.response("DELETE", "/api/songs/"+lost, nil, "", 404)
			if api.read("Rap/a.mp3") != "new song" {
				t.Fatal("deleting the lost song removed the new file")
			}
		}
	})
	t.Run("TC-34 nothing is overwritten", func(t *testing.T) {
		if api.read("Rap/a.mp3") != "Rap/a.mp3" || api.read("Rap/a (2).mp3") != "a.mp3" || api.read("Rap/a old.mp3") != "a old.mp3" {
			t.Fatal("a file was replaced")
		}
	})
	t.Run("TC-35 a failed track is reported and the rest still move", func(t *testing.T) {
		if len(result.Moved) != 2 || len(result.Failed) != 2 || result.Failed[0].ID != gone.ID || result.Failed[0].Code != "song_missing" || result.Failed[1].Code != "genre_missing" {
			t.Fatalf("result = %+v", result)
		}
		if api.read("Remix/b.mp3") != "b.mp3" || api.read("d.mp3") != "d.mp3" {
			t.Fatal("the track after the failure did not move")
		}
	})
}

func TestReq0003_12_Undo(t *testing.T) {
	api := newFolderAPI(t, "a.mp3", "Rap/a.mp3", "Albums/2020/b.mp3")
	a, b := api.song("a.mp3").ID, api.song("Albums/2020/b.mp3").ID
	undo := func(result arrangeResult) arrangeResult {
		items := []map[string]string{}
		for _, item := range slices.Backward(result.Moved) {
			items = append(items, map[string]string{"id": item.ID, "folder": item.Folder, "name": item.Name})
		}
		return api.arrange(items...)
	}
	t.Run("TC-36 folder and file name come back", func(t *testing.T) {
		result := api.arrange(map[string]string{"id": a, "folder": "Rap"}, map[string]string{"id": b, "folder": "Remix"})
		expectFiles(t, songFiles(api.songs()), "Rap/a (2).mp3", "Rap/a.mp3", "Remix/b.mp3")
		undo(result)
		expectFiles(t, songFiles(api.songs()), "a.mp3", "Rap/a.mp3", "Albums/2020/b.mp3")
		if api.song("a.mp3").ID != a || api.read("a.mp3") != "a.mp3" {
			t.Fatal("undo returned another song")
		}
	})
	t.Run("TC-119 tracks that took each other's place return", func(t *testing.T) {
		api := newFolderAPI(t, "Rap/a.mp3", "a.mp3")
		sorted, top := api.song("Rap/a.mp3").ID, api.song("a.mp3").ID
		result := api.arrange(map[string]string{"id": sorted, "folder": "Remix"}, map[string]string{"id": top, "folder": "Rap"})
		if api.read("Rap/a.mp3") != "a.mp3" {
			t.Fatal("the second track did not take the free name")
		}
		items := []map[string]string{}
		for _, item := range slices.Backward(result.Moved) {
			items = append(items, map[string]string{"id": item.ID, "folder": item.Folder, "name": item.Name})
		}
		api.arrange(items...)
		expectFiles(t, songFiles(api.songs()), "Rap/a.mp3", "a.mp3")
		if api.song("a.mp3").ID != top || api.read("Rap/a.mp3") != "Rap/a.mp3" {
			t.Fatal("the tracks are mixed up")
		}
	})
	t.Run("TC-37 a file that took the old name is kept", func(t *testing.T) {
		result := api.arrange(map[string]string{"id": a, "folder": "Remix"})
		api.put("a.mp3", "newer")
		undo(result)
		if api.read("a.mp3") != "newer" || api.read("a (2).mp3") != "a.mp3" {
			t.Fatal("undo overwrote a newer file")
		}
	})
	t.Run("TC-38 undo cannot leave the music folder or change the type", func(t *testing.T) {
		for _, item := range []map[string]string{{"folder": "..", "name": "a.mp3"}, {"folder": "", "name": "../a.mp3"}, {"folder": ".x", "name": "a.mp3"}, {"folder": "", "name": "a.webm"}} {
			item["id"] = a
			if result := api.arrange(item); len(result.Moved) != 0 || len(result.Failed) != 1 {
				t.Fatalf("%v: %+v", item, result)
			}
		}
	})
}

func TestReq0003_13_Genres(t *testing.T) {
	api := newFolderAPI(t, "Rap/a.mp3", "Rap/a old.mp3", "Rap/deep/b.mp3")
	api.keepVersion("Rap/a.mp3", "Rap/a old.mp3")
	id, trashed := api.song("Rap/a.mp3").ID, api.song("Rap/deep/b.mp3").ID
	if _, err := api.server.Catalog.SetLiked(api.dir, id, true); err != nil {
		t.Fatal(err)
	}
	t.Run("TC-39 the built-in list is there and accepts a new genre", func(t *testing.T) {
		if genres := api.server.Settings.Get().Genres; !slices.Equal(genres, []string{"Nhạc trẻ", "Remix", "Bolero", "Rap", "Lofi", "Không lời", "Khác"}) {
			t.Fatal(genres)
		}
		api.genre("", "Thiếu nhi", 200)
		if !slices.Contains(api.server.Settings.Get().Genres, "Thiếu nhi") || slices.Contains(defaultGenres, "Thiếu nhi") {
			t.Fatal("genre was not added")
		}
	})
	t.Run("TC-40 renaming moves the folder with its songs", func(t *testing.T) {
		api.response("DELETE", "/api/songs/"+trashed, nil, "", 204)
		api.genre("Rap", "RAP", 200)
		api.genre("RAP", "Hip hop", 200)
		song := api.song("Hip hop/a.mp3")
		if song.ID != id || !song.Liked || len(song.Older) != 1 || song.Older[0].File != "Hip hop/a old.mp3" || api.read("Rap/a.mp3") != "missing" {
			t.Fatalf("song = %+v", song)
		}
		api.response("POST", "/api/songs/"+trashed+"/restore", nil, "", 204)
		if api.read("Hip hop/deep/b.mp3") != "Rap/deep/b.mp3" {
			t.Fatal("a trashed song came back under the old genre")
		}
		if genres := api.server.Settings.Get().Genres; slices.Contains(genres, "Rap") || genres[3] != "Hip hop" {
			t.Fatal(genres)
		}
	})
	t.Run("TC-99 a genre that does not exist cannot be renamed", func(t *testing.T) {
		before := api.server.Settings.Get().Genres
		if code := api.genre("Unknown", "Something", 400); code != "genre_invalid" || !slices.Equal(api.server.Settings.Get().Genres, before) {
			t.Fatal(code)
		}
	})
	t.Run("TC-120 adding a genre takes over the folder that has its name", func(t *testing.T) {
		api.put("Nonstop/c.mp3", "c")
		api.genre("", "Nonstop", 200)
		if item := api.suggestion("c"); item.Genre != "Nonstop" || api.read("Nonstop/c.mp3") != "c" {
			t.Fatalf("item = %+v", item)
		}
	})
	t.Run("TC-41 the list survives a restart", func(t *testing.T) {
		reloaded, err := NewSettingsStore(filepath.Dir(api.server.Settings.path), Settings{})
		if err != nil || !slices.Contains(reloaded.Get().Genres, "Hip hop") {
			t.Fatal(reloaded.Get().Genres, err)
		}
	})
}

func TestReq0003_14_GenreRefusals(t *testing.T) {
	api := newFolderAPI(t, "Rap/Old/a.mp3", "Albums/b.mp3")
	t.Run("TC-42 a genre with songs is not deleted", func(t *testing.T) {
		if code := api.genre("Rap", "", 409); code != "genre_used" || api.read("Rap/Old/a.mp3") == "missing" {
			t.Fatal(code)
		}
		api.genre("Lofi", "", 200)
		if slices.Contains(api.server.Settings.Get().Genres, "Lofi") {
			t.Fatal("an empty genre was kept")
		}
	})
	t.Run("TC-122 a genre folder with only other files can be deleted", func(t *testing.T) {
		api.put("Bolero/cover.jpg", "picture")
		api.genre("Bolero", "", 200)
		if slices.Contains(api.server.Settings.Get().Genres, "Bolero") || api.read("Bolero/cover.jpg") != "picture" {
			t.Fatal("the genre stayed or its other files were lost")
		}
	})
	t.Run("TC-116 a genre whose only song is in the trash can be deleted and the song still comes back", func(t *testing.T) {
		api.put("Remix/gone.mp3", "gone")
		id := api.song("Remix/gone.mp3").ID
		api.response("DELETE", "/api/songs/"+id, nil, "", 204)
		api.genre("Remix", "", 200)
		api.response("POST", "/api/songs/"+id+"/restore", nil, "", 204)
		if api.read("Remix/gone.mp3") != "gone" || api.song("Remix/gone.mp3").ID != id {
			t.Fatal("the song did not come back")
		}
	})
	t.Run("TC-43 bad names are refused for add and rename", func(t *testing.T) {
		long := strings.Repeat("a", 61)
		for _, name := range []string{"a/b", "a\\b", "..", ".x", "x.", "@eaDir", "#Recycle", "CON", "com1", "a:b", "a\x00b", long} {
			for _, from := range []string{"", "Rap"} {
				if code := api.genre(from, name, 400); code != "genre_invalid" {
					t.Fatalf("%q: %s", name, code)
				}
			}
		}
		api.genre("", "  ", 400)
		api.genre("", long[:60], 200)
	})
	t.Run("TC-44 the same name in another spelling is refused", func(t *testing.T) {
		for _, name := range []string{"nhac tre", "NHẠC TRẺ", "Nha\u0323c tre\u0309"} {
			if code := api.genre("", name, 409); code != "genre_exists" {
				t.Fatalf("%q: %s", name, code)
			}
			if code := api.genre("Rap", name, 409); code != "genre_exists" {
				t.Fatalf("%q: %s", name, code)
			}
		}
	})
	t.Run("TC-132 a genre without a folder is not renamed onto an existing one", func(t *testing.T) {
		if code := api.genre("Không lời", "Albums", 409); code != "genre_exists" || slices.Contains(api.server.Settings.Get().Genres, "Albums") {
			t.Fatal(code)
		}
	})
	t.Run("TC-45 Khác stays and a rename never merges into another folder", func(t *testing.T) {
		api.genre(fallbackGenre, "Other", 400)
		api.genre(fallbackGenre, "", 400)
		if code := api.genre("Rap", "Albums", 409); code != "genre_exists" || api.read("Rap/Old/a.mp3") == "missing" {
			t.Fatal(code)
		}
	})
}

func TestReq0003_16_FolderReachesTheQueue(t *testing.T) {
	fixtureDownloader(t)
	s, base, _ := testDownloadServer(t)
	s.Worker.run = func(ctx context.Context, _ *Job, _ string, _ func(float64, string, string), _ func(), _ bool) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	t.Run("TC-127 a chosen folder goes from the request to the queue and survives a restart", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		s.HandleDownload(recorder, httptest.NewRequest("POST", "/api/download",
			strings.NewReader(`{"url":"https://youtu.be/abcdefghijk","format":"mp3","quality":"128k","folder":"Rap"}`)))
		if recorder.Code != http.StatusCreated {
			t.Fatal(recorder.Body)
		}
		s.Worker.Close()
		reopened, err := OpenJobQueue(base)
		if err != nil {
			t.Fatal(err)
		}
		if job := reopened.GetByID(decodeSyncTest[struct{ ID string }](t, recorder).ID); job == nil || job.Folder != "Rap" {
			t.Fatalf("job = %+v", job)
		}
	})
}

func TestReq0003_16_DownloadFolder(t *testing.T) {
	fixtureDownloader(t)
	s, _, dir := testDownloadServer(t)
	s.Worker.run = func(_ context.Context, job *Job, stage string, _ func(float64, string, string), _ func(), _ bool) (string, error) {
		file := filepath.Join(stage, "Song.mp3")
		return file, os.WriteFile(file, []byte(job.VideoID), 0o600)
	}
	download := func(t *testing.T, video, folder string) string {
		t.Helper()
		job := &Job{URL: "https://youtu.be/" + video, Format: "mp3", Quality: "128k", Folder: folder}
		if err := s.EnqueueDownload(job); err != nil {
			t.Fatal(err)
		}
		waitForDownload(t, func() bool {
			job.mu.Lock()
			defer job.mu.Unlock()
			return job.Status == StatusDone || job.Status == StatusError
		})
		return relativeMusicPath(dir, job.OutputPath)
	}
	t.Run("TC-46 a chosen genre", func(t *testing.T) {
		if got := download(t, "aaaaaaaaaaa", "Rap"); got != "Rap/Song.mp3" {
			t.Fatal(got)
		}
	})
	t.Run("TC-47 the default is the top level", func(t *testing.T) {
		if got := download(t, "bbbbbbbbbbb", ""); got != "Song.mp3" {
			t.Fatal(got)
		}
	})
	t.Run("TC-48 an existing song in the genre is kept", func(t *testing.T) {
		if got := download(t, "ccccccccccc", "Rap"); got != "Rap/Song (ccccccccccc).mp3" {
			t.Fatal(got)
		}
	})
	t.Run("TC-135 a genre removed while the download runs sends it to the top level", func(t *testing.T) {
		normal := s.Worker.run
		defer func() { s.Worker.run = normal }()
		s.Worker.run = func(ctx context.Context, job *Job, stage string, progress func(float64, string, string), done func(), embed bool) (string, error) {
			genres := slices.DeleteFunc(slices.Clone(s.Settings.Get().Genres), func(name string) bool { return name == "Lofi" })
			if err := s.Settings.Patch(SettingsPatch{Genres: genres}); err != nil {
				return "", err
			}
			return normal(ctx, job, stage, progress, done, embed)
		}
		if got := download(t, "eeeeeeeeeee", "Lofi"); got != "Song (eeeeeeeeeee).mp3" {
			t.Fatal(got)
		}
	})
	t.Run("TC-49 anything but a genre is refused", func(t *testing.T) {
		for _, folder := range []string{"../x", "Unknown", ".trash", "Rap/deep"} {
			err := s.EnqueueDownload(&Job{URL: "https://youtu.be/ddddddddddd", Format: "mp3", Quality: "128k", Folder: folder})
			if err == nil || structuredDownloadError(err).Code != "genre_missing" {
				t.Fatalf("%q: %v", folder, err)
			}
		}
	})
}

func TestReq0003_17_FollowsExternalMoves(t *testing.T) {
	api := newFolderAPI(t, "a.mp3", "keep.mp3", "x/same.mp3", "y/same.mp3")
	id := api.edit("a.mp3", func(record *catalogSong) { record.Liked, record.CoverKey = true, "cover" })
	move := func(from, to string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(api.dir, to)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(api.dir, from), filepath.Join(api.dir, to)); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("TC-50 a moved file keeps its song", func(t *testing.T) {
		move("a.mp3", "Rap/a.mp3")
		song := api.song("Rap/a.mp3")
		if song.ID != id || !song.Liked || !strings.Contains(song.CoverURL, "v=cover") || len(api.songs()) != 4 {
			t.Fatalf("song = %+v", song)
		}
	})
	t.Run("TC-102 a folder renamed only in case keeps its song", func(t *testing.T) {
		if _, err := os.Stat(filepath.Join(api.dir, "RAP")); err != nil {
			t.Skip("this disk tells the two names apart")
		}
		if err := os.Rename(filepath.Join(api.dir, "Rap"), filepath.Join(api.dir, "RAP")); err != nil {
			t.Fatal(err)
		}
		if song := api.song("RAP/a.mp3"); song.ID != id || !song.Liked || len(api.songs()) != 4 {
			t.Fatalf("song = %+v", song)
		}
		if err := os.Rename(filepath.Join(api.dir, "RAP"), filepath.Join(api.dir, "Rap")); err != nil {
			t.Fatal(err)
		}
		if song := api.song("Rap/a.mp3"); song.ID != id {
			t.Fatalf("song = %+v", song)
		}
	})
	t.Run("TC-51 a different file with the same name is a new song", func(t *testing.T) {
		if err := os.Remove(filepath.Join(api.dir, "keep.mp3")); err != nil {
			t.Fatal(err)
		}
		api.put("Rap/keep.mp3", "different content")
		if song := api.song("Rap/keep.mp3"); song.ID == "" || len(api.songs()) != 5 {
			t.Fatal("two songs were merged")
		}
	})
	stamp := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	place := func(api folderAPI, file, contents string, at time.Time) {
		t.Helper()
		api.put(file, contents)
		if err := os.Chtimes(filepath.Join(api.dir, file), at, at); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("TC-133 both size and time must agree", func(t *testing.T) {
		for _, other := range []struct {
			contents string
			at       time.Time
		}{{"same", stamp.Add(time.Minute)}, {"other size", stamp}} {
			api := newFolderAPI(t)
			place(api, "a.mp3", "same", stamp)
			id := api.song("a.mp3").ID
			if err := os.Remove(filepath.Join(api.dir, "a.mp3")); err != nil {
				t.Fatal(err)
			}
			place(api, "Rap/a.mp3", other.contents, other.at)
			if api.song("Rap/a.mp3").ID == id {
				t.Fatalf("%+v was taken for the old song", other)
			}
		}
	})
	t.Run("TC-134 one missing song and two equal new files are not guessed", func(t *testing.T) {
		api := newFolderAPI(t)
		place(api, "a.mp3", "same", stamp)
		id := api.song("a.mp3").ID
		if err := os.Remove(filepath.Join(api.dir, "a.mp3")); err != nil {
			t.Fatal(err)
		}
		place(api, "x/a.mp3", "same", stamp)
		place(api, "y/a.mp3", "same", stamp)
		if api.song("x/a.mp3").ID == id || api.song("y/a.mp3").ID == id {
			t.Fatal("one of two files was guessed")
		}
	})
	t.Run("TC-52 an ambiguous match is not guessed", func(t *testing.T) {
		stamp := time.Now().Add(-time.Hour)
		for _, file := range []string{"x/same.mp3", "y/same.mp3"} {
			api.put(file, "same")
			if err := os.Chtimes(filepath.Join(api.dir, file), stamp, stamp); err != nil {
				t.Fatal(err)
			}
		}
		x, y := api.song("x/same.mp3").ID, api.song("y/same.mp3").ID
		move("x/same.mp3", "z/same.mp3")
		if err := os.Remove(filepath.Join(api.dir, "y/same.mp3")); err != nil {
			t.Fatal(err)
		}
		if got := api.song("z/same.mp3").ID; got == x || got == y {
			t.Fatal("one of two possible songs was guessed")
		}
	})
}

func TestReq0003_18_AudioFollowsTheSong(t *testing.T) {
	api := newFolderAPI(t, "a.mp3")
	id := api.song("a.mp3").ID
	api.arrange(map[string]string{"id": id, "folder": "Rap"})
	t.Run("TC-53 the old address still plays by ID", func(t *testing.T) {
		if body := api.response("GET", "/api/audio?file=a.mp3&id="+id, nil, "", 200).Body.String(); body != "a.mp3" {
			t.Fatal(body)
		}
	})
	t.Run("TC-54 an unknown ID falls back to the file and a gone file is 404", func(t *testing.T) {
		api.response("GET", "/api/audio?file=Rap%2Fa.mp3&id=unknown", nil, "", 200)
		api.response("GET", "/api/audio?file=a.mp3&id=unknown", nil, "", 404)
	})
}

func folderFiles(t *testing.T, dir string) []string {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	entries, _, err := musicFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	files := []string{}
	for _, entry := range entries {
		files = append(files, entry.name)
	}
	slices.Sort(files)
	return files
}

func TestReq0003_19_RestoreAndMigrate(t *testing.T) {
	t.Run("TC-55 restore recreates the folder", func(t *testing.T) {
		api := newFolderAPI(t, "Rap/Old/a.mp3")
		id := api.song("Rap/Old/a.mp3").ID
		api.response("DELETE", "/api/songs/"+id, nil, "", 204)
		if err := os.RemoveAll(filepath.Join(api.dir, "Rap")); err != nil {
			t.Fatal(err)
		}
		api.response("POST", "/api/songs/"+id+"/restore", nil, "", 204)
		if api.read("Rap/Old/a.mp3") != "Rap/Old/a.mp3" {
			t.Fatal("track did not return to its folder")
		}
	})
	migrate := func(t *testing.T, prepare func(dir, next string)) (string, string, error) {
		server, dir, _ := migrationFixture(t)
		next := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "A/B"), 0o700); err != nil {
			t.Fatal(err)
		}
		testSongFile(t, dir, "A/B/x.mp3", "x")
		prepare(dir, next)
		_, err := moveMusicFolder(context.Background(), server.Settings, server.Catalog, SettingsPatch{OutputDir: next})
		return dir, next, err
	}
	t.Run("TC-56 changing the music folder keeps the structure", func(t *testing.T) {
		dir, next, err := migrate(t, func(string, string) {})
		if err != nil {
			t.Fatal(err)
		}
		assertSyncContents(t, filepath.Join(next, "A/B/x.mp3"), "x")
		assertSyncContents(t, filepath.Join(next, "first.mp3"), "first.mp3")
		if _, err := os.Stat(filepath.Join(dir, "A")); !os.IsNotExist(err) {
			t.Fatal("emptied folders were left behind")
		}
	})
	t.Run("TC-57 a name conflict in a subfolder moves nothing", func(t *testing.T) {
		dir, next, err := migrate(t, func(dir, next string) {
			// The conflict comes after other files were copied.
			for _, folder := range []string{dir, next} {
				if err := os.MkdirAll(filepath.Join(folder, "Z"), 0o700); err != nil {
					t.Fatal(err)
				}
				testSongFile(t, folder, "Z/z.mp3", folder)
			}
		})
		if err == nil {
			t.Fatal("conflict was ignored")
		}
		assertSyncContents(t, filepath.Join(dir, "A/B/x.mp3"), "x")
		assertSyncContents(t, filepath.Join(dir, "Z/z.mp3"), dir)
		assertSyncContents(t, filepath.Join(next, "Z/z.mp3"), next)
		expectFiles(t, folderFiles(t, next), "Z/z.mp3")
	})
}

func TestReq0003_20_NotDuringSync(t *testing.T) {
	api := newFolderAPI(t, "a.mp3")
	id := api.song("a.mp3").ID
	api.service.active = &syncRun{status: SyncStatus{ID: "run", State: "running", Target: "drive"}}
	sort := map[string]any{"items": []map[string]string{{"id": id, "folder": "Rap"}}}
	t.Run("TC-58 sort, undo and genre changes are refused", func(t *testing.T) {
		undo := map[string]any{"items": []map[string]string{{"id": id, "folder": "Rap", "name": "a.mp3"}}}
		for _, body := range []any{sort, undo} {
			api.requireCode(api.json("POST", "/api/arrange", "", body, 409), "sync_running")
		}
		for _, change := range [][2]string{{"", "New"}, {"Rap", "Hip hop"}, {"Rap", ""}} {
			if code := api.genre(change[0], change[1], 409); code != "sync_running" {
				t.Fatal(code)
			}
		}
		if api.read("a.mp3") != "a.mp3" || slices.Contains(api.server.Settings.Get().Genres, "New") {
			t.Fatal("something changed during sync")
		}
	})
	t.Run("TC-59 they work again afterwards", func(t *testing.T) {
		api.service.active = nil
		api.json("POST", "/api/arrange", "", sort, 200)
		if api.read("Rap/a.mp3") != "a.mp3" {
			t.Fatal("still locked")
		}
	})
}

func TestReq0003_21_LargeUSBFiles(t *testing.T) {
	large := func(file string, bytes int64, digest string) SyncVersion {
		return SyncVersion{File: file, Title: file, Type: "mp3", Bytes: bytes, Digest: digest}
	}
	left := []SyncVersion{large("Remix/big.mp3", 40<<20, "known")}
	t.Run("TC-60 same name and size is the same track", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan(left, []SyncVersion{large("Remix/BIG.mp3", 40<<20, "")}, options("merge")), "skip L:Remix/big.mp3 R:Remix/BIG.mp3")
		expectPlan(t, BuildSyncPlan(left, []SyncVersion{large("Bolero/big.mp3", 40<<20, "")}, options("toTarget")), "moveRight L:Remix/big.mp3 R:Bolero/big.mp3 >R:Remix/big.mp3")
	})
	t.Run("TC-61 one byte or another name makes it a different track", func(t *testing.T) {
		for _, other := range []SyncVersion{large("Remix/big.mp3", 40<<20+1, ""), large("Remix/other.mp3", 40<<20, "")} {
			if items := BuildSyncPlan(left, []SyncVersion{other}, options("merge")); len(items) != 2 {
				t.Fatalf("matched: %s", planOf(items))
			}
		}
	})
	t.Run("TC-121 two large USB files that look alike are both sent", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan(nil, []SyncVersion{large("Rap/Set (1).mp3", 40<<20, ""), large("Rap/Set (2).mp3", 40<<20, "")}, options("merge")),
			"toLeft R:Rap/Set (1).mp3 >L:Rap/Set (1).mp3", "toLeft R:Rap/Set (2).mp3 >L:Rap/Set (2).mp3")
	})
	t.Run("TC-130 a look-alike of a file that is already there is still its own track", func(t *testing.T) {
		here := func(n string) SyncVersion { return large("Rap/Set ("+n+").mp3", 40<<20, "digest "+n) }
		usb := func(n string) SyncVersion { return large("Rap/Set ("+n+").mp3", 40<<20, "") }
		one, two := "L:Rap/Set (1).mp3", "Rap/Set (2).mp3"
		expectPlan(t, BuildSyncPlan([]SyncVersion{here("1")}, []SyncVersion{usb("1"), usb("2")}, options("merge")),
			"skip "+one+" R:Rap/Set (1).mp3", "toLeft R:"+two+" >L:"+two)
		expectPlan(t, BuildSyncPlan([]SyncVersion{here("2")}, []SyncVersion{usb("1"), usb("2")}, options("merge")),
			"skip L:"+two+" R:"+two, "toLeft R:Rap/Set (1).mp3 >L:Rap/Set (1).mp3")
		expectPlan(t, BuildSyncPlan([]SyncVersion{here("1"), here("2")}, []SyncVersion{usb("1")}, options("merge")),
			"skip "+one+" R:Rap/Set (1).mp3", "toRight L:"+two+" >R:"+two)
		remove := options("fromTarget")
		remove.Delete = true
		expectPlan(t, BuildSyncPlan([]SyncVersion{here("1"), here("2")}, []SyncVersion{usb("2")}, remove), "skip L:"+two+" R:"+two, "deleteLeft "+one)
	})
	t.Run("TC-141 a twin of a file that replaces another version is not sent too", func(t *testing.T) {
		twins := []SyncVersion{syncFixture("Rap/a.mp3", "v", "good", 320, 4), syncFixture("a.mp3", "v", "good", 320, 4)}
		other := []SyncVersion{syncFixture("Rap/a.mp3", "v", "low", 128, 2)}
		expectPlan(t, BuildSyncPlan(twins, other, options("merge")), "toRight L:Rap/a.mp3 R:Rap/a.mp3 >R:Rap/a.mp3", "skip L:a.mp3")
		expectPlan(t, BuildSyncPlan(other, twins, options("merge")), "toLeft L:Rap/a.mp3 R:Rap/a.mp3 >L:Rap/a.mp3", "skip R:a.mp3")
	})
	t.Run("TC-142 an extra copy never replaces another version", func(t *testing.T) {
		here := []SyncVersion{syncFixture("Remix/x.mp3", "v", "low", 128, 2), syncFixture("Rap/y.mp3", "v", "low", 128, 2)}
		there := []SyncVersion{syncFixture("Rap/x.mp3", "v", "low", 128, 2), syncFixture("Rap/x (2).mp3", "v", "good", 320, 4)}
		local := options("merge")
		local.Policy = "local"
		expectPlan(t, BuildSyncPlan(here, there, local),
			"skip L:Remix/x.mp3", "skip L:Rap/y.mp3 R:Rap/x.mp3", "toLeft R:Rap/x (2).mp3 >L:Rap/x (2).mp3")
	})
	t.Run("TC-131 an identical server copy of a large file is not sent", func(t *testing.T) {
		copies := []SyncVersion{large("Rap/big.mp3", 40<<20, "one"), large("Remix/big.mp3", 40<<20, "one")}
		expectPlan(t, BuildSyncPlan(copies, []SyncVersion{large("Remix/big.mp3", 40<<20, "")}, options("merge")),
			"skip L:Remix/big.mp3 R:Remix/big.mp3", "skip L:Rap/big.mp3")
	})
	t.Run("TC-100 two different tracks with one name do not multiply", func(t *testing.T) {
		here, there := large("Remix/mix.mp3", 50<<20, "here"), large("Remix/mix.mp3", 60<<20, "")
		here.Title, there.Title = "here", "there"
		expectPlan(t, BuildSyncPlan([]SyncVersion{here}, []SyncVersion{there}, options("merge")),
			"toRight L:Remix/mix.mp3 >R:Remix/mix (2).mp3", "toLeft R:Remix/mix.mp3 >L:Remix/mix (2).mp3")
		expectSettled(t, []SyncVersion{here}, []SyncVersion{there}, options("merge"))
	})
	t.Run("TC-101 a name changed for USB is still the same track", func(t *testing.T) {
		here := large("Remix/Why? (live).mp3", 50<<20, "here")
		here.Title = "here"
		safe := options("merge")
		safe.SafeNames = true
		expectPlan(t, BuildSyncPlan([]SyncVersion{here}, nil, safe), "toRight L:Remix/Why? (live).mp3 >R:Remix/Why (live).mp3")
		expectSettled(t, []SyncVersion{here}, nil, safe)
	})
}

func TestReq0003_23_ReadmesDescribeFolders(t *testing.T) {
	for file, words := range map[string][]string{
		"../README.md":    {"## Sắp xếp", "### Thư mục con", "Hoàn tác", "Về thư viện"},
		"../README.en.md": {"## Organize", "### Subfolders", "Undo", "To library"},
	} {
		contents, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Run("TC-88 "+filepath.Base(file)+" covers sorting and subfolder sync", func(t *testing.T) {
			for _, word := range words {
				if !strings.Contains(string(contents), word) {
					t.Errorf("missing %q", word)
				}
			}
		})
		t.Run("TC-89 "+filepath.Base(file)+" lists the genres ytu ships", func(t *testing.T) {
			if want := strings.Join(defaultGenres, ", ") + "."; !strings.Contains(string(contents), want) {
				t.Errorf("missing %q", want)
			}
		})
	}
}

func TestReq0003_24_OneFolderHasOneName(t *testing.T) {
	spellings := []string{"NHẠC TRẺ", "nhac tre", "Nha\u0323c tre\u0309"}
	t.Run("TC-90 a new track goes into the folder the other side already has", func(t *testing.T) {
		for _, folder := range spellings {
			right := []SyncVersion{track(folder+"/old.mp3", "old")}
			for _, item := range BuildSyncPlan([]SyncVersion{track("Nhạc trẻ/new.mp3", "new")}, right, options("toTarget")) {
				if item.Left != nil && item.RightTo != folder+"/new.mp3" {
					t.Fatalf("%q would get a second folder: %s", folder, item.RightTo)
				}
			}
		}
	})
	t.Run("TC-126 every level reuses the folder that is there", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan([]SyncVersion{track("Nhạc trẻ/old.mp3", "old")}, []SyncVersion{track("NHAC TRE/Live/new.mp3", "new")}, options("fromTarget")),
			"skip L:Nhạc trẻ/old.mp3", "toLeft R:NHAC TRE/Live/new.mp3 >L:Nhạc trẻ/Live/new.mp3")
		expectPlan(t, BuildSyncPlan([]SyncVersion{track("Rap/a.mp3", "a"), track("RAP/b.mp3", "b")}, nil, options("merge")),
			"toRight L:Rap/a.mp3 >R:Rap/a.mp3", "toRight L:RAP/b.mp3 >R:Rap/b.mp3")
		expectPlan(t, BuildSyncPlan([]SyncVersion{track("Rap/Mùa Hè/a.mp3", "a")}, []SyncVersion{track("Rap/mua he/a.mp3", "a")}, options("merge")),
			"skip L:Rap/Mùa Hè/a.mp3 R:Rap/mua he/a.mp3")
	})
	t.Run("TC-91 a really different folder is still a move", func(t *testing.T) {
		expectPlan(t, BuildSyncPlan([]SyncVersion{track("Nhạc trẻ/a.mp3", "a")}, []SyncVersion{track("Nhạc trẻ 2/a.mp3", "a")}, options("toTarget")),
			"moveRight L:Nhạc trẻ/a.mp3 R:Nhạc trẻ 2/a.mp3 >R:Nhạc trẻ/a.mp3")
	})
}

func TestReq0003_25_SyncWaitsForMoves(t *testing.T) {
	setup := func(t *testing.T) (folderAPI, func() *httptest.ResponseRecorder) {
		api := newFolderAPI(t, "a.mp3")
		input := testUSBInventory("toTarget")
		input.PlanID = api.getPlan(input).ID
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		return api, func() *httptest.ResponseRecorder {
			result := httptest.NewRecorder()
			api.handler.ServeHTTP(result, httptest.NewRequest("POST", "/api/sync/run", strings.NewReader(string(body))))
			return result
		}
	}
	idle := func(api folderAPI) bool {
		api.service.mu.Lock()
		defer api.service.mu.Unlock()
		return api.service.active == nil
	}
	t.Run("TC-92 a sync asked for during a move does not start on the old plan", func(t *testing.T) {
		api, start := setup(t)
		unlock, ok := api.server.lockLibrary(httptest.NewRecorder())
		if !ok {
			t.Fatal("library is busy")
		}
		answer := make(chan *httptest.ResponseRecorder, 1)
		go func() { answer <- start() }()
		select {
		case result := <-answer:
			t.Fatalf("sync answered %d while tracks were moving", result.Code)
		case <-time.After(150 * time.Millisecond):
		}
		if err := api.server.Catalog.MoveFile(api.dir, "a.mp3", "Rap/a.mp3"); err != nil {
			t.Fatal(err)
		}
		unlock()
		if result := <-answer; result.Code != http.StatusConflict || !idle(api) {
			t.Fatalf("status = %d", result.Code)
		}
	})
	t.Run("TC-93 a move while the plan is checked stops the start", func(t *testing.T) {
		api, start := setup(t)
		// Hashing waits here, after the start request read the library state.
		tracks := api.service.tracks
		api.service.tracks = func(dir string) ([]SyncVersion, error) {
			unlock, ok := api.server.lockLibrary(httptest.NewRecorder())
			if !ok {
				t.Error("library is busy")
			} else {
				unlock()
			}
			return tracks(dir)
		}
		result := start()
		if result.Code != http.StatusConflict || !idle(api) {
			t.Fatalf("status = %d", result.Code)
		}
		api.requireCode(result, "sync_changed")
	})
}

func TestReq0003_26_NothingIsOverwritten(t *testing.T) {
	api := newFolderAPI(t, "a.mp3", "Rap/a.mp3", "Rap/a (2).mp3")
	id := api.song("a.mp3").ID
	t.Run("TC-94 Sort takes the next free name", func(t *testing.T) {
		api.arrange(map[string]string{"id": id, "folder": "Rap"})
		if api.read("Rap/a.mp3") != "Rap/a.mp3" || api.read("Rap/a (2).mp3") != "Rap/a (2).mp3" || api.read("Rap/a (3).mp3") != "a.mp3" {
			t.Fatal("a track was replaced")
		}
	})
	t.Run("TC-95 Undo keeps a file that took the old name", func(t *testing.T) {
		api.put("a.mp3", "newer")
		api.arrange(map[string]string{"id": id, "folder": "", "name": "a.mp3"})
		if api.read("a.mp3") != "newer" || api.read("a (2).mp3") != "a.mp3" {
			t.Fatal("undo replaced a file")
		}
	})
	t.Run("TC-96 renaming a genre does not merge into an existing folder", func(t *testing.T) {
		api.put("Hip hop/a.mp3", "other")
		api.genre("Rap", "Hip hop", 409)
		if api.read("Hip hop/a.mp3") != "other" || api.read("Rap/a.mp3") != "Rap/a.mp3" {
			t.Fatal("two folders were merged")
		}
	})
	t.Run("TC-97 a finished download keeps the file that has its name", func(t *testing.T) {
		stage := filepath.Join(t.TempDir(), "a.mp3")
		if err := os.WriteFile(stage, []byte("downloaded"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := publishDownload(api.dir, "Rap", "abcdefghijk", stage); err != nil {
			t.Fatal(err)
		}
		if api.read("Rap/a.mp3") != "Rap/a.mp3" || api.read("Rap/a (abcdefghijk).mp3") != "downloaded" {
			t.Fatal("the download replaced a file")
		}
	})
}

func TestReq0003_26_UnicodeForms(t *testing.T) {
	t.Run("TC-105 two Unicode forms of one name get separate files", func(t *testing.T) {
		composed, decomposed := track("Rap/\u1ea1.mp3", "one"), track("Rap/a\u0323.mp3", "two")
		items := BuildSyncPlan([]SyncVersion{composed}, []SyncVersion{decomposed}, options("merge"))
		for _, item := range items {
			if to := item.LeftTo + item.RightTo; !strings.HasSuffix(to, " (2).mp3") {
				t.Fatalf("a drive that treats both forms as one would replace a file:\n%s", planOf(items))
			}
		}
		// Different words that only lose their accents still keep their names.
		expectPlan(t, BuildSyncPlan([]SyncVersion{track("Rap/m\u00e1.mp3", "one")}, []SyncVersion{track("Rap/m\u00e0.mp3", "two")}, options("toTarget")),
			"toRight L:Rap/m\u00e1.mp3 >R:Rap/m\u00e1.mp3", "skip R:Rap/m\u00e0.mp3")
	})
}

func TestReq0003_27_SyncKeepsTheLibraryInStep(t *testing.T) {
	run := func(api folderAPI, input syncInventory, method, body string) SyncPlanItem {
		t.Helper()
		input.Approve = true
		plan := api.getPlan(input)
		session := api.start(input, plan)
		row := plan.Items[slices.IndexFunc(plan.Items, func(item SyncPlanItem) bool { return item.Action != "skip" })]
		api.response(method, session.endpoint("file", row.Key), strings.NewReader(body), session.Client, 200)
		return row
	}
	like := func(api folderAPI, file string) string {
		t.Helper()
		id := api.song(file).ID
		if _, err := api.server.Catalog.SetLiked(api.dir, id, true); err != nil {
			t.Fatal(err)
		}
		return id
	}
	t.Run("TC-106 a song deleted by sync can be restored", func(t *testing.T) {
		api := newFolderAPI(t, "Rap/a.mp3", "Rap/kept.mp3")
		id := like(api, "Rap/a.mp3")
		input := testUSBInventory("fromTarget", track("Rap/kept.mp3", "Rap/kept.mp3"))
		input.Options.Delete = true
		run(api, input, "DELETE", "")
		if len(api.songs()) != 1 || api.read("Rap/a.mp3") != "missing" {
			t.Fatal("the song is still listed")
		}
		api.response("POST", "/api/songs/"+id+"/restore", nil, "", 204)
		if song := api.song("Rap/a.mp3"); song.ID != id || !song.Liked || api.read("Rap/a.mp3") != "Rap/a.mp3" {
			t.Fatalf("restored = %+v", song)
		}
	})
	t.Run("TC-107 a replaced song keeps its like, also in another format", func(t *testing.T) {
		for _, file := range []string{"Rap/a.mp3", "Rap/a.webm"} {
			api := newFolderAPI(t, "Rap/a.mp3")
			id := api.edit("Rap/a.mp3", func(record *catalogSong) {
				record.VideoID, record.Liked, record.CoverKey = "abcdefghijk", true, "cover"
			})
			better := track(file, "better version")
			better.VideoID, better.Kbps = "abcdefghijk", 320
			input := testUSBInventory("fromTarget", better)
			input.Options.Policy = "target"
			if row := run(api, input, "PUT", "better version"); row.Action != "toLeft" || row.Left == nil {
				t.Fatalf("one video was seen as two songs: %+v", row)
			}
			if song := api.song(file); song.ID != id || !song.Liked || !strings.Contains(song.CoverURL, "v=cover") || song.Current.Kbps != 320 || api.read(file) != "better version" || len(api.songs()) != 1 {
				t.Fatalf("replaced = %+v", song)
			}
		}
	})
	t.Run("TC-108 a received song keeps the details another ytu saved", func(t *testing.T) {
		api := newFolderAPI(t)
		incoming := track("Rap/x.webm", "video")
		incoming.VideoID, incoming.Title, incoming.Artist, incoming.Seconds = "abcdefghijk", "Real title", "Singer", 61
		run(api, testUSBInventory("fromTarget", incoming), "PUT", "video")
		if song := api.song("Rap/x.webm"); song.Title != "Real title" || song.Artist != "Singer" || song.Seconds != 61 || song.VideoID != "abcdefghijk" {
			t.Fatalf("received = %+v", song)
		}
	})
	t.Run("TC-138 a long title is not cut", func(t *testing.T) {
		title := "Liên khúc nhạc trữ tình bolero hay nhất mọi thời đại những ca khúc chọn lọc 2026 không quảng cáo"
		api := newFolderAPI(t)
		incoming := track("Rap/"+title+".mp3", "long")
		incoming.VideoID, incoming.Title = "abcdefghijk", driveProperty(title, driveTextBytes)
		run(api, testUSBInventory("fromTarget", incoming), "PUT", "long")
		if incoming.Title == title || api.song(incoming.File).Title != title {
			t.Fatalf("title = %q", api.song(incoming.File).Title)
		}
		// The library lists the file with its tag first; sync then adds what Drive knows.
		api.edit(incoming.File, func(record *catalogSong) { record.Artist, record.VideoID = title, "" })
		incoming.Artist = driveProperty(title, driveTextBytes)
		if err := api.server.Catalog.RecordSync(api.dir, incoming.File, "", incoming); err != nil {
			t.Fatal(err)
		}
		if got := api.song(incoming.File).Artist; got != title {
			t.Fatalf("artist = %q", got)
		}
	})
	t.Run("TC-139 a deleted download does not name the next file", func(t *testing.T) {
		api := newFolderAPI(t, "Intro.mp3")
		if err := api.server.History.Append(HistoryEntry{ID: "job", Status: StatusDone, Title: "Real title", VideoID: "abcdefghijk",
			URL: "https://youtu.be/abcdefghijk", OutputPath: filepath.Join(api.dir, "Intro.mp3")}); err != nil {
			t.Fatal(err)
		}
		api.response("DELETE", "/api/songs/"+api.song("Intro.mp3").ID, nil, "", 204)
		api.put("Intro.mp3", "unrelated")
		if song := api.song("Intro.mp3"); song.Title != "Intro" || song.VideoID != "" {
			t.Fatalf("new song = %+v", song)
		}
	})
	t.Run("TC-109 deleting one kept version leaves the other", func(t *testing.T) {
		for _, deleted := range []string{"a.mp3", "a old.mp3"} {
			api := newFolderAPI(t, "a.mp3", "a old.mp3")
			id := like(api, "a.mp3")
			api.keepVersion("a.mp3", "a old.mp3")
			index := api.server.Catalog.index(api.dir)
			if err := api.service.trash(api.dir, deleted); err != nil {
				t.Fatal(err)
			}
			songs := api.songs()
			if len(songs) != 1 || songs[0].ID != id || !songs[0].Liked || songs[0].File == deleted || songs[0].FileMissing || len(songs[0].Older) != 0 || len(index.Retired) != 1 {
				t.Fatalf("after deleting %s: %+v", deleted, songs)
			}
		}
	})
	t.Run("TC-128 a new file at a sorted song's old path is another song", func(t *testing.T) {
		api := newFolderAPI(t, "Intro.mp3")
		if err := api.server.History.Append(HistoryEntry{ID: "job", Status: StatusDone, Title: "Real title", Artist: "Singer", VideoID: "abcdefghijk",
			URL: "https://youtu.be/abcdefghijk", Format: "mp3", Quality: "128k", OutputPath: filepath.Join(api.dir, "Intro.mp3")}); err != nil {
			t.Fatal(err)
		}
		id := api.song("Intro.mp3").ID
		api.arrange(map[string]string{"id": id, "folder": "Rap"})
		run(api, testUSBInventory("fromTarget", track("Intro.mp3", "unrelated")), "PUT", "unrelated")
		for range 2 {
			if song := api.song("Intro.mp3"); song.Title != "Intro" || song.VideoID != "" || song.ID == id {
				t.Fatalf("new song = %+v", song)
			}
			if song := api.song("Rap/Intro.mp3"); song.Title != "Real title" || song.VideoID != "abcdefghijk" {
				t.Fatalf("sorted song = %+v", song)
			}
		}
		// The same rule holds after the song went to the trash.
		api.response("DELETE", "/api/songs/"+id, nil, "", 204)
		api.put("Intro.mp3", "third")
		if song := api.song("Intro.mp3"); song.VideoID != "" {
			t.Fatalf("new song = %+v", song)
		}
	})
	t.Run("TC-129 replacing a kept older version keeps one song", func(t *testing.T) {
		for _, file := range []string{"a.mp3", "a.webm"} {
			api := newFolderAPI(t, "a new.mp3", "a.mp3")
			api.keepVersion("a new.mp3", "a.mp3")
			id := api.edit("a new.mp3", func(record *catalogSong) { record.VideoID, record.Current.Kbps = "abcdefghijk", 320 })
			api.put("a.mp3", "a.mp3")
			current, better := track("a new.mp3", "a new.mp3"), track(file, "better")
			current.VideoID, better.VideoID, better.Kbps = "abcdefghijk", "abcdefghijk", 256
			input := testUSBInventory("fromTarget", current, better)
			input.Options.Policy = "target"
			plan := api.getPlan(input)
			session := api.start(input, plan)
			row := syncPlanAction(t, plan, "toLeft")
			api.response("PUT", session.endpoint("file", row.Key), strings.NewReader("better"), session.Client, 200)
			songs := api.songs()
			if len(songs) != 1 || songs[0].ID != id || songs[0].FileMissing || len(songs[0].Older) != 1 || songs[0].Older[0].File != file || songs[0].Older[0].Kbps != 256 || api.read(file) != "better" {
				t.Fatalf("songs = %+v", songs)
			}
		}
	})
	t.Run("TC-140 a USB drive with the earlier file gets the new version", func(t *testing.T) {
		for _, file := range []string{"Rap/Song.mp3", "Rap/Song (1a2b3c4d).mp3"} {
			api := newFolderAPI(t, "Rap/Song.mp3")
			api.put("Rap/Song.mp3", "first version")
			api.getPlan(testUSBInventory("merge"))
			id := api.song("Rap/Song.mp3").ID
			if err := os.Remove(filepath.Join(api.dir, "Rap/Song.mp3")); err != nil {
				t.Fatal(err)
			}
			api.put(file, "a better version")
			info, err := os.Stat(filepath.Join(api.dir, file))
			if err != nil {
				t.Fatal(err)
			}
			index := api.server.Catalog.index(api.dir) // What a new download does to the song.
			record := index.Songs[id]
			record.File, record.Current.File = file, file
			record.setFileInfo(info)
			index.Songs[id] = record
			if _, err := api.server.Catalog.SetLiked(api.dir, id, true); err != nil { // Saves the edit above.
				t.Fatal(err)
			}
			reopened, err := NewCatalog(filepath.Dir(api.server.Catalog.filename))
			if err != nil {
				t.Fatal(err)
			}
			api.service.UseCatalog(reopened, api.server.History)
			// Only what the browser reports: no video ID, length or bit rate.
			old := testPeerFile("Rap/Song.mp3", "first version")
			expectPlan(t, api.getPlan(testUSBInventory("merge", old)).Items, "toRight L:"+file+" R:Rap/Song.mp3 >R:Rap/Song.mp3")
			remove := testUSBInventory("fromTarget", old)
			remove.Options.Delete = true
			expectPlan(t, api.getPlan(remove).Items, "skip L:"+file+" R:Rap/Song.mp3")
		}
	})
	t.Run("TC-150 a download at the place of a lost song is another song", func(t *testing.T) {
		api := newFolderAPI(t, "Intro.mp3")
		api.getPlan(testUSBInventory("merge"))
		id := api.edit("Intro.mp3", func(record *catalogSong) { record.VideoID, record.Liked = "aaaaaaaaaaa", true })
		api.put("Intro.mp3", "video B") // The first file is gone; a download takes its name.
		entry := HistoryEntry{ID: "job", Status: StatusDone, Title: "Intro", VideoID: "bbbbbbbbbbb", URL: "https://youtu.be/bbbbbbbbbbb",
			Format: "mp3", Quality: "128k", OutputPath: filepath.Join(api.dir, "Intro.mp3")}
		if err := api.server.Catalog.RecordDownload(api.dir, entry); err != nil {
			t.Fatal(err)
		}
		if songs := api.songs(); len(songs) != 1 || songs[0].ID == id || songs[0].Liked || songs[0].VideoID != "bbbbbbbbbbb" {
			t.Fatalf("songs = %+v", songs)
		}
		expectPlan(t, api.getPlan(testUSBInventory("merge", testPeerFile("Intro.mp3", "Intro.mp3"))).Items,
			"toRight L:Intro.mp3 >R:Intro (2).mp3", "toLeft R:Intro.mp3 >L:Intro (2).mp3")
	})
	t.Run("TC-151 a new music folder keeps what sync remembers", func(t *testing.T) {
		api := newFolderAPI(t, "Rap/a.mp3")
		old := time.Now().Add(-time.Hour).Truncate(time.Second)
		if err := os.Chtimes(filepath.Join(api.dir, "Rap/a.mp3"), old, old); err != nil {
			t.Fatal(err)
		}
		id := api.song("Rap/a.mp3").ID
		api.getPlan(testUSBInventory("merge"))
		next := t.TempDir()
		if _, err := moveMusicFolder(context.Background(), api.server.Settings, api.server.Catalog, SettingsPatch{OutputDir: next}); err != nil {
			t.Fatal(err)
		}
		if _, err := api.server.Catalog.Songs(next, nil); err != nil {
			t.Fatal(err)
		}
		if known := api.server.Catalog.Known(next)[id]; len(known) != 1 {
			t.Fatalf("known = %+v", known)
		}
	})
	t.Run("TC-145 a new cover does not make a second track", func(t *testing.T) {
		requireMediaTools(t)
		api := newFolderAPI(t)
		silentSongFile(t, filepath.Join(api.dir, "Song.mp3"))
		first := api.read("Song.mp3")
		api.getPlan(testUSBInventory("merge"))
		if _, err := api.server.Catalog.ApplyCover(context.Background(), api.dir, api.song("Song.mp3").ID, "1:1", testCoverPNG(t, 40, 24), true); err != nil {
			t.Fatal(err)
		}
		if api.read("Song.mp3") == first {
			t.Fatal("the cover did not change the file")
		}
		expectPlan(t, api.getPlan(testUSBInventory("merge", testPeerFile("Song.mp3", first))).Items, "toRight L:Song.mp3 R:Song.mp3 >R:Song.mp3")
	})
	t.Run("TC-146 a file changed by another program never replaces the USB copy", func(t *testing.T) {
		api := newFolderAPI(t, "Intro.mp3")
		api.getPlan(testUSBInventory("merge"))
		api.put("Intro.mp3", "an unrelated recording")
		expectPlan(t, api.getPlan(testUSBInventory("merge", testPeerFile("Intro.mp3", "Intro.mp3"))).Items,
			"toRight L:Intro.mp3 >R:Intro (2).mp3", "toLeft R:Intro.mp3 >L:Intro (2).mp3")
	})
	t.Run("TC-147 a song replaced from another video does not come back from Drive", func(t *testing.T) {
		old, current := syncFixture("Rap/a.mp3", "aaaaaaaaaaa", "old", 320, 4), syncFixture("Rap/a.mp3", "bbbbbbbbbbb", "new", 128, 2)
		current.Known = []SyncVersion{old, current}
		expectPlan(t, BuildSyncPlan([]SyncVersion{current}, []SyncVersion{old}, options("merge")), "toRight L:Rap/a.mp3 R:Rap/a.mp3 >R:Rap/a.mp3")
		remove := options("fromTarget")
		remove.Delete = true
		expectPlan(t, BuildSyncPlan([]SyncVersion{current}, []SyncVersion{old}, remove), "skip L:Rap/a.mp3 R:Rap/a.mp3")
	})
	t.Run("TC-148 spare copies settle in one sync", func(t *testing.T) {
		old, spare, current := track("Rap/a.mp3", "old"), track("a.mp3", "old"), track("Rap/a.mp3", "new")
		current.Known = []SyncVersion{old, current}
		here := []SyncVersion{current}
		expectPlan(t, BuildSyncPlan(here, []SyncVersion{old, spare}, options("merge")), "toRight L:Rap/a.mp3 R:Rap/a.mp3 >R:Rap/a.mp3", "skip R:a.mp3")
		expectPlan(t, BuildSyncPlan(here, []SyncVersion{track("Rap/a.mp3", "new"), spare}, options("merge")), "skip L:Rap/a.mp3 R:Rap/a.mp3", "skip R:a.mp3")
		// Without that history the spare copy is a version of its own.
		low, twin, high := syncFixture("Rap/a.mp3", "v", "low", 128, 2), syncFixture("a.mp3", "v", "low", 128, 2), syncFixture("Rap/a.mp3", "v", "high", 320, 4)
		expectPlan(t, BuildSyncPlan([]SyncVersion{low, twin}, []SyncVersion{high}, options("merge")), "toLeft L:Rap/a.mp3 R:Rap/a.mp3 >L:Rap/a.mp3", "toRight L:a.mp3 >R:a.mp3")
	})
	t.Run("TC-149 keeping both versions of a large file settles", func(t *testing.T) {
		big := func(file, digest string, size int64) SyncVersion {
			version := syncFixture(file, "", digest, 0, size)
			version.Seconds = 0
			if digest == "" {
				version.Digest = ""
			}
			return version
		}
		current := big("Remix/Mix.mp3", "new", 41<<20)
		current.Known = []SyncVersion{big("Remix/Mix.mp3", "old", 40<<20), big("Remix/Mix.mp3", "new", 41<<20)}
		// A replacement also gets a new name.
		renamed := big("Remix/Mix (1a2b3c4d).mp3", "new", 41<<20)
		renamed.Known = current.Known
		expectPlan(t, BuildSyncPlan([]SyncVersion{renamed}, []SyncVersion{big("Remix/Mix.mp3", "", 40<<20)}, options("merge")),
			"toRight L:Remix/Mix (1a2b3c4d).mp3 R:Remix/Mix.mp3 >R:Remix/Mix.mp3")
		expectPlan(t, BuildSyncPlan([]SyncVersion{renamed}, []SyncVersion{big("Remix/Mix.mp3", "", 41<<20)}, options("merge")),
			"skip L:Remix/Mix (1a2b3c4d).mp3 R:Remix/Mix.mp3")
		restored := big("Remix/Mix (1a2b3c4d).mp3", "old", 40<<20)
		restored.Known = current.Known
		expectPlan(t, BuildSyncPlan([]SyncVersion{restored}, []SyncVersion{big("Remix/Mix.mp3", "", 40<<20)}, options("merge")),
			"skip L:Remix/Mix (1a2b3c4d).mp3 R:Remix/Mix.mp3")
		both := options("merge")
		both.Policy = "both"
		expectPlan(t, BuildSyncPlan([]SyncVersion{current}, []SyncVersion{big("Remix/Mix.mp3", "", 40<<20)}, both),
			"both L:Remix/Mix.mp3 R:Remix/Mix.mp3 >L:Remix/Mix (MP3).mp3 >R:Remix/Mix (MP3).mp3")
		expectPlan(t, BuildSyncPlan([]SyncVersion{current, big("Remix/Mix (MP3).mp3", "old", 40<<20)},
			[]SyncVersion{big("Remix/Mix.mp3", "", 40<<20), big("Remix/Mix (MP3).mp3", "", 41<<20)}, both),
			"skip L:Remix/Mix.mp3 R:Remix/Mix (MP3).mp3", "skip L:Remix/Mix (MP3).mp3 R:Remix/Mix.mp3")
	})
	t.Run("TC-143 another recording at the place of a lost song is its own song", func(t *testing.T) {
		for _, returns := range []bool{false, true} {
			api := newFolderAPI(t, "Rap/Intro.mp3")
			api.getPlan(testUSBInventory("merge"))
			id := api.edit("Rap/Intro.mp3", func(record *catalogSong) {
				record.Title, record.VideoID, record.Liked = "Old song", "aaaaaaaaaaa", true
			})
			if err := os.Remove(filepath.Join(api.dir, "Rap/Intro.mp3")); err != nil {
				t.Fatal(err)
			}
			body := "another recording"
			if returns {
				body = "Rap/Intro.mp3"
			}
			run(api, testUSBInventory("merge", testPeerFile("Rap/Intro.mp3", body)), "PUT", body)
			songs := api.songs()
			if len(songs) != 1 || (songs[0].ID == id) != returns || songs[0].Liked != returns || (songs[0].VideoID != "") != returns || songs[0].FileMissing {
				t.Fatalf("returns = %v, songs = %+v", returns, songs)
			}
		}
	})
	t.Run("TC-153 the video ID, the size or a remembered file brings a lost song back", func(t *testing.T) {
		lost := catalogSong{Song: Song{VideoID: "aaaaaaaaaaa", Bytes: 10}, Known: []SyncVersion{track("a.mp3", "earlier")}}
		for _, test := range []struct {
			file SyncVersion
			same bool
		}{
			{SyncVersion{VideoID: "aaaaaaaaaaa", Bytes: 99}, true},
			{SyncVersion{VideoID: "bbbbbbbbbbb", Bytes: 10}, false},
			{SyncVersion{File: "a.mp3", Bytes: 10}, true},
			{track("a.mp3", "earlier"), true},
			{track("a.mp3", "something else"), false},
		} {
			if got := lost.received(test.file); got != test.same {
				t.Fatalf("%+v: same song = %v", test.file, got)
			}
		}
	})
	t.Run("TC-144 restoring a song never shares a file", func(t *testing.T) {
		api := newFolderAPI(t, "Rap/a.mp3")
		id := api.song("Rap/a.mp3").ID
		if err := os.Remove(filepath.Join(api.dir, "Rap/a.mp3")); err != nil {
			t.Fatal(err)
		}
		api.response("DELETE", "/api/songs/"+id, nil, "", 204)
		api.put("Rap/a.mp3", "new song")
		other := api.song("Rap/a.mp3").ID
		if err := api.server.Catalog.Restore(api.dir, id); !errors.Is(err, ErrSongConflict) {
			t.Fatalf("restore = %v", err)
		}
		if songs := api.songs(); len(songs) != 1 || songs[0].ID != other {
			t.Fatalf("songs = %+v", songs)
		}
		// The other way round: the new song lost its file, so the place is free.
		api.response("DELETE", "/api/songs/"+other, nil, "", 204)
		api.put("Rap/a.mp3", "third")
		third := api.song("Rap/a.mp3").ID
		if err := os.Remove(filepath.Join(api.dir, "Rap/a.mp3")); err != nil {
			t.Fatal(err)
		}
		if err := api.server.Catalog.Restore(api.dir, other); err != nil {
			t.Fatal(err)
		}
		if songs := api.songs(); len(songs) != 1 || songs[0].ID != other || songs[0].ID == third || api.read("Rap/a.mp3") != "new song" {
			t.Fatalf("songs = %+v", songs)
		}
	})
}
