package development

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDevelopmentEditorPreparesThreadRoots(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	editor, err := openDevelopmentEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDevelopmentEditor(editor)
	for _, name := range []string{filepath.Join(root, "threads"), filepath.Join(root, ".fusion", "thread-workspaces")} {
		if info, statErr := os.Stat(name); statErr != nil || !info.IsDir() {
			t.Fatalf("thread protection root missing: %v", statErr)
		}
	}
}

func TestDevelopmentEditorRejectsUnsafeThreadStorage(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(t.TempDir(), filepath.Join(root, "threads")); err != nil {
		t.Fatal(err)
	}
	if editor, err := openDevelopmentEditor(t.Context(), root, 7); err == nil || editor != nil {
		t.Fatal("unsafe thread storage accepted")
	}
	if _, _, err = prepareDevelopmentThreadRoots(root + "/."); err == nil {
		t.Fatal("noncanonical root accepted")
	}
}

func TestPrepareDevelopmentThreadRootsPreservesExistingData(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	threads, archive, err := prepareDevelopmentThreadRoots(root)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(archive, "existing")
	if err = os.WriteFile(marker, []byte("preserved"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = prepareDevelopmentThreadRoots(root); err != nil {
		t.Fatal(err)
	}
	if data, readErr := os.ReadFile(marker); readErr != nil || string(data) != "preserved" {
		t.Fatalf("existing archive changed: %q %v", data, readErr)
	}
	if threads != filepath.Join(root, "threads") || archive != filepath.Join(root, ".fusion", "thread-workspaces") {
		t.Fatal("unexpected storage roots")
	}
}

func TestPrepareDevelopmentThreadRootsRejectsSymlinkOrFile(t *testing.T) {
	for _, name := range []string{"threads", ".fusion", ".fusion/thread-workspaces"} {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(root, name)
			if err = os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				t.Fatal(err)
			}
			if err = os.Symlink(t.TempDir(), target); err != nil {
				t.Fatal(err)
			}
			if _, _, err = prepareDevelopmentThreadRoots(root); err == nil {
				t.Fatal("symlink storage accepted")
			}
		})
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "threads"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = prepareDevelopmentThreadRoots(root); err == nil {
		t.Fatal("regular file storage accepted")
	}
}

func TestDevelopmentEditorKeepsSingleOwner(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	editor, err := openDevelopmentEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDevelopmentEditor(editor)
	second, err := openDevelopmentEditor(t.Context(), root, 7)
	if err == nil || second != nil {
		t.Fatal("second development editor acquired the same root")
	}
}
