package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (w *ThreadWorkspace) planRepositories(ctx context.Context, thread api.Thread) ([]api.ThreadRepository, error) {
	planned := make([]api.ThreadRepository, 0, len(thread.Repositories))
	paths := map[string]bool{}
	for _, selected := range thread.Repositories {
		if !validSessionFilePath(selected.Path) || !api.ValidRepositoryPath(selected.Path) {
			return nil, conversations.ErrInvalid
		}
		name := path.Base(selected.Path)
		if !validCloneDirectory(name) || paths[selected.Path] {
			return nil, conversations.ErrInvalid
		}
		paths[selected.Path] = true
		source := filepath.Join(thread.Context.Project.RootPath, "repositories", filepath.FromSlash(selected.Path))
		reader, err := newTrustedRepositoryReader(ctx, source, filepath.Join(thread.Context.Project.RootPath, "repositories"))
		if err != nil {
			return nil, err
		}
		repo, err := w.planRepository(ctx, reader, thread, selected.Path)
		_ = reader.Close()
		if err != nil {
			return nil, err
		}
		planned = append(planned, repo)
	}
	return planned, nil
}

func (w *ThreadWorkspace) validateRepositories(thread api.Thread) error {
	paths := map[string]bool{}
	for _, repo := range thread.Repositories {
		if !validSessionFilePath(repo.Path) || !api.ValidRepositoryPath(repo.Path) || !validCloneDirectory(repo.Name) || repo.Name != path.Base(repo.Path) || !trustedOIDPattern.MatchString(repo.Head) {
			return conversations.ErrConflict
		}
		base := filepath.Join(w.threadRoot(thread), "repositories")
		if (repo.WorktreePath != filepath.Join(base, filepath.FromSlash(repo.Path)) && repo.WorktreePath != filepath.Join(base, repo.Name)) || paths[repo.WorktreePath] {
			return conversations.ErrConflict
		}
		paths[repo.WorktreePath] = true
	}
	return nil
}

// 旧 Thread 将嵌套来源展平为仓库名；新 Thread 使用完整相对路径区分同名仓库。
func threadRepositoryKey(repo api.ThreadRepository) string {
	if repo.Path != repo.Name && strings.HasSuffix(filepath.ToSlash(repo.WorktreePath), "/repositories/"+repo.Path) {
		return repo.Path
	}
	return repo.Name
}

func threadRepositoryArchiveName(key string) string {
	if !strings.Contains(key, "/") {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return "paths/" + hex.EncodeToString(sum[:])
}

func (w *ThreadWorkspace) sourceRepository(thread api.Thread, repo api.ThreadRepository) string {
	return filepath.Join(thread.Context.Project.RootPath, "repositories", filepath.FromSlash(repo.Path))
}

func (w *ThreadWorkspace) prepareRepository(ctx context.Context, thread api.Thread, repo api.ThreadRepository) error {
	source := w.sourceRepository(thread, repo)
	if err := rejectSymbolicLinks(w.root, source); err != nil {
		return err
	}
	if _, err := os.Lstat(repo.WorktreePath); errors.Is(err, os.ErrNotExist) {
		if err = safefs.MkdirAll(filepath.Dir(repo.WorktreePath), 0o750); err != nil {
			return err
		}
		if err = runThreadGit(ctx, source, "worktree", "add", "--no-checkout", "-b", "skybot/"+thread.Name, "--", repo.WorktreePath, repo.Head); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := w.verifyRegistered(ctx, thread, repo); err != nil {
		return err
	}
	reader, err := newTrustedRepositoryReader(ctx, source, filepath.Join(thread.Context.Project.RootPath, "repositories"))
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	if err = materializeThreadTree(ctx, reader, repo.Head, repo.WorktreePath); err != nil {
		return err
	}
	return runThreadGit(ctx, repo.WorktreePath, "read-tree", repo.Head)
}

func (w *ThreadWorkspace) verifyRegistered(ctx context.Context, thread api.Thread, repo api.ThreadRepository) error {
	reader, err := newTrustedRepositoryReader(ctx, repo.WorktreePath, w.root)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	common := filepath.Join(w.sourceRepository(thread, repo), ".git")
	if reader.sourceCommon != common || reader.sourceGit == common {
		return conversations.ErrConflict
	}
	branch, err := reader.Run(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || strings.TrimSpace(string(branch)) != "skybot/"+thread.Name {
		return conversations.ErrConflict
	}
	return nil
}

func threadGitCommand(ctx context.Context, directory string, args ...string) (*exec.Cmd, error) {
	if !validThreadGitArguments(args) {
		return nil, errRepositoryReadRestricted
	}
	if _, err := trustedGitBinary(); err != nil {
		return nil, err
	}
	prefix := []string{"--no-pager", "--literal-pathspecs", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.attributesFile=/dev/null", "-c", "core.untrackedCache=false", "-c", "submodule.recurse=false", "-c", "protocol.allow=never", "-c", "maintenance.auto=false", "-c", "gc.auto=0"}
	command := exec.CommandContext(ctx, "/usr/bin/git")
	command.Args = append(command.Args, prefix...)
	command.Args = append(command.Args, args...)
	command.Dir = directory
	command.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_ATTR_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL="}
	return command, nil
}

func runThreadGit(parent context.Context, directory string, args ...string) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	command, err := threadGitCommand(ctx, directory, args...)
	if err != nil {
		return err
	}
	var output limitedRepositoryOutput
	command.Stdout, command.Stderr = &output, &output
	if err = command.Run(); err != nil {
		return fmt.Errorf("thread git operation failed: %w", err)
	}
	if output.overflow {
		return errRepositoryReadRestricted
	}
	return nil
}

func materializeThreadTree(ctx context.Context, reader *trustedRepositoryReader, head, directory string) error {
	command, err := reader.command(ctx, []string{"ls-tree", "-r", "-z", "--full-tree", head})
	if err != nil {
		return err
	}
	var output limitedRepositoryOutput
	command.Stdout = &output
	if err = command.Run(); err != nil || output.overflow {
		return errors.Join(errRepositoryReadRestricted, err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	var bytes int64
	for record := range strings.SplitSeq(output.String(), "\x00") {
		if record == "" {
			continue
		}
		if err = materializeThreadFile(ctx, reader, root, head, record, &bytes); err != nil {
			return err
		}
	}
	return nil
}

func materializeThreadFile(ctx context.Context, reader *trustedRepositoryReader, root *os.Root, head, record string, total *int64) error {
	name, mode, err := parseThreadTreeEntry(record)
	if err != nil {
		return err
	}
	command, err := reader.command(ctx, []string{"cat-file", "blob", head + ":" + name})
	if err != nil {
		return err
	}
	var output threadCopyBuffer
	command.Stdout = &output
	if err = command.Run(); err != nil || output.exceeded {
		return errors.Join(errRepositoryReadRestricted, err)
	}
	*total += int64(len(output.data))
	if *total > maxThreadSnapshotBytes {
		return errRepositoryReadRestricted
	}
	if err = root.MkdirAll(path.Dir(name), 0o750); err != nil {
		return err
	}
	return root.WriteFile(name, output.data, mode)
}

func parseThreadTreeEntry(record string) (string, os.FileMode, error) {
	metadata, name, ok := strings.Cut(record, "\t")
	fields := strings.Fields(metadata)
	if !ok || len(fields) != 3 || fields[1] != "blob" || !validSessionFilePath(name) {
		return "", 0, errRepositoryReadRestricted
	}
	switch fields[0] {
	case "100644":
		return name, 0o640, nil
	case "100755":
		return name, 0o750, nil
	default:
		return "", 0, errRepositoryReadRestricted
	}
}

type threadCopyBuffer struct {
	data     []byte
	exceeded bool
}

func (b *threadCopyBuffer) Write(data []byte) (int, error) {
	if len(b.data)+len(data) > maxThreadFileBytes {
		b.exceeded = true
		return 0, io.ErrShortWrite
	}
	b.data = append(b.data, data...)
	return len(data), nil
}
