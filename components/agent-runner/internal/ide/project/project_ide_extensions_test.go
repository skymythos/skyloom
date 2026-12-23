package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectIDEExtensionsWritableCopyPreservesUserState(t *testing.T) {
	seed, base := t.TempDir(), t.TempDir()
	extension := filepath.Join(seed, "fusion-workspace")
	if err := os.Mkdir(extension, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extension, "package.json"), []byte(`{"name":"fusion-workspace"}`), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(extension, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(extension, 0o750) })
	target, err := prepareProjectIDEExtensions(projectIDEStateTestRoot(t, base), seed)
	if err != nil {
		t.Fatal(err)
	}
	if target == seed {
		t.Fatal("launcher must not write image seed")
	}
	if err := os.WriteFile(filepath.Join(target, "fusion-workspace", "package.json"), []byte("user update"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "extensions.json"), []byte("user index"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := prepareProjectIDEExtensions(projectIDEStateTestRoot(t, base), seed)
	if err != nil || again != target {
		t.Fatalf("restart: %q %v", again, err)
	}
	for path, want := range map[string]string{"extensions.json": "user index", "fusion-workspace/package.json": "user update"} {
		got, err := os.ReadFile(filepath.Join(target, path))
		if err != nil || string(got) != want {
			t.Fatalf("state %s: %s %v", path, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(seed, "extensions.json")); !os.IsNotExist(err) {
		t.Fatalf("seed changed: %v", err)
	}
}

func TestProjectIDEExtensionsRejectLinksAndMissingSeed(t *testing.T) {
	for _, mode := range []string{"source-link", "target-link", "missing"} {
		t.Run(mode, func(t *testing.T) {
			seed, base := t.TempDir(), t.TempDir()
			switch mode {
			case "source-link":
				if err := os.Symlink(t.TempDir(), filepath.Join(seed, "linked")); err != nil {
					t.Fatal(err)
				}
			case "target-link":
				if err := os.Symlink(t.TempDir(), filepath.Join(base, "extensions")); err != nil {
					t.Fatal(err)
				}
			case "missing":
				seed = filepath.Join(seed, "missing")
			}
			if _, err := prepareProjectIDEExtensions(projectIDEStateTestRoot(t, base), seed); err == nil {
				t.Fatal("expected invalid extension directory to fail")
			}
			partial, _ := filepath.Glob(filepath.Join(base, ".extensions-*"))
			if len(partial) != 0 {
				t.Fatalf("partial copy: %v", partial)
			}
		})
	}
}
