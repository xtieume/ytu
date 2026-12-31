package internal

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Folders that belong to the operating system or the NAS, not to the user.
// static/usb.js keeps the same list for USB drives.
var systemFolders = []string{
	"@eadir", "#recycle", "#snapshot", "@recycle", "$recycle.bin", "recycler", "system volume information", "lost+found",
}

func hiddenFolder(name string) bool {
	return strings.HasPrefix(name, ".") || slices.Contains(systemFolders, strings.ToLower(name))
}

// validMusicPath accepts a slash-separated path below the music folder.
func validMusicPath(name string) bool {
	if name == "" || len(name) > 1024 || !filepath.IsLocal(name) || path.Clean(name) != name {
		return false
	}
	parts := strings.Split(name, "/")
	for i, part := range parts {
		if len(part) > 255 || strings.HasPrefix(part, ".") || i < len(parts)-1 && hiddenFolder(part) {
			return false
		}
	}
	return true
}

func musicFolder(file string) string {
	if folder := path.Dir(file); folder != "." {
		return folder
	}
	return ""
}

type musicFile struct {
	name  string
	entry fs.DirEntry
}

// musicFiles lists regular files at every depth. Linked folders are not followed.
// partial reports a subfolder that could not be read, whose files are missing from the list.
func musicFiles(root *os.Root) (files []musicFile, partial, err error) {
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		switch {
		case name == ".":
			return walkErr
		case walkErr != nil:
			partial = walkErr
			if entry.IsDir() {
				return fs.SkipDir
			}
		case entry.IsDir():
			if hiddenFolder(entry.Name()) {
				return fs.SkipDir
			}
		case entry.Type().IsRegular():
			files = append(files, musicFile{name, entry})
		}
		return nil
	})
	return files, partial, err
}

// makeMusicFolder creates each level and refuses to go through a link.
func makeMusicFolder(root *os.Root, folder string) error {
	if folder == "" || folder == "." {
		return nil
	}
	created := ""
	for _, part := range strings.Split(filepath.ToSlash(folder), "/") {
		created = path.Join(created, part)
		if err := root.Mkdir(created, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := root.Lstat(created)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return os.ErrPermission
		}
	}
	return nil
}

// relativeMusicPath returns the slash path of filename below dir, or "" when it is outside.
func relativeMusicPath(dir, filename string) string {
	root, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	filename, err = filepath.Abs(filename)
	if err != nil {
		return ""
	}
	name, err := filepath.Rel(root, filename)
	if err != nil || !filepath.IsLocal(name) {
		return ""
	}
	return filepath.ToSlash(name)
}
