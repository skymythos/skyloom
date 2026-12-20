package safefs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) (string, *Root) {
	t.Helper()
	directory := t.TempDir()
	root, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	return directory, root
}
func put(t *testing.T, root *Root, name, body string) {
	t.Helper()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString(body); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
}
func body(t *testing.T, root *Root, name string) string {
	t.Helper()
	data, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRootBusinessOperations(t *testing.T) {
	_, root := fixture(t)
	if err := root.Mkdir("a", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("b", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.Pin("a/file", "b/file"); err != nil {
		t.Fatal(err)
	}
	put(t, root, "a/file", "initial")
	if got := body(t, root, "a/file"); got != "initial" {
		t.Fatal(got)
	}
	if err := root.RenameNoReplace("a/file", "b/file"); err != nil {
		t.Fatal(err)
	}
	put(t, root, "a/file", "replacement")
	if err := root.RenameNoReplace("a/file", "b/file"); !errors.Is(err, fs.ErrExist) {
		t.Fatal(err)
	}
	if err := root.Rename("a/file", "b/file"); err != nil {
		t.Fatal(err)
	}
	if got := body(t, root, "b/file"); got != "replacement" {
		t.Fatal(got)
	}
	entries, err := root.ReadDir("b")
	if err != nil || len(entries) != 1 || entries[0].Name() != "file" {
		t.Fatal(entries, err)
	}
	info, err := root.Lstat(".")
	if err != nil || !info.IsDir() {
		t.Fatal(info, err)
	}
	if err := root.Remove("b"); err == nil {
		t.Fatal("recursive directory deletion")
	}
	if err := root.Remove("b/file"); err != nil {
		t.Fatal(err)
	}
	if err := root.Remove("b"); err != nil {
		t.Fatal(err)
	}
}

func TestPublishFileNoReplacePreservesExistingDestination(t *testing.T) {
	_, root := fixture(t)
	put(t, root, "temporary", "new file")
	put(t, root, "occupied", "existing file")
	before, err := root.Stat("temporary")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.PublishFileNoReplace("temporary", "occupied", before); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("existing destination: %v", err)
	}
	if got := body(t, root, "occupied"); got != "existing file" {
		t.Fatalf("existing destination changed: %q", got)
	}
	if err := root.PublishFileNoReplace("temporary", "published", before); err != nil {
		t.Fatal(err)
	}
	after, err := root.Stat("published")
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("published object differs from temporary file: %v", err)
	}
	if got := body(t, root, "published"); got != "new file" {
		t.Fatalf("published contents: %q", got)
	}
}

func TestRootRejectsManagedPathsAndSymlinks(t *testing.T) {
	directory, root := fixture(t)
	if err := os.Mkdir(filepath.Join(directory, ".fusion"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, ".fusion", "secret"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".fusion", filepath.Join(directory, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".fusion/secret", filepath.Join(directory, "leaf")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".fusion/secret", ".git/config", "alias/secret", "leaf", "../outside", "a\\x"} {
		if _, err := root.Open(name); err == nil {
			t.Fatalf("opened %q", name)
		}
		if err := root.Pin(name); err == nil && (name == "alias/secret" || !ValidPath(name)) {
			t.Fatalf("pinned %q", name)
		}
	}
	if err := root.Remove("leaf"); err == nil {
		t.Fatal("accepted symlink leaf")
	}
	if _, err := root.ReadDir("alias"); err == nil {
		t.Fatal("listed managed alias")
	}
	if err := root.Mkdir("alias/new", 0700); err == nil {
		t.Fatal("created inside alias")
	}
	if err := root.Rename("alias/secret", "stolen"); err == nil {
		t.Fatal("renamed managed data")
	}
	if !ValidPath("ordinary/.hidden") || ValidPath("a/../b") || ValidPath("") {
		t.Fatal("invalid path policy")
	}
}

// Pin 后替换父目录是确定性 barrier；所有后续动作必须仍指向旧业务目录。
func TestPinnedParentsNeverFollowConcurrentReplacement(t *testing.T) {
	for _, outside := range []bool{false, true} {
		t.Run(map[bool]string{false: "managed", true: "outside"}[outside], func(t *testing.T) {
			directory, root := fixture(t)
			for _, name := range []string{"from", "to", ".fusion"} {
				if err := os.Mkdir(filepath.Join(directory, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			put(t, root, "from/item", "business")
			target := filepath.Join(directory, ".fusion")
			if outside {
				target = t.TempDir()
			}
			if err := os.WriteFile(filepath.Join(target, "item"), []byte("secret"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := root.Pin("from/item", "to/item"); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"from", "to"} {
				if err := os.Rename(filepath.Join(directory, name), filepath.Join(directory, name+"-old")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(directory, name)); err != nil {
					t.Fatal(err)
				}
			}
			if got := body(t, root, "from/item"); got != "business" {
				t.Fatal(got)
			}
			if err := root.RenameNoReplace("from/item", "to/item"); err != nil {
				t.Fatal(err)
			}
			if err := root.Remove("to/item"); err != nil {
				t.Fatal(err)
			}
			put(t, root, "from/new", "saved")
			secret, err := os.ReadFile(filepath.Join(target, "item"))
			if err != nil || string(secret) != "secret" {
				t.Fatal(string(secret), err)
			}
			if _, err := os.Stat(filepath.Join(target, "new")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		})
	}
}

func TestScopeRootStaysBoundAndWalkSkipsLinks(t *testing.T) {
	directory, root := fixture(t)
	if err := root.Mkdir("scope", 0700); err != nil {
		t.Fatal(err)
	}
	put(t, root, "scope/file", "value")
	raw, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	scoped, err := ScopeRoot(raw, "scope")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scoped.Close() }()
	copy, err := OpenRoot(scoped)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = copy.Close() }()
	file, err := copy.Open("file")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(file)
	if err != nil || string(content) != "value" {
		t.Fatal(string(content), err)
	}
	names := []string{}
	if err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		names = append(names, name)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(names) != 3 {
		t.Fatal(names)
	}
	if _, err := Open(filepath.Join(directory, "missing")); err == nil {
		t.Fatal("opened missing root")
	}
	if _, err := ScopeRoot(raw, "missing"); err == nil {
		t.Fatal("opened missing scope")
	}
	if _, err := root.Open("missing/file"); err == nil {
		t.Fatal("opened missing parent")
	}
	if err := root.Remove("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := root.Pin(""); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Stat("scope"); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRejectsSymlinkAncestors(t *testing.T) {
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "original", "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("original", filepath.Join(directory, "alias")); err != nil {
		t.Fatal(err)
	}
	if root, err := Open(filepath.Join(directory, "alias", "nested")); err == nil {
		_ = root.Close()
		t.Fatal("root followed symlink ancestor")
	}
	if _, err := Open("relative"); err == nil {
		t.Fatal("accepted relative authority root")
	}
	if _, err := Open(filepath.Join(directory, ".fusion")); err == nil {
		t.Fatal("accepted managed authority root")
	}
	raw, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenRoot(raw); err == nil {
		t.Fatal("accepted closed root")
	}
}

func TestMetadataRootAllowsGitReadsAndRejectsEveryWrite(t *testing.T) {
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := OpenReadOnlyMetadata(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if got := body(t, root, ".git/HEAD"); got != "ref: refs/heads/main\n" {
		t.Fatal(got)
	}
	for _, action := range []func() error{
		func() error {
			file, err := root.OpenFile(".git/HEAD", os.O_TRUNC|os.O_WRONLY, 0600)
			if file != nil {
				_ = file.Close()
			}
			return err
		},
		func() error { return root.Mkdir("new", 0700) }, func() error { return root.Remove(".git/HEAD") },
		func() error { return root.Rename(".git/HEAD", "other") }, func() error { return root.RenameNoReplace(".git/HEAD", "other") },
	} {
		if err := action(); !errors.Is(err, fs.ErrPermission) {
			t.Fatal(err)
		}
	}
	if _, err := root.Open(".fusion/secret"); err == nil {
		t.Fatal("metadata root read managed data")
	}
	git, err := OpenReadOnlyMetadata(filepath.Join(directory, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = git.Close() }()
	if got := body(t, git, "HEAD"); got == "" {
		t.Fatal("missing HEAD")
	}
}

func TestChildOpenRootPreservesBoundaryAndReadOnlyPolicy(t *testing.T) {
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("child", filepath.Join(directory, "alias")); err != nil {
		t.Fatal(err)
	}
	root, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if child, err := root.OpenRoot("alias"); err == nil {
		_ = child.Close()
		t.Fatal("child followed symlink")
	}
	child, err := root.OpenRoot("child")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Close() }()
	if err := child.Mkdir("created", 0o700); err != nil {
		t.Fatal(err)
	}
	metadata, err := OpenReadOnlyMetadata(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = metadata.Close() }()
	readonly, err := metadata.OpenRoot("child")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = readonly.Close() }()
	if err := readonly.Mkdir("forbidden", 0o700); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("child lost read-only policy: %v", err)
	}
}

func TestMkdirAllCreatesOnlyInsidePinnedBusinessParents(t *testing.T) {
	directory, root := fixture(t)
	if err := root.MkdirAll("one/two/three", 0700); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(filepath.Join(directory, "absolute", "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll("relative", 0700); err == nil {
		t.Fatal("accepted relative authority root")
	}
	if err := MkdirAll("/", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.MkdirAll(".", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".fusion/new", ".git/new", "../escape"} {
		if err := root.MkdirAll(name, 0700); err == nil {
			t.Fatalf("created %s", name)
		}
	}
	if err := os.Symlink("one", filepath.Join(directory, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(filepath.Join(directory, "alias", "managed"), 0700); err == nil {
		t.Fatal("followed alias during mkdir")
	}
	if _, err := os.Stat(filepath.Join(directory, "one", "managed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	metadata, err := OpenReadOnlyMetadata(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = metadata.Close() }()
	if err := metadata.MkdirAll("denied/nested", 0700); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
}
