package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type trustedShapeCase struct {
	name       string
	prepare    func(*testing.T, string)
	copiedPath string
	content    string
	diffPath   string
}

func TestTrustedRepositoryReaderKeepsWorkingTreeShape(t *testing.T) {
	t.Parallel()
	tests := []trustedShapeCase{
		{"tracked file becomes directory", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "file.txt")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, "file.txt"), 0o700); err != nil {
				t.Fatal(err)
			}
			writeRepoFile(t, dir, "file.txt/child.txt", "child\n")
		}, "file.txt/child.txt", "child\n", "file.txt"},
		{"tracked directory becomes file", func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, "folder"), 0o700); err != nil {
				t.Fatal(err)
			}
			writeRepoFile(t, dir, "folder/child.txt", "child\n")
			runGit(t, dir, "add", "folder/child.txt")
			runGit(t, dir, "commit", "-m", "folder")
			if err := os.RemoveAll(filepath.Join(dir, "folder")); err != nil {
				t.Fatal(err)
			}
			writeRepoFile(t, dir, "folder", "replacement\n")
		}, "folder", "replacement\n", "folder/child.txt"},
		{"gitlink directory", func(t *testing.T, dir string) {
			runGit(t, dir, "update-index", "--add", "--cacheinfo", "160000,0123456789012345678901234567890123456789,linked")
			if err := os.Mkdir(filepath.Join(dir, "linked"), 0o700); err != nil {
				t.Fatal(err)
			}
			writeRepoFile(t, dir, "linked/child.txt", "child\n")
		}, "", "", ""},
		{"nested repository", func(t *testing.T, dir string) {
			nested := filepath.Join(dir, "nested")
			if err := os.Mkdir(nested, 0o700); err != nil {
				t.Fatal(err)
			}
			runGit(t, nested, "init")
			writeRepoFile(t, nested, "child.txt", "child\n")
		}, "nested/child.txt", "child\n", ""},
		{"managed directory", func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, ".fusion"), 0o700); err != nil {
				t.Fatal(err)
			}
			writeRepoFile(t, dir, ".fusion/session.json", "{}")
		}, "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { checkTrustedShapeCase(t, tt) })
	}
}

func checkTrustedShapeCase(t *testing.T, tt trustedShapeCase) {
	dir := trustedReaderFixture(t)
	tt.prepare(t, dir)
	reader, err := newTrustedRepositoryReader(t.Context(), dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	if tt.copiedPath != "" {
		got, err := os.ReadFile(filepath.Join(reader.Directory(), tt.copiedPath))
		if err != nil || string(got) != tt.content {
			t.Fatalf("copied %s=%q: %v", tt.copiedPath, got, err)
		}
	}
	if tt.diffPath != "" {
		head, err := reader.Run(t.Context(), "rev-parse", "--verify", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		diff, err := reader.Run(t.Context(), "diff", "--raw", "-z", "--no-ext-diff", "--no-textconv", "-M", strings.TrimSpace(string(head)), "--")
		if err != nil || !strings.Contains(string(diff), tt.diffPath) {
			t.Fatalf("diff=%q: %v", diff, err)
		}
	}
	if tt.name == "managed directory" {
		if _, err := os.Lstat(filepath.Join(reader.Directory(), ".fusion")); !os.IsNotExist(err) {
			t.Fatalf("managed path copied: %v", err)
		}
	}
	if tt.name == "gitlink directory" {
		info, err := os.Stat(filepath.Join(reader.Directory(), "linked"))
		if err != nil || !info.IsDir() {
			t.Fatalf("gitlink directory missing: %v", err)
		}
	}
}
