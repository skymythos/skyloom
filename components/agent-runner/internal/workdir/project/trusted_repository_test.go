package project

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

func trustedReaderFixture(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	runGit(t, directory, "init")
	runGit(t, directory, "config", "user.name", "test")
	runGit(t, directory, "config", "user.email", "test@example.com")
	writeRepoFile(t, directory, "file.txt", "before\n")
	runGit(t, directory, "add", ".")
	runGit(t, directory, "commit", "-m", "initial")
	return directory
}

func TestTrustedRepositoryReaderUsesPrivateCopy(t *testing.T) {
	t.Parallel()
	directory := trustedReaderFixture(t)
	writeRepoFile(t, directory, "file.txt", "after\n")
	reader, err := newTrustedRepositoryReader(context.Background(), directory, directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	head, err := reader.Run(context.Background(), "rev-parse", "--verify", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := reader.Run(context.Background(), "diff", "--raw", "-z", "--no-ext-diff", "--no-textconv", "-M", strings.TrimSpace(string(head)), "--")
	if err != nil || !strings.Contains(string(changes), "file.txt") {
		t.Fatalf("changes=%q err=%v", changes, err)
	}
	writeRepoFile(t, directory, "file.txt", "later\n")
	value, err := os.ReadFile(filepath.Join(reader.Directory(), "file.txt"))
	if err != nil || string(value) != "after\n" {
		t.Fatalf("private copy=%q err=%v", value, err)
	}
	blob, truncated, err := reader.ReadBlob(context.Background(), strings.TrimSpace(string(head)), "file.txt")
	if err != nil || truncated || string(blob) != "before\n" {
		t.Fatalf("blob=%q truncated=%v err=%v", blob, truncated, err)
	}
	for _, args := range [][]string{{"clone", "https://example.com"}, {"config", "--list"}, {"cat-file", "--filters", "HEAD:file.txt"}, {"diff", "--output=/tmp/escape"}} {
		if _, err := reader.Run(context.Background(), args...); !errors.Is(err, errRepositoryReadRestricted) {
			t.Fatalf("accepted %v: %v", args, err)
		}
	}
}

func TestTrustedRepositoryReaderIgnoresExecutablesAndAmbientConfiguration(t *testing.T) {
	directory := trustedReaderFixture(t)
	marker := filepath.Join(t.TempDir(), "executed")
	script := "touch '" + marker + "'"
	for key, value := range map[string]string{"filter.hostile.clean": script, "filter.hostile.smudge": script, "core.fsmonitor": script, "diff.hostile.textconv": script, "include.path": filepath.Join(t.TempDir(), "missing"), "remote.origin.url": "ext::" + script, "extensions.partialClone": "origin"} {
		runGit(t, directory, "config", key, value)
	}
	writeRepoFile(t, directory, ".gitattributes", "*.txt filter=hostile diff=hostile\n")
	writeRepoFile(t, directory, ".git/hooks/post-index-change", "#!/bin/sh\n"+script+"\n")
	writeRepoFile(t, directory, "file.txt", "after\n")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_0", script)
	t.Setenv("LD_PRELOAD", "/does/not/exist.so")
	t.Setenv("DYLD_INSERT_LIBRARIES", "/does/not/exist.dylib")
	reader, err := newTrustedRepositoryReader(context.Background(), directory, directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	head, err := reader.Run(context.Background(), "rev-parse", "--verify", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	_, err = reader.Run(context.Background(), "diff", "--raw", "-z", "--no-ext-diff", "--no-textconv", "-M", strings.TrimSpace(string(head)), "--")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("external command executed: %v", err)
	}
	for _, name := range []string{"hooks", "objects/info", "commondir"} {
		if _, err := os.Stat(filepath.Join(reader.gitDirectory, name)); !os.IsNotExist(err) {
			t.Fatalf("copied forbidden metadata %s", name)
		}
	}
	command, err := reader.command(context.Background(), []string{"rev-parse", "--verify", "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range command.Env {
		if strings.HasPrefix(value, "LD_") || strings.HasPrefix(value, "DYLD_") || strings.HasPrefix(value, "GIT_CONFIG_COUNT=") {
			t.Fatalf("inherited %s", value)
		}
	}
}

func TestTrustedRepositoryReaderRejectsEscapesAndBudgets(t *testing.T) {
	t.Parallel()
	t.Run("worktree symlink", func(t *testing.T) {
		directory := trustedReaderFixture(t)
		if err := os.Symlink(t.TempDir(), filepath.Join(directory, "escape")); err != nil {
			t.Fatal(err)
		}
		if _, err := newTrustedRepositoryReader(context.Background(), directory, directory); !errors.Is(err, errRepositoryReadRestricted) {
			t.Fatalf("symlink=%v", err)
		}
	})
	t.Run("metadata parent symlink", func(t *testing.T) {
		directory := trustedReaderFixture(t)
		if err := os.Rename(filepath.Join(directory, ".git/objects"), filepath.Join(directory, "original-objects")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../original-objects", filepath.Join(directory, ".git/objects")); err != nil {
			t.Fatal(err)
		}
		reader, err := newTrustedRepositoryReader(context.Background(), directory, directory)
		if err == nil {
			defer func() { _ = reader.Close() }()
			_, err = reader.Run(context.Background(), "rev-parse", "--verify", "HEAD")
			if err == nil {
				_, _, err = reader.ReadBlob(context.Background(), strings.Repeat("a", 40), "file.txt")
			}
		}
		if err == nil {
			t.Fatal("object symlink accepted")
		}
	})
	t.Run("gitfile outside", func(t *testing.T) {
		directory := t.TempDir()
		writeRepoFile(t, directory, ".git", "gitdir: "+trustedReaderFixture(t)+"/.git\n")
		if _, err := newTrustedRepositoryReader(context.Background(), directory, directory); !errors.Is(err, errRepositoryReadRestricted) {
			t.Fatalf("escape=%v", err)
		}
	})
	t.Run("byte budget", func(t *testing.T) {
		directory := trustedReaderFixture(t)
		file, err := os.Create(filepath.Join(directory, "huge"))
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(trustedRepositoryMaxBytes + 1); err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
		if _, err := newTrustedRepositoryReader(context.Background(), directory, directory); !errors.Is(err, errRepositoryReadRestricted) {
			t.Fatalf("budget=%v", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		directory := trustedReaderFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := newTrustedRepositoryReader(ctx, directory, directory); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel=%v", err)
		}
	})
}

func TestTrustedRepositoryReaderLinkedWorktreeAndMetadataValidation(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	repository := filepath.Join(parent, "repository")
	if err := os.Mkdir(repository, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "init")
	runGit(t, repository, "config", "user.name", "test")
	runGit(t, repository, "config", "user.email", "test@example.com")
	writeRepoFile(t, repository, "file.txt", "base\n")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "base")
	linked := filepath.Join(parent, "linked")
	runGit(t, repository, "worktree", "add", "-b", "linked", linked)
	reader, err := newTrustedRepositoryReader(context.Background(), linked, parent)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	branch, err := reader.Run(context.Background(), "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || strings.TrimSpace(string(branch)) != "linked" {
		t.Fatalf("branch=%q err=%v", branch, err)
	}
	for name, content := range map[string]string{"HEAD": "ref: ../../escape", "refs/heads/main": "oops", "packed-refs": strings.Repeat("a", 40) + " ../escape"} {
		if err := validateTrustedMetadata(name, []byte(content)); !errors.Is(err, errRepositoryReadRestricted) {
			t.Errorf("accepted metadata %s", name)
		}
	}
	root, err := safefs.OpenReadOnlyMetadata(repository)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if _, err := trustedSmallFile(root, "missing"); !os.IsNotExist(err) {
		t.Fatalf("missing=%v", err)
	}
	if _, err := readTrustedLimited(strings.NewReader("abcdef"), 3); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("small budget=%v", err)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatal(err)
	}
}

func TestTrustedRepositoryReaderSHA256AndPackedReferences(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	runGit(t, directory, "init", "--object-format=sha256")
	runGit(t, directory, "config", "user.name", "test")
	runGit(t, directory, "config", "user.email", "test@example.com")
	writeRepoFile(t, directory, "file.txt", "sha256\n")
	runGit(t, directory, "add", ".")
	runGit(t, directory, "commit", "-m", "base")
	runGit(t, directory, "pack-refs", "--all")
	runGit(t, directory, "gc")
	reader, err := newTrustedRepositoryReader(context.Background(), directory, directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	head, err := reader.Run(context.Background(), "rev-parse", "--verify", "HEAD")
	if err != nil || len(strings.TrimSpace(string(head))) != 64 {
		t.Fatalf("head=%q err=%v", head, err)
	}
	blob, _, err := reader.ReadBlob(context.Background(), strings.TrimSpace(string(head)), "file.txt")
	if err != nil || string(blob) != "sha256\n" {
		t.Fatalf("blob=%q err=%v", blob, err)
	}
}

func TestTrustedRepositoryReaderPinnedParentCannotReachReplacedSymlink(t *testing.T) {
	t.Parallel()
	sourceName := t.TempDir()
	if err := os.Mkdir(filepath.Join(sourceName, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, sourceName, "folder/file.txt", "allowed")
	outside := t.TempDir()
	writeRepoFile(t, outside, "file.txt", "protected")
	source, err := safefs.OpenReadOnlyMetadata(sourceName)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()
	if err := source.Pin("folder/file.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(sourceName, "folder"), filepath.Join(sourceName, "old-folder")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(sourceName, "folder")); err != nil {
		t.Fatal(err)
	}
	target, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = target.Close() }()
	if err := target.Mkdir("folder", 0o700); err != nil {
		t.Fatal(err)
	}
	copier := trustedRepositoryCopy{ctx: context.Background()}
	if err := copier.file(source, "folder/file.txt", target, false); err != nil {
		t.Fatal(err)
	}
	content, err := target.ReadFile("folder/file.txt")
	if err != nil || string(content) != "allowed" {
		t.Fatalf("copied=%q err=%v", content, err)
	}
	file, err := source.Open("folder/file.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	before, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, sourceName, "old-folder/file.txt", "concurrently changed")
	if err := trustedCopiedFileUnchanged(source, file, "folder/file.txt", before); !errors.Is(err, errRepositoryReadConflict) {
		t.Fatalf("concurrent mutation=%v", err)
	}
}
