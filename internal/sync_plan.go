package internal

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type SyncVersion struct {
	File    string  `json:"file"`
	ID      string  `json:"id,omitempty"`
	VideoID string  `json:"videoId,omitempty"`
	Title   string  `json:"title"`
	Artist  string  `json:"artist,omitempty"`
	Seconds float64 `json:"seconds,omitempty"`
	Type    string  `json:"type"`
	Quality string  `json:"quality,omitempty"`
	Kbps    int     `json:"kbps,omitempty"`
	Bytes   int64   `json:"bytes"`
	Digest  string  `json:"digest,omitempty"`
	Stamp   string  `json:"stamp,omitempty"`
	// Known holds the files this song had in earlier syncs. A target that still
	// has one of them has an older version of the same track.
	Known []SyncVersion `json:"-"`
}

type SyncOptions struct {
	Mode   string            `json:"mode"`
	Policy string            `json:"policy"`
	Delete bool              `json:"delete"`
	Manual map[string]string `json:"manual,omitempty"`
	// SafeNames removes characters a USB file system rejects from names on the right.
	SafeNames bool `json:"-"`
}

type SyncPlanItem struct {
	Key     string       `json:"key"`
	Left    *SyncVersion `json:"left,omitempty"`
	Right   *SyncVersion `json:"right,omitempty"`
	Kind    string       `json:"kind"`
	Action  string       `json:"action"`
	Allowed []string     `json:"allowed,omitempty"`
	// Where the action writes on each side.
	LeftTo  string `json:"leftTo,omitempty"`
	RightTo string `json:"rightTo,omitempty"`
}

func syncName(value string) string {
	// Compare Vietnamese strings with or without accents and handle decomposed input.
	const vowels = "aàáạảãâầấậẩẫăằắặẳẵ|eèéẹẻẽêềếệểễ|iìíịỉĩ|oòóọỏõôồốộổỗơờớợởỡ|uùúụủũưừứựửữ|yỳýỵỷỹ|dđ"
	groups := strings.Split(vowels, "|")
	value = strings.Map(func(c rune) rune {
		c = unicode.ToLower(c)
		if unicode.IsMark(c) {
			return -1
		}
		for _, group := range groups {
			if strings.ContainsRune(group, c) {
				return rune(group[0])
			}
		}
		return c
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

// replacedBy reports whether ytu replaced the file in old with version.
func replacedBy(old, version SyncVersion) bool {
	return !syncSame(old, version) &&
		slices.ContainsFunc(version.Known, func(known SyncVersion) bool { return syncSame(known, old) })
}

func syncMatch(left, right SyncVersion) bool {
	sameBytes := left.Digest != "" && right.Digest != "" && syncSame(left, right)
	if sameBytes || replacedBy(right, left) {
		return true
	}
	if left.VideoID != "" && right.VideoID != "" {
		return left.VideoID == right.VideoID
	}
	if sameUnhashedFile(left, right) {
		return true
	}
	diff := left.Seconds - right.Seconds
	return left.Seconds > 0 && right.Seconds > 0 && diff >= -2 && diff <= 2 &&
		syncName(left.Title) == syncName(right.Title) && syncName(left.Artist) == syncName(right.Artist)
}

func syncSame(left, right SyncVersion) bool {
	if left.Digest != "" && right.Digest != "" {
		return left.Digest == right.Digest && left.Bytes == right.Bytes
	}
	return sameUnhashedFile(left, right)
}

// Browsers do not hash large USB files, so those match on name and exact size.
func sameUnhashedFile(left, right SyncVersion) bool {
	return (left.Digest == "" || right.Digest == "") && left.Bytes > 0 && left.Bytes == right.Bytes &&
		copiedName(left.File) == copiedName(right.File)
}

var copyNumber = regexp.MustCompile(`( \((\d+|[0-9a-f]{8}|(MP3|M4A|AAC|OGA|OGG|OPUS|FLAC|WAV|WEBM|MP4)( [^() ]+)?)\))+(\.[^.]*)$`)

// copiedName undoes what ytu does to a name: " (2)" for a copy, the suffix of a
// replacement, the version that syncVersionName adds, and removed characters.
func copiedName(file string) string {
	return syncName(copyNumber.ReplaceAllString(usbSafeName(path.Base(file)), "$5"))
}

// folderKey ignores case, accents and characters USB drives reject, so one
// folder with two spellings never looks like two places.
func folderKey(folder string) string {
	if folder == "" {
		return ""
	}
	parts := strings.Split(folder, "/")
	for i, part := range parts {
		parts[i] = syncName(usbSafeName(part))
	}
	return strings.Join(parts, "/")
}

func sameFolder(left, right SyncVersion) bool {
	return folderKey(musicFolder(left.File)) == folderKey(musicFolder(right.File))
}

// syncFolder picks the folder both sides should use. The server wins unless the
// target is being copied in. A track at the top level is not sorted and never wins.
func syncFolder(left, right SyncVersion, mode string) string {
	leftFolder, rightFolder := musicFolder(left.File), musicFolder(right.File)
	if leftFolder == "" || rightFolder != "" && mode == "fromTarget" {
		return rightFolder
	}
	return leftFolder
}

func syncAllowed(kind string) []string {
	switch kind {
	case "L":
		return []string{"toRight", "deleteLeft", "skip"}
	case "R":
		return []string{"toLeft", "deleteRight", "skip"}
	case "diff":
		return []string{"toRight", "toLeft", "both", "skip"}
	case "moved":
		return []string{"moveRight", "moveLeft", "skip"}
	default:
		return nil
	}
}

func syncQuality(version *SyncVersion) int {
	if version.Kbps > 0 {
		return version.Kbps
	}
	if version.Seconds > 0 && version.Bytes > 0 {
		return int(float64(version.Bytes) * 8 / version.Seconds / 1000)
	}
	return 0
}

func syncAction(item SyncPlanItem, options SyncOptions) string {
	switch item.Kind {
	case "L":
		switch {
		case options.Mode != "fromTarget":
			return "toRight"
		case options.Delete:
			return "deleteLeft"
		}
	case "R":
		switch {
		case options.Mode != "toTarget":
			return "toLeft"
		case options.Delete:
			return "deleteRight"
		}
	case "moved":
		folder := syncFolder(*item.Left, *item.Right, options.Mode)
		if folderKey(folder) == folderKey(musicFolder(item.Left.File)) {
			if options.Mode != "fromTarget" {
				return "moveRight"
			}
		} else if options.Mode != "toTarget" {
			return "moveLeft"
		}
	case "diff":
		action := "toRight"
		switch options.Policy {
		case "both":
			switch options.Mode {
			case "toTarget":
				return "keepOnRight"
			case "fromTarget":
				return "keepOnLeft"
			default:
				return "both"
			}
		case "target":
			action = "toLeft"
		case "quality":
			if syncQuality(item.Right) > syncQuality(item.Left) && !replacedBy(*item.Right, *item.Left) {
				action = "toLeft"
			}
		}
		if options.Mode == "toTarget" && action == "toLeft" || options.Mode == "fromTarget" && action == "toRight" {
			return "skip"
		}
		return action
	}
	return "skip"
}

func validSyncOptions(options SyncOptions) bool {
	return slices.Contains([]string{"merge", "toTarget", "fromTarget"}, options.Mode) &&
		slices.Contains([]string{"quality", "local", "target", "both"}, options.Policy)
}

func BuildSyncPlan(left, right []SyncVersion, options SyncOptions) []SyncPlanItem {
	items := make([]SyncPlanItem, 0, len(left)+len(right))
	leftPlaces, rightPlaces := newSyncPlaces(left, false), newSyncPlaces(right, options.SafeNames)
	sameDigest := func(one, two SyncVersion) bool {
		return one.Digest != "" && two.Digest != "" && syncSame(one, two)
	}
	// An extra copy stays where it is when the other side has the track, or when
	// another copy is sent. A sorted copy goes first. Only digests decide here:
	// the names of two large files may only look alike.
	present := func(version SyncVersion, others []SyncVersion) bool {
		return slices.ContainsFunc(others, func(other SyncVersion) bool { return sameDigest(version, other) })
	}
	repeated := func(side, others []SyncVersion, match func(int) int, replaced func(int, int) bool, i int) bool {
		if present(side[i], others) {
			return true
		}
		sorted := musicFolder(side[i].File) != ""
		for k := range side {
			if k == i || !sameDigest(side[i], side[k]) {
				continue
			}
			if at := match(k); at >= 0 {
				if replaced(k, at) {
					continue // This copy is the only one left of that version.
				}
				return true
			}
			if other := musicFolder(side[k].File) != ""; other && !sorted || other == sorted && k < i {
				return true
			}
		}
		return false
	}
	add := func(left, right *SyncVersion, repeats bool) {
		item := SyncPlanItem{Left: left, Right: right, Kind: "diff"}
		leftFile, rightFile := "", ""
		switch {
		case left == nil:
			item.Kind = "R"
		case right == nil:
			item.Kind = "L"
		case syncSame(*left, *right):
			item.Kind = "same"
			if !sameFolder(*left, *right) {
				item.Kind = "moved"
			}
		}
		if left != nil {
			leftFile = left.File
		}
		if right != nil {
			rightFile = right.File
		}
		item.Key = fmt.Sprintf("%d:%s%s", len(leftFile), leftFile, rightFile)
		if right != nil && right.ID != "" {
			item.Key += ":" + right.ID // Drive allows two files with one name.
		}
		item.Allowed = syncAllowed(item.Kind)
		item.Action = syncAction(item, options)
		if repeats && (item.Action == "toRight" || item.Action == "toLeft") {
			item.Action = "skip"
		}
		if manual := options.Manual[item.Key]; slices.Contains(item.Allowed, manual) {
			item.Action = manual
		}
		item.place(leftPlaces, rightPlaces, options.Mode)
		items = append(items, item)
	}

	// Reserve exact matches first so keeping two versions does not continually
	// pair identical versions with their lower-quality siblings on repeat runs.
	// The exact name comes before one that may be a numbered copy.
	matches, partners := make([]int, len(left)), make([]int, len(right))
	for i := range matches {
		matches[i] = -1
	}
	for j := range partners {
		partners[j] = -1
	}
	sameName := func(one, two SyncVersion) bool {
		return syncName(usbSafeName(path.Base(one.File))) == syncName(usbSafeName(path.Base(two.File)))
	}
	for pass := range 5 {
		for i := range left {
			if matches[i] >= 0 {
				continue
			}
			for j := range right {
				if partners[j] >= 0 || pass < 4 && !syncSame(left[i], right[j]) || !syncMatch(left[i], right[j]) ||
					pass < 2 && !sameFolder(left[i], right[j]) || pass%2 == 0 && pass < 4 && !sameName(left[i], right[j]) ||
					pass == 4 && (present(left[i], right) || present(right[j], left)) {
					continue
				}
				matches[i], partners[j] = j, i
				break
			}
		}
	}
	// A USB drive gives no length to compare. One path is one song when the user
	// asked to keep the target's version: only the library file is replaced then.
	if options.Policy == "target" && options.Mode != "toTarget" {
		for i := range left {
			for j := range right {
				if matches[i] < 0 && partners[j] < 0 && left[i].File == right[j].File &&
					(left[i].Seconds <= 0 || right[j].Seconds <= 0) && (left[i].VideoID == "" || right[j].VideoID == "") &&
					!present(left[i], right) && !present(right[j], left) {
					matches[i], partners[j] = j, i
				}
			}
		}
	}
	replaced := func(action string) func(i, j int) bool {
		return func(i, j int) bool {
			return !syncSame(left[i], right[j]) && syncAction(SyncPlanItem{Left: &left[i], Right: &right[j], Kind: "diff"}, options) == action
		}
	}
	replacedLeft, replacedRight := replaced("toLeft"), replaced("toRight")
	for i := range left {
		if matches[i] >= 0 {
			add(&left[i], &right[matches[i]], false)
		} else {
			add(&left[i], nil, repeated(left, right, func(k int) int { return matches[k] }, replacedLeft, i))
		}
	}
	for j := range right {
		if partners[j] < 0 {
			// A spare copy of a version that the library replaced is not wanted back.
			outdated := slices.ContainsFunc(left, func(version SyncVersion) bool { return replacedBy(right[j], version) })
			add(nil, &right[j], outdated || repeated(right, left, func(k int) int { return partners[k] },
				func(k, at int) bool { return replacedRight(at, k) }, j))
		}
	}
	return items
}

// syncPlaces chooses file names on one side without reusing an occupied one.
type syncPlaces struct {
	used    map[string]bool
	folders map[string]string
	safe    bool
}

// occupied also notices a name that differs only in Unicode form. Some drives
// treat both forms as one file.
func (p syncPlaces) occupied(file string) bool {
	folded := syncName(file)
	return p.used[strings.ToLower(file)] || p.used["marked:"+folded] ||
		strings.ContainsFunc(file, unicode.IsMark) && p.used["folded:"+folded]
}

func (p syncPlaces) occupy(file string) {
	p.used[strings.ToLower(file)] = true
	p.used["folded:"+syncName(file)] = true
	if strings.ContainsFunc(file, unicode.IsMark) {
		p.used["marked:"+syncName(file)] = true
	}
}

func newSyncPlaces(files []SyncVersion, safe bool) syncPlaces {
	places := syncPlaces{make(map[string]bool), make(map[string]string), safe}
	for _, file := range files {
		places.occupy(file.File)
		for folder := musicFolder(file.File); folder != ""; folder = musicFolder(folder) {
			if key := folderKey(folder); places.folders[key] == "" {
				places.folders[key] = folder
			}
		}
	}
	return places
}

// folder reuses each level that already exists in another spelling.
func (p syncPlaces) folder(wanted string) string {
	result := ""
	if wanted == "" {
		return result
	}
	for _, part := range strings.Split(wanted, "/") {
		if p.safe {
			part = usbSafeName(part)
		}
		result = path.Join(result, part)
		key := folderKey(result)
		if p.folders[key] == "" {
			p.folders[key] = result
		}
		result = p.folders[key]
	}
	return result
}

// take returns the path for name in folder. current is the file being replaced
// or moved, which may keep its own path.
func (p syncPlaces) take(folder, name, current string) string {
	name = path.Base(name)
	if current != "" && folderKey(musicFolder(current)) == folderKey(folder) {
		folder = musicFolder(current)
	} else {
		folder = p.folder(folder)
	}
	if path.Join(folder, name) == current {
		return current
	}
	if p.safe {
		name = usbSafeName(name)
	}
	ext := path.Ext(name)
	result := path.Join(folder, name)
	for n := 2; p.occupied(result); n++ {
		result = path.Join(folder, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext))
	}
	p.occupy(result)
	return result
}

func (item *SyncPlanItem) place(leftPlaces, rightPlaces syncPlaces, mode string) {
	left, right := item.Left, item.Right
	folder := ""
	if left != nil && right != nil {
		folder = syncFolder(*left, *right, mode)
	}
	switch item.Action {
	case "toRight":
		if right == nil {
			item.RightTo = rightPlaces.take(musicFolder(left.File), left.File, "")
		} else if left.Type == right.Type {
			item.RightTo = rightPlaces.take(folder, right.File, right.File)
		} else {
			item.RightTo = rightPlaces.take(folder, left.File, right.File)
		}
	case "toLeft":
		if left == nil {
			item.LeftTo = leftPlaces.take(musicFolder(right.File), right.File, "")
		} else if left.Type == right.Type {
			item.LeftTo = leftPlaces.take(folder, left.File, left.File)
		} else {
			item.LeftTo = leftPlaces.take(folder, right.File, left.File)
		}
	case "both", "keepOnRight", "keepOnLeft":
		if item.Action != "keepOnLeft" {
			item.RightTo = rightPlaces.take(folder, syncVersionName(*left), "")
		}
		if item.Action != "keepOnRight" {
			item.LeftTo = leftPlaces.take(folder, syncVersionName(*right), "")
		}
	case "moveRight":
		item.RightTo = rightPlaces.take(musicFolder(left.File), right.File, right.File)
	case "moveLeft":
		item.LeftTo = leftPlaces.take(musicFolder(right.File), left.File, left.File)
	}
}

func usbSafeName(file string) string {
	file = strings.Map(func(c rune) rune {
		if unicode.In(c, unicode.Cc, unicode.Cf) || strings.ContainsRune(`\/:*?"<>|`, c) {
			return -1
		}
		return c
	}, file)
	file = strings.Trim(file, ". ")
	if file == "" {
		return "audio"
	}
	return file
}

func syncVersionName(version SyncVersion) string {
	ext := path.Ext(version.File)
	base := strings.TrimSuffix(path.Base(version.File), ext)
	quality := strings.ToUpper(version.Type)
	if kbps := syncQuality(&version); kbps > 0 {
		quality += fmt.Sprintf(" %d", kbps)
	} else if version.Quality != "" {
		quality += " " + version.Quality
	}
	return usbSafeName(base + " (" + quality + ")" + ext)
}
