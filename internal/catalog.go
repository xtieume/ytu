package internal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type SongVersion struct {
	File    string `json:"file"`
	Type    string `json:"type"`
	Quality string `json:"quality"`
	Kbps    int    `json:"kbps"`
	Bytes   int64  `json:"bytes"`
}

type Song struct {
	libraryTrack
	ID          string        `json:"id"`
	VideoID     string        `json:"videoId,omitempty"`
	SourceURL   string        `json:"sourceUrl,omitempty"`
	Artist      string        `json:"artist,omitempty"`
	Seconds     int           `json:"seconds"`
	Current     SongVersion   `json:"current"`
	Older       []SongVersion `json:"older"`
	CoverURL    string        `json:"coverUrl"`
	CoverRatio  string        `json:"coverRatio,omitempty"`
	Liked       bool          `json:"liked"`
	FileMissing bool          `json:"fileMissing"`
	Bytes       int64         `json:"bytes"`
}

type trashMove struct {
	File string `json:"file"`
	To   string `json:"to"`
}

type catalogSong struct {
	Song
	DeletedAt   *time.Time  `json:"deletedAt,omitempty"`
	Trash       []trashMove `json:"trash,omitempty"`
	CoverKey    string      `json:"coverKey,omitempty"`
	SourceCover string      `json:"sourceCover,omitempty"`
	ModifiedAt  time.Time   `json:"modifiedAt"`
	// Known lists the files of this song that sync has seen, oldest first.
	Known []SyncVersion `json:"known,omitempty"`
}

type libraryIndex struct {
	Songs   map[string]catalogSong `json:"songs"`
	Retired map[string]time.Time   `json:"retired,omitempty"`
}

type Catalog struct {
	mu       sync.Mutex
	filename string
	covers   string
	indexes  map[string]*libraryIndex
}

var ErrSongConflict = errors.New("song changed or destination already exists")

func NewCatalog(dir string) (*Catalog, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	c := &Catalog{
		filename: filepath.Join(dir, "catalog.json"),
		covers:   filepath.Join(dir, "covers"),
		indexes:  make(map[string]*libraryIndex),
	}
	data, err := os.ReadFile(c.filename)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &c.indexes); err != nil {
		return nil, fmt.Errorf("read song catalog: %w", err)
	}
	if c.indexes == nil {
		c.indexes = make(map[string]*libraryIndex)
	}
	return c, nil
}

func (c *Catalog) index(dir string) *libraryIndex {
	key, err := filepath.Abs(dir)
	if err != nil {
		key = filepath.Clean(dir)
	}
	index := c.indexes[key]
	if index == nil {
		index = &libraryIndex{Songs: make(map[string]catalogSong), Retired: make(map[string]time.Time)}
		c.indexes[key] = index
	}
	if index.Songs == nil {
		index.Songs = make(map[string]catalogSong)
	}
	if index.Retired == nil {
		index.Retired = make(map[string]time.Time)
	}
	return index
}

func (c *Catalog) save() error {
	data, err := json.Marshal(c.indexes)
	if err != nil {
		return err
	}
	return writeCatalogFile(c.filename, data)
}

func writeCatalogFile(filename string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(filename), ".ytu-catalog-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	if writeErr != nil {
		tmp.Close()
		return writeErr
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filename)
}

func newCatalogID() string {
	var value [16]byte
	rand.Read(value[:])
	return hex.EncodeToString(value[:])
}

func validCatalogFile(name string) bool {
	return audioTypes[strings.ToLower(filepath.Ext(name))] != "" && validMusicPath(name)
}

func (c *Catalog) Songs(dir string, history []HistoryEntry) ([]Song, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, _, err := musicFiles(root)
	if err != nil {
		return nil, err
	}
	index := c.index(dir)
	priorSongs := make(map[string]catalogSong, len(index.Songs))
	for id, record := range index.Songs {
		priorSongs[id] = record
	}
	priorRetired := make(map[string]time.Time, len(index.Retired))
	for file, expiry := range index.Retired {
		priorRetired[file] = expiry
	}
	byFile := make(map[string]string, len(index.Songs))
	reserved := make(map[string]bool)
	for id, record := range index.Songs {
		if record.DeletedAt != nil {
			continue
		}
		byFile[record.File] = id
		for _, version := range record.Older {
			reserved[version.File] = true
		}
	}
	provenance := make(map[string]HistoryEntry, len(history))
	for _, entry := range history {
		if entry.OutputPath == "" {
			continue
		}
		if name := relativeMusicPath(dir, entry.OutputPath); name != "" {
			if prior, ok := provenance[name]; !ok || entry.CompletedAt.After(prior.CompletedAt) {
				provenance[name] = entry
			}
		}
	}

	changed := c.pruneTrash(root, index, time.Now())
	present := make(map[string]bool, len(entries))
	onDisk := make(map[string]bool, len(entries))
	for _, item := range entries {
		onDisk[item.name] = true
	}
	if index.followMoves(root, entries, byFile, reserved, onDisk) {
		changed = true
	}
	// History names the path a download was saved to. When its song is somewhere
	// else now, or in the trash, a file at that path is another track.
	elsewhere := make(map[string]bool)
	for _, record := range index.Songs {
		if record.VideoID != "" && (record.DeletedAt != nil || historyVideo(provenance[record.File]) != record.VideoID) {
			elsewhere[record.VideoID] = true
		}
	}
	for name, entry := range provenance {
		if elsewhere[historyVideo(entry)] {
			delete(provenance, name)
		}
	}
	for _, item := range entries {
		name := item.name
		if !validCatalogFile(name) || reserved[name] {
			continue
		}
		info, err := item.entry.Info()
		if err != nil {
			// An unreadable entry is different from a missing file.
			present[name] = true
			continue
		}
		if info.Size() == 0 {
			continue
		}
		present[name] = true
		id := byFile[name]
		record, exists := index.Songs[id]
		if !exists {
			record = makeCatalogSong(name, info)
			if item, ok := provenance[name]; ok {
				record.applyHistory(item)
			} else {
				readLocalSongTags(root, &record)
			}
			id = record.ID
			index.Songs[id] = record
			changed = true
			continue
		}
		if record.SourceURL == "" {
			if item, ok := provenance[name]; ok {
				record.applyHistory(item)
				changed = true
			}
		}
		if record.Bytes != info.Size() || !record.ModifiedAt.Equal(info.ModTime()) {
			// Another program wrote this file, so it may be another recording.
			record.Known = nil
			record.setFileInfo(info)
			changed = true
		}
		index.Songs[id] = record
	}
	if changed {
		if err := c.save(); err != nil {
			index.Songs = priorSongs
			index.Retired = priorRetired
			return nil, err
		}
	}
	songs := make([]Song, 0, len(index.Songs))
	for _, record := range index.Songs {
		if record.DeletedAt == nil {
			song := record.view(!present[record.File])
			songs = append(songs, song)
		}
	}
	sort.Slice(songs, func(i, j int) bool {
		if songs[i].AddedAt.Equal(songs[j].AddedAt) {
			return songs[i].File < songs[j].File
		}
		return songs[i].AddedAt.After(songs[j].AddedAt)
	})
	return songs, nil
}

// followMoves keeps a song's identity when another program moved its file to a
// different folder. An ambiguous match is left alone instead of guessed.
func (index *libraryIndex) followMoves(root *os.Root, entries []musicFile, byFile map[string]string, reserved, onDisk map[string]bool) bool {
	added := make(map[string][]string)
	for _, item := range entries {
		if name := item.name; validCatalogFile(name) && byFile[name] == "" && !reserved[name] {
			key := syncName(path.Base(name))
			added[key] = append(added[key], name)
		}
	}
	if len(added) == 0 {
		return false
	}
	find := func(file string, same func(os.FileInfo) bool) string {
		old, err := root.Lstat(file)
		if onDisk[file] || err != nil && !errors.Is(err, os.ErrNotExist) {
			return ""
		}
		if err == nil {
			// Only the spelling changed on a disk that ignores case or Unicode form.
			same = func(info os.FileInfo) bool { return os.SameFile(old, info) }
		}
		found := ""
		for _, name := range added[syncName(path.Base(file))] {
			if info, err := root.Lstat(name); err == nil && same(info) {
				if found != "" {
					return ""
				}
				found = name
			}
		}
		return found
	}
	claims := make(map[string][]string)
	for file, id := range byFile {
		record := index.Songs[id]
		if name := find(file, func(info os.FileInfo) bool {
			return info.Size() == record.Bytes && info.ModTime().Equal(record.ModifiedAt)
		}); name != "" {
			claims[name] = append(claims[name], id)
		}
	}
	changed := false
	for name, ids := range claims {
		if len(ids) != 1 {
			continue
		}
		record := index.Songs[ids[0]]
		delete(byFile, record.File)
		record.File, record.Current.File = name, name
		byFile[name] = record.ID
		record.Older = slices.Clone(record.Older)
		for i, version := range record.Older {
			if moved := find(version.File, func(info os.FileInfo) bool { return info.Size() == version.Bytes }); moved != "" && !reserved[moved] {
				record.Older[i].File = moved
				reserved[moved] = true
			}
		}
		index.Songs[record.ID] = record
		changed = true
	}
	return changed
}

func makeCatalogSong(name string, info os.FileInfo) catalogSong {
	ext := filepath.Ext(name)
	format := strings.ToLower(strings.TrimPrefix(ext, "."))
	record := catalogSong{Song: Song{
		ID:           newCatalogID(),
		libraryTrack: libraryTrack{File: name, Title: strings.TrimSuffix(path.Base(name), ext), Format: format, AddedAt: info.ModTime()},
		Current:      SongVersion{File: name, Type: format},
		Older:        make([]SongVersion, 0),
	}}
	record.setFileInfo(info)
	return record
}

func (record *catalogSong) setFileInfo(info os.FileInfo) {
	record.Bytes = info.Size()
	record.Current.Bytes = info.Size()
	record.ModifiedAt = info.ModTime()
}

func historyVideo(entry HistoryEntry) string {
	if entry.VideoID == "" {
		if parsed, err := ParseYouTubeURL(entry.URL); err == nil {
			return parsed.VideoID
		}
	}
	return entry.VideoID
}

func (record *catalogSong) applyHistory(entry HistoryEntry) {
	if entry.Title != "" {
		record.Title = entry.Title
	}
	if entry.Artist != "" {
		record.Artist = entry.Artist
	}
	if entry.Seconds > 0 {
		record.Seconds = entry.Seconds
	}
	if video := historyVideo(entry); video != "" {
		record.VideoID = video
	}
	record.SourceURL = entry.URL
	record.SourceCover = entry.ThumbnailURL
	record.Current.Quality = entry.Quality
	if entry.Format == "mp3" {
		record.Current.Kbps, _ = strconv.Atoi(strings.TrimSuffix(entry.Quality, "k"))
	}
}

func (record catalogSong) view(missing bool) Song {
	song := record.Song
	song.FileMissing = missing
	song.Older = append([]SongVersion{}, song.Older...)
	if record.CoverKey != "" {
		song.CoverURL = "/api/artwork?id=" + song.ID + "&v=" + record.CoverKey
	} else if !missing {
		song.CoverURL = "/api/artwork?file=" + url.QueryEscape(song.File) + "&v=" + strconv.FormatInt(record.ModifiedAt.UnixNano(), 10)
	}
	return song
}

func (c *Catalog) RecordDownload(dir string, entry HistoryEntry) error {
	name := relativeMusicPath(dir, entry.OutputPath)
	if name == "" {
		return os.ErrPermission
	}
	if !validCatalogFile(name) {
		return os.ErrNotExist
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return os.ErrNotExist
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.index(dir)
	songs := maps.Clone(index.Songs)
	for id, current := range index.Songs {
		if current.File == name && current.DeletedAt == nil {
			prior := current
			if !current.received(SyncVersion{VideoID: historyVideo(entry), Bytes: info.Size()}) {
				delete(index.Songs, id) // Its file is gone, and this is another recording.
				break
			}
			current.applyHistory(entry)
			current.setFileInfo(info)
			index.Songs[id] = current
			if err := c.save(); err != nil {
				index.Songs[id] = prior
				return err
			}
			return nil
		}
	}
	record := makeCatalogSong(name, info)
	record.applyHistory(entry)
	index.Songs[record.ID] = record
	if err := c.save(); err != nil {
		index.Songs = songs
		return err
	}
	return nil
}

// Known returns the files that sync has seen for each song.
func (c *Catalog) Known(dir string) map[string][]SyncVersion {
	c.mu.Lock()
	defer c.mu.Unlock()
	known := make(map[string][]SyncVersion)
	for id, record := range c.index(dir).Songs {
		known[id] = record.Known
	}
	return known
}

// Remember keeps the digest of each song's file, so a later sync recognises an
// older version on a USB drive after a new download or cover changed the file.
func (c *Catalog) Remember(dir string, files []SyncVersion) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.index(dir)
	prior, changed := maps.Clone(index.Songs), false
	for _, file := range files {
		record, ok := index.Songs[file.ID]
		if !ok || record.File != file.File || slices.ContainsFunc(record.Known, func(known SyncVersion) bool { return syncSame(known, file) }) {
			continue
		}
		known := append(slices.Clone(record.Known), SyncVersion{File: file.File, Type: file.Type, Bytes: file.Bytes, Digest: file.Digest})
		record.Known = known[max(0, len(known)-20):]
		index.Songs[file.ID] = record
		changed = true
	}
	if !changed {
		return nil
	}
	if err := c.save(); err != nil {
		index.Songs = prior
		return err
	}
	return nil
}

// received reports whether a file that sync or a download stored at this song's path is this
// song, and not another one that took the place of a lost file.
func (record *catalogSong) received(version SyncVersion) bool {
	if record.VideoID != "" && version.VideoID != "" {
		return record.VideoID == version.VideoID
	}
	return record.Bytes == version.Bytes ||
		slices.ContainsFunc(record.Known, func(known SyncVersion) bool { return syncSame(known, version) })
}

// RecordSync describes a file that sync received. A file of another type keeps
// the song, like and cover of the file it replaced.
func (c *Catalog) RecordSync(dir, file, replaced string, version SyncVersion) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(file)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.index(dir)
	prior := maps.Clone(index.Songs)
	var record catalogSong
	for id, current := range index.Songs {
		if current.DeletedAt != nil {
			continue
		}
		at := slices.IndexFunc(current.Older, func(older SongVersion) bool { return replaced != "" && older.File == replaced })
		if at >= 0 {
			current.Older = slices.Clone(current.Older)
			current.Older[at] = SongVersion{File: file, Type: version.Type, Quality: version.Quality, Kbps: version.Kbps, Bytes: info.Size()}
			index.Songs[id] = current
			if err := c.save(); err != nil {
				index.Songs = prior
				return err
			}
			return nil
		}
		if replaced != "" && current.File == replaced {
			record = current
		} else if current.File == file {
			// The library may have listed the new file before this call.
			delete(index.Songs, id)
			if record.ID == "" && current.received(version) {
				record = current
			}
		}
	}
	if record.ID == "" {
		record = makeCatalogSong(file, info)
		readLocalSongTags(root, &record)
	}
	record.File, record.Format = file, version.Type
	record.Current = SongVersion{File: file, Type: version.Type, Quality: version.Quality, Kbps: version.Kbps}
	record.setFileInfo(info)
	if version.VideoID != "" && record.VideoID == "" {
		// Only a file that ytu uploaded names its video, so its details are trusted.
		record.VideoID, record.SourceURL = version.VideoID, YouTubeLink{VideoID: version.VideoID}.VideoURL()
		// Drive keeps only the start of a long text. The file may hold all of it.
		if driveProperty(record.Title, driveTextBytes) != version.Title {
			record.Title = version.Title
		}
		if driveProperty(record.Artist, driveTextBytes) != version.Artist {
			record.Artist = version.Artist
		}
		record.Seconds = int(version.Seconds)
	}
	index.Songs[record.ID] = record
	if err := c.save(); err != nil {
		index.Songs = prior
		return err
	}
	return nil
}

func (c *Catalog) HasVideo(dir, videoID string) bool {
	if videoID == "" {
		return false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, record := range c.index(dir).Songs {
		if record.VideoID == videoID && record.DeletedAt == nil {
			info, err := root.Lstat(record.File)
			if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				return true
			}
		}
	}
	return false
}

func (c *Catalog) song(dir, id string) (catalogSong, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	record, ok := c.index(dir).Songs[id]
	if !ok || record.DeletedAt != nil {
		return catalogSong{}, os.ErrNotExist
	}
	storage, err := os.OpenRoot(dir)
	if err != nil {
		return catalogSong{}, err
	}
	defer storage.Close()
	info, err := storage.Lstat(record.File)
	record.FileMissing = err != nil || !info.Mode().IsRegular() || info.Size() == 0
	return record, nil
}

func (c *Catalog) SetLiked(dir, id string, liked bool) (Song, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.index(dir)
	record, ok := index.Songs[id]
	if !ok || record.DeletedAt != nil {
		return Song{}, os.ErrNotExist
	}
	prior := record
	record.Liked = liked
	index.Songs[id] = record
	if err := c.save(); err != nil {
		index.Songs[id] = prior
		return Song{}, err
	}
	info, err := os.Lstat(filepath.Join(dir, record.File))
	return record.view(err != nil || !info.Mode().IsRegular() || info.Size() == 0), nil
}

func readLocalSongTags(root *os.Root, record *catalogSong) {
	file, err := root.Open(record.File)
	if err != nil {
		return
	}
	defer file.Close()
	// Limit import metadata work and the size of an in-memory tag.
	metadata, err := readID3Tags(file, record.Bytes, 8<<20)
	if err != nil {
		return
	}
	if title := strings.TrimSpace(metadata.Title()); title != "" {
		record.Title = title
	}
	record.Artist = strings.TrimSpace(metadata.Artist())
	if parsed, err := ParseYouTubeURL(strings.TrimSpace(metadata.Comment())); err == nil && parsed.VideoID != "" {
		record.VideoID = parsed.VideoID
		record.SourceURL = parsed.VideoURL()
	}
}
