package systemskills

import (
	"os"
	"path/filepath"
	"testing"
)

func publishedDefault(t *testing.T) (string, Bundle) {
	t.Helper()
	directory, bundle := t.TempDir(), Bundles()[0]
	for _, file := range bundle.Files {
		path := filepath.Join(directory, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if file.Executable {
			mode = 0o755
		}
		if err := os.WriteFile(path, file.Content, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(directory, ".fusion-digest"), []byte("published-archive-digest"), 0o600); err != nil {
		t.Fatal(err)
	}
	return directory, bundle
}

func TestNativeDefaultsCoalesceAnIdenticalPinnedReleaseWithoutChangingIt(t *testing.T) {
	directory, bundle := publishedDefault(t)
	home := t.TempDir()
	link := filepath.Join(home, "skills", bundle.Name)
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(directory, link); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Install(home, "codex"); err != nil {
			t.Fatalf("native startup rejects the identical role release: %v", err)
		}
	}
	if got, err := os.Readlink(link); err != nil || got == directory {
		t.Fatalf("link=%q err=%v", got, err)
	}
	if same, err := EquivalentDirectory(bundle.Name, directory); err != nil || !same {
		t.Fatalf("published content was changed: %v %v", same, err)
	}
	if marker, err := os.ReadFile(filepath.Join(directory, ".fusion-digest")); err != nil || string(marker) != "published-archive-digest" {
		t.Fatal("release marker changed")
	}
}

func TestNamedReleaseMustMatchEveryBuiltinFileAndExecutableBit(t *testing.T) {
	for _, change := range []string{"entry", "script", "extra", "missing", "executable", "symlink"} {
		t.Run(change, func(t *testing.T) {
			directory, bundle := publishedDefault(t)
			script := filepath.Join(directory, "scripts", "ensure_index.py")
			var err error
			switch change {
			case "entry":
				err = os.WriteFile(filepath.Join(directory, "SKILL.md"), []byte("same name, different instructions"), 0o600)
			case "script":
				err = os.WriteFile(script, []byte("different executable"), 0o755)
			case "extra":
				err = os.WriteFile(filepath.Join(directory, "extra.md"), []byte("extra release material"), 0o600)
			case "missing":
				err = os.Remove(script)
			case "executable":
				err = os.Chmod(script, 0o644)
			case "symlink":
				outside := filepath.Join(t.TempDir(), "SKILL.md")
				if err := os.WriteFile(outside, bundle.Files[0].Content, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(directory, "SKILL.md")); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(outside, filepath.Join(directory, "SKILL.md"))
			}
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			link := filepath.Join(home, "skills", bundle.Name)
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(directory, link); err != nil {
				t.Fatal(err)
			}
			if err := Install(home, "codex"); err == nil {
				t.Fatal("different published release was silently replaced")
			}
			if got, err := os.Readlink(link); err != nil || got != directory {
				t.Fatal("conflicting release link changed")
			}
		})
	}
}
