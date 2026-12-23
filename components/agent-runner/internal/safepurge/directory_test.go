package safepurge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenDirectoryRejectsParentReplacementBeforeOpen(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	for _, root := range []string{base, outside} {
		if err := os.MkdirAll(filepath.Join(root, "parent", "target"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "parent", "target", "keep"), []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	directory, err := openDirectory(root, "parent", func(name string) {
		if name != "parent" {
			return
		}
		if e := os.Rename(filepath.Join(base, "parent"), filepath.Join(base, "original")); e != nil {
			t.Fatal(e)
		}
		if e := os.Symlink(filepath.Join(outside, "parent"), filepath.Join(base, "parent")); e != nil {
			t.Fatal(e)
		}
	})
	if err == nil {
		_ = directory.Close()
		t.Fatal("replacement accepted")
	}
	if _, err = os.Stat(filepath.Join(outside, "parent", "target", "keep")); err != nil {
		t.Fatalf("outside touched %v", err)
	}
}

func TestRemoveDirectoryRejectsLeafReplacedAfterAuthorityCheck(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "target")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, filepath.Join(base, "old-target")); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(path, "other-project-private"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = RemoveDirectory(root, "target", func(info os.FileInfo) bool { return os.SameFile(identity, info) }); err == nil {
		t.Fatal("replacement accepted")
	}
	if _, err = os.Stat(filepath.Join(path, "other-project-private")); err != nil {
		t.Fatalf("replacement data touched %v", err)
	}
}

func TestPinnedDirectoryRemovalAndListingPreserveOutsideSymlink(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "target", "nested")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "file"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "target", "external")); err != nil {
		t.Fatal(err)
	}
	root, err := Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	entries, err := ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %v %v", entries, err)
	}
	if err = RemoveDirectory(root, "target", nil); err != nil {
		t.Fatal(err)
	}
	if err = RemoveDirectory(root, "target", nil); err != nil {
		t.Fatalf("replay %v", err)
	}
	if _, err = os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatalf("outside deleted %v", err)
	}
	if _, err = os.Stat(filepath.Join(base, "target")); !os.IsNotExist(err) {
		t.Fatalf("target retained %v", err)
	}
	if err = Sync(root); err != nil {
		t.Fatal(err)
	}
}
func TestPinnedDirectoryRejectsInvalidMissingAndNonDirectoryInputs(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "file"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for _, path := range []string{"/absolute", "..", "../escape", "missing", "file"} {
		child, e := OpenDirectory(root, path)
		if e == nil {
			_ = child.Close()
			t.Fatalf("accepted %s", path)
		}
	}
	if child, e := OpenDirectory(root, "."); e != nil {
		t.Fatal(e)
	} else {
		_ = child.Close()
	}
	if child, e := Open("relative"); e == nil {
		_ = child.Close()
		t.Fatal("relative absolute root accepted")
	}
	if err = RemoveDirectory(root, "file", nil); err == nil {
		t.Fatal("file treated as directory")
	}
	if _, err = os.Stat(filepath.Join(base, "file")); err != nil {
		t.Fatal("non-directory touched")
	}
	closed, err := Open(base)
	if err != nil {
		t.Fatal(err)
	}
	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenDirectory(closed, "."); err == nil {
		t.Fatal("closed root opened")
	}
	if err = Sync(closed); err == nil {
		t.Fatal("closed root synced")
	}
	if _, err = ReadDir(closed); err == nil {
		t.Fatal("closed root listed")
	}
	if err = RemoveDirectory(closed, "file", nil); err == nil {
		t.Fatal("closed root removed")
	}
	if err = clearDirectory(closed); err == nil {
		t.Fatal("closed root cleared")
	}
}
func TestPinnedDirectoryRejectsObjectReplacementWithoutSymlink(t *testing.T) {
	base := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "parent"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	child, err := openDirectory(root, "parent", func(string) {
		if e := os.Rename(filepath.Join(base, "parent"), filepath.Join(base, "old")); e != nil {
			t.Fatal(e)
		}
		if e := os.Mkdir(filepath.Join(base, "parent"), 0700); e != nil {
			t.Fatal(e)
		}
	})
	if err == nil {
		_ = child.Close()
		t.Fatal("replacement directory accepted")
	}
}
func TestPinnedDirectoryValidationPropagatesLostHandles(t *testing.T) {
	base := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	parent, err := Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = parent.Close() }()
	before, err := parent.Lstat("child")
	if err != nil {
		t.Fatal(err)
	}
	child, err := OpenDirectory(parent, "child")
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Close(); err != nil {
		t.Fatal(err)
	}
	if err = validateOpenedDirectory(parent, child, "child", before); err == nil {
		t.Fatal("closed child validated")
	}
	live, err := OpenDirectory(parent, "child")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = live.Close() }()
	if err = parent.Close(); err != nil {
		t.Fatal(err)
	}
	if err = validateOpenedDirectory(parent, live, "child", before); err == nil {
		t.Fatal("closed parent validated")
	}
}
