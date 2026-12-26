package managed

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed/workspacegit"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

// GitGovernor executes credential-isolated Git operations inside an E2B sandbox via envd.
type GitGovernor struct {
	client       *e2bclient.Client
	target       e2bclient.EnvdTarget
	blobs        transcriptstore.BlobSink
	mintGitLease func(repoURL, authHeader string, allowPush bool) (token, proxyRepoURL string, err error)
	revokeLease  func(token string)
}

// DiffSnapshot captures sandbox Git working tree changes relative to the base revision.
type DiffSnapshot struct {
	HeadSHA string `json:"headSha"`
	Status  string `json:"status"`
	Patch   []byte `json:"patch"`
}

// NewGitGovernor constructs a GitGovernor for one active sandbox.
func NewGitGovernor(client *e2bclient.Client, target e2bclient.EnvdTarget, blobs transcriptstore.BlobSink) *GitGovernor {
	return &GitGovernor{client: client, target: target, blobs: blobs}
}

func (g *GitGovernor) SetGitProxy(mint func(repoURL, authHeader string, allowPush bool) (token, proxyRepoURL string, err error), revoke func(token string)) {
	g.mintGitLease = mint
	g.revokeLease = revoke
}

func (g *GitGovernor) CloneAndCheckout(ctx context.Context, spec GitSpec) error {
	if strings.TrimSpace(spec.RepositoryURL) == "" {
		return nil
	}
	workDir := firstNonEmpty(spec.WorkspacePath, "/workspace/repo")
	cloneURL := spec.RepositoryURL
	envs := map[string]string{"GIT_TERMINAL_PROMPT": "0"}
	if g.mintGitLease != nil && strings.TrimSpace(spec.AuthHeader) != "" && isHTTPURL(spec.RepositoryURL) {
		tok, proxied, err := g.mintGitLease(spec.RepositoryURL, spec.AuthHeader, false)
		if err != nil {
			return fmt.Errorf("mint read-only git proxy lease: %w", err)
		}
		if g.revokeLease != nil {
			defer g.revokeLease(tok)
		}
		cloneURL = proxied
	} else {
		envs = buildGitAuthEnv(spec)
	}
	args := []string{"clone", "--no-tags"}
	if spec.BaseBranch != "" {
		args = append(args, "--branch", spec.BaseBranch)
	}
	args = append(args, cloneURL, workDir)
	if _, stderr, err := g.runGit(ctx, "/workspace", envs, args...); err != nil {
		return fmt.Errorf("git clone failed: %s: %w", strings.TrimSpace(stderr), err)
	}
	if cloneURL != spec.RepositoryURL {
		if _, stderr, err := g.runGit(ctx, workDir, nil, "remote", "set-url", "origin", spec.RepositoryURL); err != nil {
			return fmt.Errorf("reset origin remote URL failed: %s: %w", strings.TrimSpace(stderr), err)
		}
	}
	if strings.TrimSpace(spec.BaseRevision) != "" {
		if _, stderr, err := g.runGit(ctx, workDir, nil, "checkout", "--detach", spec.BaseRevision); err != nil {
			return fmt.Errorf("git checkout %s failed: %s: %w", spec.BaseRevision, strings.TrimSpace(stderr), err)
		}
	}
	return nil
}

func isHTTPURL(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// prepareTaskWorktree materializes the WorkNode workspace from the Task checkout.
func (g *GitGovernor) prepareTaskWorktree(ctx context.Context, repoDir, nodeDir string) error {
	if nodeDir == "" || nodeDir == repoDir {
		return nil
	}
	if !path.IsAbs(repoDir) || path.Clean(nodeDir) != nodeDir || path.Dir(nodeDir) != path.Join(path.Dir(repoDir), "worknodes") {
		return fmt.Errorf("%w: WorkNode workspace must be under the Task worknodes directory", ErrInvalidSpec)
	}
	worktrees, stderr, err := g.runGit(ctx, repoDir, nil, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return fmt.Errorf("inspect Task worktrees: %s: %w", strings.TrimSpace(stderr), err)
	}
	if slices.Contains(strings.Split(worktrees, "\x00"), "worktree "+nodeDir) {
		return g.verifyTaskWorktree(ctx, repoDir, nodeDir)
	}
	if _, stderr, err := g.runGit(ctx, repoDir, nil, "worktree", "add", "--detach", "--", nodeDir, "HEAD"); err != nil {
		return fmt.Errorf("prepare WorkNode checkout: %s: %w", strings.TrimSpace(stderr), err)
	}
	return nil
}

func (g *GitGovernor) verifyTaskWorktree(ctx context.Context, repoDir, nodeDir string) error {
	location, _, err := g.runGit(ctx, nodeDir, nil, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
	if err != nil {
		return fmt.Errorf("verify existing WorkNode checkout: %w", err)
	}
	if strings.TrimSpace(location) != nodeDir+"\n"+path.Join(repoDir, ".git") {
		return fmt.Errorf("%w: existing WorkNode checkout does not belong to the Task repository", ErrInvalidSpec)
	}
	return nil
}

// ReadDiff inspects HEAD SHA, porcelain status, and unified diff inside the sandbox.
func (g *GitGovernor) ReadDiff(ctx context.Context, workDir, baseRef string) (DiffSnapshot, error) {
	dir := firstNonEmpty(workDir, "/workspace/repo")
	headOut, _, err := g.runGit(ctx, dir, nil, "rev-parse", "HEAD")
	if err != nil {
		return DiffSnapshot{}, err
	}
	statusOut, _, err := g.runGit(ctx, dir, nil, "status", "--porcelain")
	if err != nil {
		return DiffSnapshot{}, err
	}
	diffArgs := []string{"diff", "--binary", "HEAD"}
	if strings.TrimSpace(baseRef) != "" {
		diffArgs = []string{"diff", "--binary", strings.TrimSpace(baseRef) + "..HEAD"}
	}
	diffOut, _, err := g.runGit(ctx, dir, nil, diffArgs...)
	if err != nil {
		return DiffSnapshot{}, err
	}
	return DiffSnapshot{
		HeadSHA: strings.TrimSpace(headOut),
		Status:  statusOut,
		Patch:   []byte(diffOut),
	}, nil
}

// UploadBundle exports an incremental git bundle from the sandbox and stores it in BlobSink.
func (g *GitGovernor) UploadBundle(ctx context.Context, workDir, rangeSpec, objectKey string) (int, error) {
	if g.blobs == nil {
		return 0, fmt.Errorf("%w: blob sink required for bundle upload", ErrInvalidSpec)
	}
	dir := firstNonEmpty(workDir, "/workspace/repo")
	bundlePath := "/tmp/fusion-task-" + rand.Text() + ".bundle"
	defer RemoveSandboxTempFile(ctx, g.client, g.target, bundlePath)
	revSpec := firstNonEmpty(rangeSpec, "HEAD")
	if _, stderr, err := g.runGit(ctx, dir, nil, "bundle", "create", bundlePath, revSpec); err != nil {
		return 0, fmt.Errorf("git bundle create failed: %s: %w", strings.TrimSpace(stderr), err)
	}
	raw, err := g.client.ReadFile(ctx, g.target, bundlePath, "")
	if err != nil {
		return 0, err
	}
	if err := g.blobs.PutSegment(ctx, objectKey, raw); err != nil {
		return 0, err
	}
	return len(raw), nil
}

// ControlledPush validates that the target branch is scoped to fusion/task-<taskID> and pushes HEAD.
func (g *GitGovernor) ControlledPush(ctx context.Context, spec GitSpec, taskID string) (string, error) {
	branch, err := ValidatedTaskBranch(spec, taskID)
	if err != nil {
		return "", err
	}
	dir := firstNonEmpty(spec.WorkspacePath, "/workspace/repo")
	pushTarget := "origin"
	envs := map[string]string{"GIT_TERMINAL_PROMPT": "0"}
	if g.mintGitLease != nil && strings.TrimSpace(spec.AuthHeader) != "" && isHTTPURL(spec.RepositoryURL) {
		tok, proxied, err := g.mintGitLease(spec.RepositoryURL, spec.AuthHeader, true)
		if err != nil {
			return "", fmt.Errorf("mint push git proxy lease: %w", err)
		}
		if g.revokeLease != nil {
			defer g.revokeLease(tok)
		}
		pushTarget = proxied
	} else {
		envs = buildGitAuthEnv(spec)
	}
	refspec := "HEAD:refs/heads/" + branch
	if _, stderr, err := g.runGit(ctx, dir, envs, "push", pushTarget, refspec); err != nil {
		return "", fmt.Errorf("git push failed: %s: %w", strings.TrimSpace(stderr), err)
	}
	headOut, _, err := g.runGit(ctx, dir, nil, "rev-parse", "HEAD")
	if err != nil {
		return branch, err
	}
	return branch + "@" + strings.TrimSpace(headOut), nil
}

// ValidatedTaskBranch ensures controlled pushes never overwrite protected repository branches.
func ValidatedTaskBranch(spec GitSpec, taskID string) (string, error) {
	cleanID := strings.TrimSpace(taskID)
	if cleanID == "" {
		return "", ErrInvalidSpec
	}
	expected := "fusion/task-" + cleanID
	target := strings.TrimPrefix(strings.TrimSpace(spec.TargetBranch), "refs/heads/")
	if target == "" {
		return expected, nil
	}
	if target != expected || target == strings.TrimSpace(spec.BaseBranch) || target == "main" || target == "master" {
		return "", fmt.Errorf("%w: got %q, expected %q", ErrBranchProtected, target, expected)
	}
	return expected, nil
}

func buildGitAuthEnv(spec GitSpec) map[string]string {
	envs := map[string]string{"GIT_TERMINAL_PROMPT": "0"}
	trimmed := strings.TrimSpace(spec.AuthHeader)
	if trimmed != "" && spec.RepositoryURL != "" {
		envs["GIT_CONFIG_COUNT"] = "1"
		envs["GIT_CONFIG_KEY_0"] = "http." + spec.RepositoryURL + ".extraHeader"
		envs["GIT_CONFIG_VALUE_0"] = "Authorization: " + trimmed
	}
	return envs
}

func (g *GitGovernor) runGit(ctx context.Context, cwd string, envs map[string]string, args ...string) (string, string, error) {
	stdout, stderr, exitCode, err := RunSandboxCommand(ctx, g.client, g.target, cwd, envs, "git", args...)
	if err != nil {
		return stdout, stderr, err
	}
	if exitCode != 0 {
		return stdout, stderr, fmt.Errorf("git exit status %d: %s", exitCode, strings.TrimSpace(stderr))
	}
	return stdout, stderr, nil
}

func (g *GitGovernor) verifyWorkspaceDeletionSupport(ctx context.Context, root, revision string, deleted []string) error {
	stdout, stderr, code, err := RunSandboxCommand(ctx, g.client, g.target, "/tmp", nil, "python3", "-I", "-c",
		"import os; assert all(f in os.supports_dir_fd for f in (os.open, os.stat, os.unlink)); assert os.O_NOFOLLOW and os.O_DIRECTORY; print('ok')")
	if err != nil {
		return fmt.Errorf("check workspace deletion support: %w", err)
	}
	if code != 0 || strings.TrimSpace(stdout) != "ok" {
		return fmt.Errorf("workspace deletion restore requires Python directory-descriptor support (code=%d): %s", code, strings.TrimSpace(stderr))
	}
	if err := g.verifyCheckoutSettings(ctx, root); err != nil {
		return err
	}
	for len(deleted) > 0 {
		batch := deleted[:min(32, len(deleted))]
		output, _, err := g.runGit(ctx, root, nil, workspacegit.CheckoutArguments(revision, batch)...)
		if err != nil {
			return fmt.Errorf("read deleted file attributes: %w", err)
		}
		if err = workspacegit.VerifyCheckoutAttributes(batch, output); err != nil {
			return err
		}
		deleted = deleted[len(batch):]
	}
	return nil
}

func (g *GitGovernor) verifyCheckoutSettings(ctx context.Context, root string) error {
	for _, name := range []string{"core.autocrlf", "core.eol"} {
		value, _, err := g.runGit(ctx, root, nil, "config", "--default=", "--get", name)
		if err != nil {
			return fmt.Errorf("read Git checkout configuration: %w", err)
		}
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "", "false", "input", "lf", "native":
		default:
			return fmt.Errorf("cannot verify raw Git checkout bytes with %s", name)
		}
	}
	return nil
}

func workspaceBundleRevision(ctx context.Context, blobs transcriptstore.BlobSink, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	bundle, err := blobs.GetSegment(ctx, key)
	if err != nil {
		return "", fmt.Errorf("read workspace Git bundle header: %w", err)
	}
	defer func() { _ = bundle.Close() }()
	return workspacegit.BundleRevision(bundle)
}

func readWorkspaceGitRevision(ctx context.Context, git *GitGovernor, root string) (string, error) {
	raw, _, err := git.runGit(ctx, "/tmp", nil, "--no-replace-objects", "-C", root, "rev-parse", "--show-toplevel", "HEAD")
	if err != nil {
		return "", fmt.Errorf("read workspace Git HEAD: %w", err)
	}
	top, rest, ok := strings.Cut(raw, "\n")
	revision, terminated := strings.CutSuffix(rest, "\n")
	if !ok || !terminated || !path.IsAbs(root) || path.Clean(root) != root || top != root || !workspacesync.ValidGitObjectID(revision) {
		return "", errors.New("cannot verify Git HEAD for workspace root")
	}
	return revision, nil
}

func readWorkspaceGitBaseline(ctx context.Context, git *GitGovernor, root string) (string, map[string]string, error) {
	revision, err := readWorkspaceGitRevision(ctx, git, root)
	if err != nil {
		return "", nil, err
	}
	raw, _, err := git.runGit(ctx, "/tmp", nil, "--no-replace-objects", "-C", root, "ls-tree", "-r", "-z", "--full-tree", revision)
	if err != nil {
		return "", nil, fmt.Errorf("list Git workspace baseline: %w", err)
	}
	baseline, err := workspacegit.ParseBaseline(revision, raw)
	return revision, baseline, err
}

func applyWorkspaceDeletionPlan(ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget, root string, deletions map[string]string) error {
	raw, err := json.Marshal(deletions)
	if err != nil {
		return err
	}
	plan := "/tmp/fusion-workspace-delete-" + rand.Text() + ".json"
	defer RemoveSandboxTempFile(ctx, client, target, plan)
	if err := client.WriteFile(ctx, target, plan, "", bytes.NewReader(raw)); err != nil {
		return fmt.Errorf("upload workspace deletion plan: %w", err)
	}
	sum := sha256.Sum256(raw)
	stdout, stderr, code, err := RunSandboxCommand(ctx, client, target, "/tmp", nil, "python3", "-I", "-c",
		applyGitWorkspaceDeletions, root, plan, hex.EncodeToString(sum[:]), fmt.Sprint(len(raw)))
	if err != nil || code != 0 || strings.TrimSpace(stdout) != "ok" {
		return fmt.Errorf("apply workspace deletions (code=%d): %s %w", code, strings.TrimSpace(stderr), err)
	}
	return nil
}

const applyGitWorkspaceDeletions = `
import hashlib
import json
import os
import stat
import sys

directory_flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW

def directory_at(start, components):
    fd = os.dup(start)
    try:
        for component in components:
            if component in ("", ".", ".."):
                raise ValueError("invalid workspace directory")
            child = os.open(component, directory_flags, dir_fd=fd)
            os.close(fd)
            fd = child
        return fd
    except:
        os.close(fd)
        raise

def check_file(root, rel, expected, remove):
    names = rel.split("/")
    name = names[-1]
    if name in ("", ".", ".."):
        raise ValueError("invalid workspace file")
    try:
        parent = directory_at(root, names[:-1])
    except FileNotFoundError:
        return
    try:
        try:
            fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent)
        except FileNotFoundError:
            return
        with os.fdopen(fd, "rb") as handle:
            initial = os.fstat(handle.fileno())
            if not stat.S_ISREG(initial.st_mode):
                raise ValueError("deletion target is not a regular file")
            digest = hashlib.sha1() if len(expected) == 40 else hashlib.sha256()
            digest.update(("blob " + str(initial.st_size) + "\0").encode())
            for block in iter(lambda: handle.read(65536), b""):
                digest.update(block)
            current = os.stat(name, dir_fd=parent, follow_symlinks=False)
            if (digest.hexdigest() != expected or
                (initial.st_dev, initial.st_ino, initial.st_size, initial.st_ctime_ns) !=
                (current.st_dev, current.st_ino, current.st_size, current.st_ctime_ns)):
                raise ValueError("deletion target differs from Git baseline")
            if remove:
                os.unlink(name, dir_fd=parent)
    finally:
        os.close(parent)

root_path, plan_path, expected, size = sys.argv[1:]
with os.fdopen(os.open(plan_path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as plan:
    raw = plan.read(int(size) + 1)
    if hashlib.sha256(raw).hexdigest() != expected:
        raise ValueError("workspace deletion plan digest mismatch")
    deletions = json.loads(raw)
fs_root = os.open("/", directory_flags)
try:
    root = directory_at(fs_root, root_path.split("/")[1:])
    try:
        for remove in (False, True):
            for rel, expected in deletions.items():
                check_file(root, rel, expected, remove)
    finally:
        os.close(root)
finally:
    os.close(fs_root)
print("ok")
`
