package internal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLogManagerRetentionAndDirectoryChange(t *testing.T) {
	dir := t.TempDir()
	old := "ytu-2000-01-01.log"
	for _, name := range []string{old, "other.log", "ytu-invalid.log"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "htu"), 0o700); err != nil {
		t.Fatal(err)
	}
	manager, err := NewLogManager(dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	if _, err := os.Stat(filepath.Join(dir, old)); !os.IsNotExist(err) {
		t.Fatalf("old log not purged: %v", err)
	}
	for _, name := range []string{"other.log", "ytu-invalid.log", "htu"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("unrelated entry removed: %v", err)
		}
	}
	manager.rl.currentDate = "2000-01-02"
	if n, err := manager.Write([]byte("before\n")); n != 7 || err != nil {
		t.Fatalf("log after day change: n=%d, err=%v", n, err)
	}
	if err := manager.SetDir(filepath.Join(dir, "other.log"), 1); err == nil || manager.Dir() != dir || manager.RetentionDays() != 3 {
		t.Fatalf("invalid directory changed logger: %v", err)
	}
	dir2 := t.TempDir()
	if err := manager.SetDir(dir2, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Write([]byte("after\n")); err != nil {
		t.Fatal(err)
	}
	name := "ytu-" + time.Now().Format("2006-01-02") + ".log"
	for location, want := range map[string]string{dir: "before\n", dir2: "after\n"} {
		got, err := os.ReadFile(filepath.Join(location, name))
		if err != nil || string(got) != want {
			t.Fatalf("log in %s was %q, err=%v", location, got, err)
		}
	}
}

func TestRotatingLoggerReportsUnwritableDailyPath(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "ytu-"+time.Now().Format("2006-01-02")+".log")
	if err := os.Mkdir(name, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := NewLogManager(dir, 1); err == nil {
		t.Fatal("accepted directory as daily log")
	}
	logger := &rotatingLogger{dir: dir, retentionDays: 1}
	if _, err := logger.Write([]byte("entry")); err == nil {
		t.Fatal("did not report rotation failure")
	}
	if err := logger.Close(); err != nil {
		t.Fatal(err)
	}
	logger.dir = filepath.Join(dir, "missing")
	logger.purgeOld()
	if _, err := NewLogManager(strings.Repeat("x", 256), 1); err == nil {
		t.Fatal("accepted excessively long directory name")
	}
}
