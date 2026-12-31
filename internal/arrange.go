package internal

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// fallbackGenre receives songs nothing else fits, so it cannot be renamed or deleted.
const fallbackGenre = "Khác"

var defaultGenres = []string{"Nhạc trẻ", "Remix", "Bolero", "Rap", "Lofi", "Không lời", fallbackGenre}

// Checked in this order: a "lofi remix" is Lofi.
var genreKeywords = []struct {
	genre string
	words []string
}{
	{"Lofi", []string{"lofi", "lo fi", "chill beats"}},
	{"Remix", []string{"remix", "vinahouse", "nonstop", "edm", "mashup", "house mix"}},
	{"Bolero", []string{"bolero", "trữ tình", "nhạc vàng"}},
	{"Rap", []string{"rap", "rapper", "hiphop", "hip hop", "cypher"}},
	{"Không lời", []string{"không lời", "instrumental", "hòa tấu", "piano cover", "piano solo", "guitar solo", "bgm"}},
	{"Nhạc trẻ", []string{"nhạc trẻ", "vpop", "v pop", "ballad"}},
}

var errGenre = errors.New("invalid genre")

func validGenre(name string) bool {
	if name != strings.TrimSpace(name) || utf8.RuneCountInString(name) > 60 || name != usbSafeName(name) ||
		!validMusicPath(name+"/a") || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	// Windows cannot open folders with a device name.
	device := strings.ToUpper(name)
	return name != "audio" && !slices.Contains([]string{"CON", "PRN", "AUX", "NUL"}, device) &&
		!(len(device) == 4 && (device[:3] == "COM" || device[:3] == "LPT") && device[3] >= '0' && device[3] <= '9')
}

func findGenre(genres []string, name string) string {
	for _, genre := range genres {
		if name != "" && folderKey(genre) == folderKey(name) {
			return genre
		}
	}
	return ""
}

func genreOf(genres []string, file string) string {
	top, _, _ := strings.Cut(musicFolder(file), "/")
	return findGenre(genres, top)
}

// spacedWords keeps letters with their accents and turns the rest into single spaces.
func spacedWords(text string) string {
	words := strings.FieldsFunc(strings.ToLower(text), func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsNumber(c) && !unicode.IsMark(c)
	})
	return " " + strings.Join(words, " ") + " "
}

// matchGenre looks for whole words. "Rạp" is not "rap", but "tru tinh" is "trữ tình".
func matchGenre(genres []string, text string) string {
	exact := spacedWords(text)
	folded := " " + syncName(exact) + " "
	contains := func(word string) bool {
		word = spacedWords(word)
		if word == "  " {
			return false // The name has no letters, such as an emoji.
		}
		if plain := " " + syncName(word) + " "; plain != word {
			return strings.Contains(folded, plain)
		}
		return strings.Contains(exact, word)
	}
	for _, genre := range genres {
		if genre != fallbackGenre && !slices.Contains(defaultGenres, genre) && contains(genre) {
			return genre
		}
	}
	for _, known := range genreKeywords {
		if genre := findGenre(genres, known.genre); genre != "" && slices.ContainsFunc(known.words, contains) {
			return genre
		}
	}
	return ""
}

type arrangeItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist,omitempty"`
	Folder string `json:"folder"`
	Genre  string `json:"genre"`
	Reason string `json:"reason,omitempty"`
}

func arrangeItems(dir string, genres []string, songs []Song) []arrangeItem {
	byArtist := make(map[string]map[string]int)
	for _, song := range songs {
		if genre := genreOf(genres, song.File); song.Artist != "" && genre != "" && genre != fallbackGenre {
			artist := syncName(song.Artist)
			if byArtist[artist] == nil {
				byArtist[artist] = make(map[string]int)
			}
			byArtist[artist][genre]++
		}
	}
	root, err := os.OpenRoot(dir)
	if err == nil {
		defer root.Close()
	}
	items := make([]arrangeItem, 0, len(songs))
	for _, song := range songs {
		if song.FileMissing {
			continue
		}
		item := arrangeItem{ID: song.ID, Title: song.Title, Artist: song.Artist, Folder: musicFolder(song.File)}
		if item.Folder != "" {
			item.Genre = genreOf(genres, song.File)
			items = append(items, item)
			continue
		}
		best := 0
		for _, genre := range genres {
			if count := byArtist[syncName(song.Artist)][genre]; count > best {
				item.Genre, item.Reason, best = genre, "artist", count
			}
		}
		if item.Genre == "" && root != nil {
			item.Genre, item.Reason = matchGenre(genres, fileGenre(root, song)), "tag"
		}
		if item.Genre == "" {
			item.Genre, item.Reason = matchGenre(genres, song.Title+" / "+song.Artist), "keyword"
		}
		if item.Genre == "" {
			item.Genre, item.Reason = fallbackGenre, "unsure"
		}
		items = append(items, item)
	}
	return items
}

func fileGenre(root *os.Root, song Song) string {
	file, err := root.Open(song.File)
	if err != nil {
		return ""
	}
	defer file.Close()
	metadata, err := readID3Tags(file, song.Bytes, 8<<20)
	if err != nil {
		return ""
	}
	return metadata.Genre()
}

// diskFolder returns the existing folder that folder names, whatever its case or accents.
func diskFolder(root *os.Root, folder string) string {
	entries, err := os.ReadDir(filepath.Join(root.Name(), path.Dir(folder)))
	if err != nil {
		return folder
	}
	found := folder
	for _, entry := range entries {
		name := path.Join(path.Dir(folder), entry.Name())
		if entry.IsDir() && name == folder {
			return folder
		}
		if entry.IsDir() && !hiddenFolder(entry.Name()) && folderKey(name) == folderKey(folder) {
			found = name
		}
	}
	return found
}

func freeMusicPath(root *os.Root, folder, name string) (string, error) {
	ext := path.Ext(name)
	for n := 1; n < 1000; n++ {
		candidate := path.Join(folder, name)
		if n > 1 {
			candidate = path.Join(folder, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext))
		}
		if _, err := root.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", ErrSongConflict
}

// moveFiles renames files and every record that names them. The caller holds c.mu.
func (c *Catalog) moveFiles(root *os.Root, index *libraryIndex, moves []trashMove) error {
	for i, move := range moves {
		if err := moveSongFile(root, move.File, move.To); err != nil {
			return errors.Join(err, rollbackTrash(root, moves[:i], false))
		}
	}
	prior := maps.Clone(index.Songs)
	for id, record := range index.Songs {
		// The place was free, so a song listed there lost its file. One file has one song.
		if record.DeletedAt == nil && slices.ContainsFunc(moves, func(move trashMove) bool { return move.To == record.File }) {
			delete(index.Songs, id)
		}
	}
	index.renameFiles(func(file string) string {
		for _, move := range moves {
			if move.File == file {
				return move.To
			}
		}
		return file
	}, false)
	if err := c.save(); err != nil {
		index.Songs = prior
		return errors.Join(err, rollbackTrash(root, moves, false))
	}
	return nil
}

func (index *libraryIndex) renameFiles(rename func(string) string, trashed bool) (restore func()) {
	prior := make(map[string]catalogSong)
	for id, record := range index.Songs {
		if record.DeletedAt != nil && !trashed {
			continue
		}
		prior[id] = record
		record.File, record.Current.File = rename(record.File), rename(record.Current.File)
		record.Older = slices.Clone(record.Older)
		for i := range record.Older {
			record.Older[i].File = rename(record.Older[i].File)
		}
		record.Trash = slices.Clone(record.Trash)
		for i := range record.Trash {
			record.Trash[i].File = rename(record.Trash[i].File)
		}
		index.Songs[id] = record
	}
	return func() {
		for id, record := range prior {
			index.Songs[id] = record
		}
	}
}

// MoveFile renames one file and keeps the song it belongs to.
func (c *Catalog) MoveFile(dir, from, to string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.moveFiles(root, c.index(dir), []trashMove{{File: from, To: to}})
}

// Move puts a song and its older versions in folder. name restores an earlier
// file name when it is not empty. It returns the song's previous path.
func (c *Catalog) Move(dir, id, folder, name string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.index(dir)
	record, ok := index.Songs[id]
	if !ok || record.DeletedAt != nil {
		return "", os.ErrNotExist
	}
	if name == "" {
		name = path.Base(record.File)
	}
	target := path.Join(folder, name)
	if !validCatalogFile(target) || path.Base(name) != name || !strings.EqualFold(path.Ext(name), path.Ext(record.File)) {
		return "", os.ErrPermission
	}
	if folder != "" {
		folder = diskFolder(root, folder)
	}
	if path.Join(folder, name) == record.File {
		return record.File, nil
	}
	if target, err = freeMusicPath(root, folder, name); err != nil {
		return "", err
	}
	moves := []trashMove{{File: record.File, To: target}}
	for _, version := range record.Older {
		if _, err := root.Lstat(version.File); err != nil || musicFolder(version.File) == folder {
			continue
		}
		older, err := freeMusicPath(root, folder, path.Base(version.File))
		if err != nil {
			return "", err
		}
		moves = append(moves, trashMove{File: version.File, To: older})
	}
	return record.File, c.moveFiles(root, index, moves)
}

// changeGenre adds (from empty), deletes (to empty) or renames a genre and its folder.
func (c *Catalog) changeGenre(settings *SettingsStore, from, to string) error {
	cfg := settings.Get()
	genres := slices.Clone(cfg.Genres)
	at := slices.Index(genres, from)
	if from == "" && to == "" || from != "" && (at < 0 || from == fallbackGenre) || to != "" && !validGenre(to) {
		return errGenre
	}
	if used := findGenre(genres, to); used != "" && used != from {
		return ErrSongConflict
	}
	switch {
	case from == "":
		return settings.Patch(SettingsPatch{Genres: append(genres, to)})
	case to == "":
		genres = slices.Delete(genres, at, at+1)
	default:
		genres[at] = to
	}

	root, err := os.OpenRoot(cfg.OutputDir)
	if err != nil {
		return err
	}
	defer root.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	folder := diskFolder(root, from)
	info, err := root.Lstat(folder)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	if to == "" {
		files, partial, err := musicFiles(root)
		if err := errors.Join(partial, err); err != nil {
			return err
		}
		if slices.ContainsFunc(files, func(file musicFile) bool {
			return strings.HasPrefix(file.name, folder+"/") && syncFileType(file.name) != ""
		}) {
			return errGenreUsed
		}
		if err := settings.Patch(SettingsPatch{Genres: genres}); err != nil {
			return err
		}
		_ = root.Remove(folder) // A folder holding other files stays; it has no songs.
		return nil
	}
	if folder == to {
		return settings.Patch(SettingsPatch{Genres: genres})
	}
	if other, err := root.Lstat(diskFolder(root, to)); err == nil && (missing || !os.SameFile(info, other)) {
		return ErrSongConflict
	}
	rename := func(from, to string) error {
		if missing {
			return nil // Songs in the trash still follow the new name.
		}
		return os.Rename(filepath.Join(root.Name(), from), filepath.Join(root.Name(), to))
	}
	if err := rename(folder, to); err != nil {
		return err
	}
	restore := c.index(cfg.OutputDir).renameFiles(func(file string) string {
		if rest, ok := strings.CutPrefix(file, folder+"/"); ok {
			return to + "/" + rest
		}
		return file
	}, true)
	err = c.save()
	if err == nil {
		err = settings.Patch(SettingsPatch{Genres: genres})
	}
	if err != nil {
		restore()
		return errors.Join(err, rename(to, folder), c.save())
	}
	return nil
}

var errGenreUsed = errors.New("genre still has songs")

// lockLibrary stops sync from starting or running while songs change folders.
func (s *Server) lockLibrary(w http.ResponseWriter) (unlock func(), ok bool) {
	if s.Sync == nil {
		return func() {}, true
	}
	s.Sync.mu.Lock()
	if s.Sync.activeLocked() != nil {
		s.Sync.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"code": "sync_running", "retryable": true})
		return nil, false
	}
	s.Sync.moved++
	return s.Sync.mu.Unlock, true
}

// GET /api/arrange
func (s *Server) HandleArrange(w http.ResponseWriter, _ *http.Request) {
	cfg := s.Settings.Get()
	songs, err := s.Catalog.Songs(cfg.OutputDir, s.History.GetAll())
	if err != nil {
		catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"genres": cfg.Genres, "items": arrangeItems(cfg.OutputDir, cfg.Genres, songs)})
}

// POST /api/arrange
func (s *Server) HandleArrangeApply(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Items []struct {
			ID     string `json:"id"`
			Folder string `json:"folder"`
			Name   string `json:"name"`
		} `json:"items"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&input) != nil || len(input.Items) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "arrange_invalid"})
		return
	}
	unlock, ok := s.lockLibrary(w)
	if !ok {
		return
	}
	defer unlock()
	// A download publishes its file under the same lock.
	s.Worker.publish.Lock()
	defer s.Worker.publish.Unlock()
	cfg := s.Settings.Get()
	type moved struct {
		ID     string `json:"id"`
		Folder string `json:"folder"`
		Name   string `json:"name"`
	}
	type failed struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	done, failures := []moved{}, []failed{}
	for _, item := range input.Items {
		err := errGenre
		from := ""
		// Undo names the earlier file and may return it to a folder that is not a genre.
		if item.Folder == "" || item.Name != "" || slices.Contains(cfg.Genres, item.Folder) {
			from, err = s.Catalog.Move(cfg.OutputDir, item.ID, item.Folder, item.Name)
		}
		if err != nil {
			code := "move_failed"
			if errors.Is(err, os.ErrNotExist) {
				code = "song_missing"
			} else if errors.Is(err, errGenre) {
				code = "genre_missing"
			}
			failures = append(failures, failed{item.ID, code})
			continue
		}
		done = append(done, moved{item.ID, musicFolder(from), path.Base(from)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"moved": done, "failed": failures})
}

// POST /api/genres
func (s *Server) HandleGenres(w http.ResponseWriter, r *http.Request) {
	var input struct{ From, To string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "genre_invalid"})
		return
	}
	unlock, ok := s.lockLibrary(w)
	if !ok {
		return
	}
	defer unlock()
	// A finished download is recorded under the folder name it was given.
	s.Worker.publish.Lock()
	defer s.Worker.publish.Unlock()
	err := s.Catalog.changeGenre(s.Settings, input.From, strings.TrimSpace(input.To))
	switch {
	case errors.Is(err, errGenre):
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "genre_invalid"})
	case errors.Is(err, ErrSongConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"code": "genre_exists"})
	case errors.Is(err, errGenreUsed):
		writeJSON(w, http.StatusConflict, map[string]string{"code": "genre_used"})
	case err != nil:
		catalogError(w, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"genres": s.Settings.Get().Genres})
	}
}
