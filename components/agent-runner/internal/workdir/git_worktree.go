package sandboxprovider

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

type GitWorktreeConfig struct {
	BaseDir          string
	Repository       string
	GitHubAPIBaseURL string
}

type GitWorktree struct {
	config GitWorktreeConfig
	mu     sync.Mutex
	tasks  map[string]gitTask
}

type gitTask struct {
	baseDir         string
	repository      string
	branch          string
	baseRevision    string
	stageWorkspaces map[string]string
	attempts        []gitAttempt
}

type gitAttempt struct {
	workDir      string
	branch       string
	baseRevision string
}

const snapshotRefPrefix = "refs/fusion/snapshots/"

const (
	agentGitName  = "fusion-bot"
	agentGitEmail = "no-reply@skymythos.ai"
)

func NewGitWorktree(config GitWorktreeConfig) *GitWorktree {
	if strings.TrimSpace(config.GitHubAPIBaseURL) == "" {
		config.GitHubAPIBaseURL = "https://api.github.com"
	}
	return &GitWorktree{config: config, tasks: make(map[string]gitTask)}
}

func (provider *GitWorktree) Prepare(ctx context.Context, request Request) (Sandbox, error) {
	if err := ctx.Err(); err != nil {
		return Sandbox{}, err
	}
	if err := validateTaskID(request.TaskID); err != nil {
		return Sandbox{}, err
	}
	if !filepath.IsAbs(provider.config.BaseDir) {
		return Sandbox{}, errors.New("Git worktree base directory must be absolute")
	}
	if !filepath.IsAbs(provider.config.Repository) {
		return Sandbox{}, errors.New("Git repository path must be absolute")
	}
	if strings.TrimSpace(request.BaseBranch) == "" {
		return Sandbox{}, errors.New("Git base branch is required")
	}
	if _, err := os.Stat(filepath.Join(provider.config.Repository, ".git")); err != nil {
		return Sandbox{}, errors.New("Git repository path does not contain a .git directory or file")
	}
	if strings.HasPrefix(request.BaseBranch, "-") {
		return Sandbox{}, errors.New("Git base branch is invalid")
	}
	checkBranch := provider.gitCommand(ctx, "check-ref-format", "--branch", request.BaseBranch)
	if output, err := checkBranch.CombinedOutput(); err != nil {
		return Sandbox{}, fmt.Errorf("validate Git base branch: %w: %s", err, strings.TrimSpace(string(output)))
	}
	baseCommit, err := resolveTaskBase(ctx, provider.config.Repository, request)
	if err != nil {
		return Sandbox{}, err
	}

	taskDir := request.TaskWorkspace
	if taskDir == "" {
		taskDir = filepath.Join(provider.config.BaseDir, request.TaskID)
	}
	if !filepath.IsAbs(taskDir) || filepath.Clean(taskDir) != taskDir {
		return Sandbox{}, errors.New("Task workspace must be an absolute clean path")
	}
	runtimeDir := filepath.Join(taskDir, "runtime")
	if err := os.MkdirAll(runtimeDir, 0o750); err != nil {
		return Sandbox{}, fmt.Errorf("create task runtime directory: %w", err)
	}
	if err := ensureRepositoryView(filepath.Join(taskDir, "repository"), provider.config.Repository); err != nil {
		return Sandbox{}, err
	}
	for workNodeID, workspace := range request.StageWorkspaces {
		if err := validateTaskID(workNodeID); err != nil || !pathWithin(workspace, filepath.Join(taskDir, "worknodes")) {
			return Sandbox{}, errors.New("Stage workspace must be absolute and inside Task worknodes root")
		}
		if err := os.MkdirAll(filepath.Join(workspace, "attempts"), 0o750); err != nil {
			return Sandbox{}, fmt.Errorf("create Stage workspace: %w", err)
		}
	}
	branch := "fusion/" + request.TaskID
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if _, exists := provider.tasks[request.TaskID]; exists {
		return Sandbox{}, errors.New("Git task sandbox is already prepared")
	}
	command := provider.gitCommand(ctx, "-C", provider.config.Repository, "branch", branch, baseCommit)
	output, err := command.CombinedOutput()
	if err != nil {
		return Sandbox{}, fmt.Errorf("create Git task branch for %s: %w: %s", request.TaskID, err, strings.TrimSpace(string(output)))
	}
	canonicalRuntimeDir, err := filepath.EvalSymlinks(runtimeDir)
	if err != nil {
		return Sandbox{}, fmt.Errorf("resolve task runtime directory: %w", err)
	}
	provider.tasks[request.TaskID] = gitTask{baseDir: taskDir, repository: provider.config.Repository, branch: branch, baseRevision: baseCommit, stageWorkspaces: cloneStringMap(request.StageWorkspaces)}
	canonicalTaskDir, err := filepath.EvalSymlinks(taskDir)
	if err != nil {
		return Sandbox{}, fmt.Errorf("resolve task directory: %w", err)
	}
	return Sandbox{ID: "git-worktree:" + request.TaskID, TaskID: request.TaskID, TaskDir: canonicalTaskDir, RuntimeDir: canonicalRuntimeDir, RootDir: canonicalRuntimeDir}, nil
}

func (provider *GitWorktree) AttachExisting(ctx context.Context, sandbox Sandbox, request Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateTaskID(request.TaskID); err != nil || sandbox.TaskID != request.TaskID || sandbox.ID != "git-worktree:"+request.TaskID {
		return errors.New("Git Sandbox identity does not match persisted request")
	}
	taskDir := request.TaskWorkspace
	if taskDir == "" {
		taskDir = filepath.Join(provider.config.BaseDir, request.TaskID)
	}
	canonicalTaskDir, err := filepath.EvalSymlinks(taskDir)
	if err != nil || canonicalTaskDir != sandbox.TaskDir {
		return errors.New("Git Sandbox task directory does not match persisted request")
	}
	canonicalRuntimeDir, err := filepath.EvalSymlinks(filepath.Join(taskDir, "runtime"))
	if err != nil || canonicalRuntimeDir != sandbox.RuntimeDir || sandbox.RootDir != sandbox.RuntimeDir {
		return errors.New("Git Sandbox runtime directory does not match persisted request")
	}
	branch := "fusion/" + request.TaskID
	if output, err := provider.gitCommand(ctx, "-C", provider.config.Repository, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}").CombinedOutput(); err != nil {
		return fmt.Errorf("verify existing Git task branch: %w: %s", err, strings.TrimSpace(string(output)))
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if _, exists := provider.tasks[request.TaskID]; exists {
		return errors.New("Git task Sandbox is already attached")
	}
	baseRevision, err := resolveTaskBase(ctx, provider.config.Repository, request)
	if err != nil {
		return err
	}
	provider.tasks[request.TaskID] = gitTask{baseDir: canonicalTaskDir, repository: provider.config.Repository, branch: branch, baseRevision: baseRevision, stageWorkspaces: cloneStringMap(request.StageWorkspaces)}
	return nil
}

// resolveTaskBase 从具名分支解析执行基线；冻结 SHA 只用于核验，不能替代缺失的分支。
func resolveTaskBase(ctx context.Context, repository string, request Request) (string, error) {
	if request.BaseRevision != "" {
		if decoded, err := hex.DecodeString(request.BaseRevision); err != nil || len(decoded) != 20 {
			return "", errors.New("Git base revision must be a full commit SHA")
		}
	}
	for _, reference := range []string{"refs/heads/" + request.BaseBranch, "refs/remotes/origin/" + request.BaseBranch} {
		output, err := gitCommand(ctx, "-C", repository, "rev-parse", "--verify", reference+"^{commit}").Output()
		if err != nil {
			continue
		}
		revision := strings.TrimSpace(string(output))
		if request.BaseRevision != "" && revision != request.BaseRevision {
			return "", fmt.Errorf("Git base branch %q does not match frozen revision %s", request.BaseBranch, request.BaseRevision)
		}
		return revision, nil
	}
	return "", fmt.Errorf("Git base branch %q is unavailable", request.BaseBranch)
}

func ensureRepositoryView(linkPath, repository string) error {
	info, err := os.Lstat(linkPath)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Symlink(repository, linkPath); err != nil {
			return fmt.Errorf("create Task repository view: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect Task repository view: %w", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return errors.New("Task repository view already exists and is not a symlink")
	}
	target, err := filepath.EvalSymlinks(linkPath)
	if err != nil || filepath.Clean(target) != filepath.Clean(repository) {
		return errors.New("Task repository view does not target the prepared repository")
	}
	return nil
}

func (provider *GitWorktree) PrepareAttempt(ctx context.Context, sandbox Sandbox, request AttemptRequest) (string, error) {
	if err := validateTaskID(request.WorkNodeID); err != nil {
		return "", fmt.Errorf("stage ID: %w", err)
	}
	if err := validateTaskID(request.AttemptID); err != nil {
		return "", fmt.Errorf("attempt ID: %w", err)
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	task, exists := provider.tasks[sandbox.TaskID]
	if !exists {
		return "", errors.New("Git task sandbox is not prepared")
	}
	stageWorkspace := task.stageWorkspaces[request.WorkNodeID]
	if stageWorkspace == "" {
		stageWorkspace = filepath.Join(task.baseDir, "worknodes", request.WorkNodeID)
	}
	workDir := filepath.Join(stageWorkspace, "attempts", request.AttemptID, "repo")
	if err := os.MkdirAll(filepath.Dir(workDir), 0o750); err != nil {
		return "", err
	}
	baseRevisionOutput, err := provider.gitCommand(ctx, "-C", task.repository, "rev-parse", "--verify", "refs/heads/"+task.branch+"^{commit}").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("resolve attempt Git base revision: %w: %s", err, strings.TrimSpace(string(baseRevisionOutput)))
	}
	baseRevision := strings.TrimSpace(string(baseRevisionOutput))
	attemptBranch := "fusion-attempts/" + sandbox.TaskID + "/" + request.WorkNodeID + "/" + request.AttemptID
	command := provider.gitCommand(ctx, "-C", task.repository, "worktree", "add", "-b", attemptBranch, workDir, baseRevision)
	output, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("create attempt Git worktree: %w: %s", err, strings.TrimSpace(string(output)))
	}
	canonicalWorkDir, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		return "", fmt.Errorf("resolve attempt Git worktree: %w", err)
	}
	task.attempts = append(task.attempts, gitAttempt{workDir: canonicalWorkDir, branch: attemptBranch, baseRevision: baseRevision})
	provider.tasks[sandbox.TaskID] = task
	return canonicalWorkDir, nil
}

func (provider *GitWorktree) PromoteAttempt(ctx context.Context, sandbox Sandbox, request AttemptRequest, workDir string) error {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	task, exists := provider.tasks[sandbox.TaskID]
	if !exists || !filepath.IsAbs(workDir) {
		return errors.New("Git task attempt is not prepared")
	}
	var attempt *gitAttempt
	for index := range task.attempts {
		if task.attempts[index].workDir == workDir {
			attempt = &task.attempts[index]
			break
		}
	}
	if attempt == nil {
		return errors.New("Git task attempt worktree is unknown")
	}
	revision, err := provider.snapshotAttemptLocked(ctx, sandbox.TaskID, task, request, workDir)
	if err != nil {
		return err
	}
	if output, err := provider.gitCommand(ctx, "-C", task.repository, "merge-base", "--is-ancestor", attempt.baseRevision, revision).CombinedOutput(); err != nil {
		return fmt.Errorf("promote Git task attempt is not a fast-forward from its prepared base: %w: %s", err, strings.TrimSpace(string(output)))
	}
	currentOutput, err := provider.gitCommand(ctx, "-C", task.repository, "rev-parse", "--verify", "refs/heads/"+task.branch+"^{commit}").CombinedOutput()
	if err != nil {
		return fmt.Errorf("resolve current Git task branch: %w: %s", err, strings.TrimSpace(string(currentOutput)))
	}
	currentRevision := strings.TrimSpace(string(currentOutput))
	if currentRevision == revision {
		return nil
	}
	if output, err := provider.gitCommand(ctx, "-C", task.repository, "update-ref", "refs/heads/"+task.branch, revision, attempt.baseRevision).CombinedOutput(); err != nil {
		return fmt.Errorf("promote Git task attempt rejected because task branch advanced from prepared base %s: %w: %s", attempt.baseRevision, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (provider *GitWorktree) SnapshotAttempt(ctx context.Context, sandbox Sandbox, request AttemptRequest, workDir string) (string, error) {
	if err := validateTaskID(request.WorkNodeID); err != nil {
		return "", fmt.Errorf("stage ID: %w", err)
	}
	if err := validateTaskID(request.AttemptID); err != nil {
		return "", fmt.Errorf("attempt ID: %w", err)
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	task, exists := provider.tasks[sandbox.TaskID]
	if !exists {
		return "", errors.New("Git task sandbox is not prepared")
	}
	return provider.snapshotAttemptLocked(ctx, sandbox.TaskID, task, request, workDir)
}

func (provider *GitWorktree) snapshotAttemptLocked(ctx context.Context, taskID string, task gitTask, request AttemptRequest, workDir string) (string, error) {
	ref := snapshotRef(taskID, request)
	if output, err := provider.gitCommand(ctx, "-C", task.repository, "rev-parse", "--verify", ref+"^{commit}").CombinedOutput(); err == nil {
		return strings.TrimSpace(string(output)), nil
	}
	for _, args := range [][]string{{"-C", workDir, "add", "-A"}, {"-C", workDir, "-c", "user.name=" + agentGitName, "-c", "user.email=" + agentGitEmail, "commit", "--allow-empty", "-m", "fusion snapshot: " + request.WorkNodeID + " " + request.AttemptID}} {
		command := provider.gitCommand(ctx, args...)
		command.Env = agentGitIdentityEnvironment(os.Environ())
		if output, err := command.CombinedOutput(); err != nil {
			return "", fmt.Errorf("snapshot Git task attempt: %w: %s", err, strings.TrimSpace(string(output)))
		}
	}
	revisionOutput, err := provider.gitCommand(ctx, "-C", workDir, "rev-parse", "HEAD").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("resolve Git snapshot revision: %w: %s", err, strings.TrimSpace(string(revisionOutput)))
	}
	revision := strings.TrimSpace(string(revisionOutput))
	if output, err := provider.gitCommand(ctx, "-C", task.repository, "update-ref", ref, revision).CombinedOutput(); err != nil {
		return "", fmt.Errorf("freeze Git snapshot ref: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return revision, nil
}

func agentGitIdentityEnvironment(environment []string) []string {
	result := make([]string, 0, len(environment)+4)
	for _, item := range environment {
		name, _, _ := strings.Cut(item, "=")
		switch name {
		case "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL":
			continue
		}
		result = append(result, item)
	}
	return append(result,
		"GIT_AUTHOR_NAME="+agentGitName,
		"GIT_AUTHOR_EMAIL="+agentGitEmail,
		"GIT_COMMITTER_NAME="+agentGitName,
		"GIT_COMMITTER_EMAIL="+agentGitEmail,
	)
}

func (provider *GitWorktree) ListAttemptCode(ctx context.Context, taskID string, request AttemptRequest) (string, []CodeFile, error) {
	if err := validateCodeReference(taskID, request); err != nil {
		return "", nil, err
	}
	ref := snapshotRef(taskID, request)
	revisionOutput, err := provider.gitCommand(ctx, "-C", provider.config.Repository, "rev-parse", "--verify", ref+"^{commit}").CombinedOutput()
	if err != nil {
		return "", nil, os.ErrNotExist
	}
	revision := strings.TrimSpace(string(revisionOutput))
	output, err := provider.gitCommand(ctx, "-C", provider.config.Repository, "ls-tree", "-r", "-l", "-z", "--full-tree", ref).Output()
	if err != nil {
		return "", nil, fmt.Errorf("list Git snapshot: %w", err)
	}
	entries := make([]CodeFile, 0)
	for _, record := range bytes.Split(output, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		header, pathBytes, found := bytes.Cut(record, []byte{'\t'})
		fields := bytes.Fields(header)
		if !found || len(fields) != 4 || string(fields[1]) != "blob" {
			continue
		}
		size, parseErr := strconv.ParseInt(string(fields[3]), 10, 64)
		if parseErr != nil || !utf8.Valid(pathBytes) {
			continue
		}
		entries = append(entries, CodeFile{Path: string(pathBytes), Size: size, ObjectID: string(fields[2])})
	}
	return revision, entries, nil
}

func (provider *GitWorktree) ReadAttemptCode(ctx context.Context, taskID string, request AttemptRequest, path string, offset int64, limit int) (CodeFileChunk, error) {
	if err := validateCodeReference(taskID, request); err != nil || !validRelativeFilePath(path) || offset < 0 || limit <= 0 {
		return CodeFileChunk{}, errors.New("invalid code file request")
	}
	revision, entries, err := provider.ListAttemptCode(ctx, taskID, request)
	if err != nil {
		return CodeFileChunk{}, err
	}
	var selected *CodeFile
	for index := range entries {
		if entries[index].Path == path {
			selected = &entries[index]
			break
		}
	}
	if selected == nil || offset > selected.Size {
		return CodeFileChunk{}, os.ErrNotExist
	}
	command := provider.gitCommand(ctx, "-C", provider.config.Repository, "cat-file", "blob", selected.ObjectID)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return CodeFileChunk{}, err
	}
	if err := command.Start(); err != nil {
		return CodeFileChunk{}, err
	}
	if offset > 0 {
		if _, err := io.CopyN(io.Discard, stdout, offset); err != nil {
			_ = command.Wait()
			return CodeFileChunk{}, err
		}
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, int64(limit)))
	if readErr != nil {
		_ = command.Wait()
		return CodeFileChunk{}, readErr
	}
	if _, err := io.Copy(io.Discard, stdout); err != nil {
		_ = command.Wait()
		return CodeFileChunk{}, err
	}
	if err := command.Wait(); err != nil {
		return CodeFileChunk{}, err
	}
	next := offset + int64(len(data))
	return CodeFileChunk{Path: path, Revision: revision, ObjectID: selected.ObjectID, Size: selected.Size, Data: data, Offset: offset, NextOffset: next, Done: next == selected.Size}, nil
}

func snapshotRef(taskID string, request AttemptRequest) string {
	return snapshotRefPrefix + taskID + "/" + request.WorkNodeID + "/" + request.AttemptID
}

// ExportTaskGitBundle writes the Task branch and frozen attempt refs as a Git
// bundle. A bundle contains the reachable Git objects, so restore never trusts
// a caller supplied filesystem checkout.
func (provider *GitWorktree) ExportTaskGitBundle(ctx context.Context, sandbox Sandbox, writer io.Writer) error {
	if writer == nil || validateTaskID(sandbox.TaskID) != nil {
		return errors.New("invalid task Git bundle export")
	}
	provider.mu.Lock()
	task, ok := provider.tasks[sandbox.TaskID]
	provider.mu.Unlock()
	if !ok {
		return errors.New("Git task sandbox is not prepared")
	}
	file, err := os.CreateTemp(task.baseDir, ".fusion-git-*.bundle")
	if err != nil {
		return err
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	defer func() { _ = os.Remove(path) }()
	refs := []string{"refs/heads/" + task.branch}
	refsOutput, refsErr := provider.gitCommand(ctx, "-C", task.repository, "for-each-ref", "--format=%(refname)", snapshotRefPrefix+sandbox.TaskID+"/").Output()
	if refsErr != nil {
		return fmt.Errorf("list task snapshot refs: %w", refsErr)
	}
	for _, ref := range strings.Fields(string(refsOutput)) {
		refs = append(refs, ref)
	}
	args := append([]string{"-C", task.repository, "bundle", "create", path}, refs...)
	command := provider.gitCommand(ctx, args...)
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("create task Git bundle: %w: %s", err, strings.TrimSpace(string(output)))
	}
	input, err := os.Open(path)
	if err != nil {
		return err
	}
	defer input.Close()
	_, err = io.Copy(writer, input)
	return err
}

// ImportTaskGitBundle installs only the archived Task refs. The receiving
// sandbox has already been prepared and owns an empty task branch.
func (provider *GitWorktree) ImportTaskGitBundle(ctx context.Context, sandbox Sandbox, reader io.Reader) error {
	if reader == nil || validateTaskID(sandbox.TaskID) != nil {
		return errors.New("invalid task Git bundle import")
	}
	provider.mu.Lock()
	task, ok := provider.tasks[sandbox.TaskID]
	provider.mu.Unlock()
	if !ok {
		return errors.New("Git task sandbox is not prepared")
	}
	file, err := os.CreateTemp(task.baseDir, ".fusion-git-*.bundle")
	if err != nil {
		return err
	}
	path := file.Name()
	defer func() { _ = os.Remove(path) }()
	if err := copyTaskBundle(ctx, file, reader); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	refspecs := []string{"+refs/heads/" + task.branch + ":refs/heads/" + task.branch, "+" + snapshotRefPrefix + sandbox.TaskID + "/*:" + snapshotRefPrefix + sandbox.TaskID + "/*"}
	args := append([]string{"-C", task.repository, "fetch", path}, refspecs...)
	if output, err := provider.gitCommand(ctx, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("import task Git bundle: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

var _ TaskGitArchiveStore = (*GitWorktree)(nil)

func validateCodeReference(taskID string, request AttemptRequest) error {
	if err := validateTaskID(taskID); err != nil {
		return err
	}
	if err := validateTaskID(request.WorkNodeID); err != nil {
		return err
	}
	return validateTaskID(request.AttemptID)
}

func validRelativeFilePath(path string) bool {
	cleaned := filepath.Clean(path)
	return path != "" && path == cleaned && cleaned != "." && !filepath.IsAbs(path) && !strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) && !strings.ContainsRune(path, '\x00')
}

func pathWithin(candidate, parent string) bool {
	if !filepath.IsAbs(candidate) || filepath.Clean(candidate) != candidate {
		return false
	}
	relative, err := filepath.Rel(parent, candidate)
	return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func cloneStringMap(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func (provider *GitWorktree) Release(ctx context.Context, sandbox Sandbox) error {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	task, exists := provider.tasks[sandbox.TaskID]
	if !exists {
		return nil
	}
	delete(provider.tasks, sandbox.TaskID)
	var releaseErr error
	for index := len(task.attempts) - 1; index >= 0; index-- {
		attempt := task.attempts[index]
		command := provider.gitCommand(ctx, "-C", task.repository, "worktree", "remove", "--force", attempt.workDir)
		if output, err := command.CombinedOutput(); err != nil {
			releaseErr = errors.Join(releaseErr, fmt.Errorf("remove attempt worktree %s: %w: %s", attempt.workDir, err, strings.TrimSpace(string(output))))
			continue
		}
		command = provider.gitCommand(ctx, "-C", task.repository, "branch", "-D", attempt.branch)
		if output, err := command.CombinedOutput(); err != nil {
			releaseErr = errors.Join(releaseErr, fmt.Errorf("delete attempt branch %s: %w: %s", attempt.branch, err, strings.TrimSpace(string(output))))
		}
	}
	return releaseErr
}

func (provider *GitWorktree) Publish(ctx context.Context, sandbox Sandbox, request PublishRequest) (PublishResult, error) {
	if request.TaskID == "" || request.TaskID != sandbox.TaskID || strings.TrimSpace(request.Token) == "" {
		return PublishResult{}, errors.New("valid task-scoped Git publication request is required")
	}
	if strings.TrimSpace(request.BaseBranch) == "" {
		return PublishResult{}, errors.New("Git publication base branch is required")
	}
	provider.mu.Lock()
	task, exists := provider.tasks[sandbox.TaskID]
	provider.mu.Unlock()
	if !exists {
		return PublishResult{}, errors.New("Git task sandbox is not prepared")
	}
	if task.branch != "fusion/"+sandbox.TaskID {
		return PublishResult{}, errors.New("Git task publication branch is invalid")
	}
	// 主仓库停留在基线分支，成果由 Attempt 推进任务分支；校验和推送必须使用同一提交。
	output, err := provider.gitCommand(ctx, "-C", task.repository, "rev-parse", "--verify", "refs/heads/"+task.branch+"^{commit}").Output()
	if err != nil {
		return PublishResult{}, fmt.Errorf("resolve Git publication branch: %w", err)
	}
	finalRevision := strings.TrimSpace(string(output))
	if request.FinalRevision != "" && finalRevision != request.FinalRevision {
		return PublishResult{}, errors.New("MR publication final revision no longer matches the task branch")
	}
	if err := requirePublishableDiff(ctx, task.repository, task.baseRevision, finalRevision); err != nil {
		return PublishResult{}, err
	}
	repositoryPath, err := remoteRepositoryPath(ctx, task.repository)
	if err != nil {
		return PublishResult{}, err
	}
	credentialHelperPath, err := provider.prepareGitCredentialHelper(ctx, task.baseDir)
	if err != nil {
		return PublishResult{}, fmt.Errorf("prepare Git publication credential helper: %w", err)
	}
	defer func() { _ = os.Remove(credentialHelperPath) }()
	command := provider.gitCommand(ctx, "-c", "credential.helper=", "-c", "credential.helper="+gitCredentialHelperCommand(credentialHelperPath), "-c", "core.askpass=", "-C", task.repository, "push", "--force-with-lease", "origin", finalRevision+":refs/heads/"+task.branch)
	command.Env = append(withoutInheritedProxy(os.Environ()), "GIT_ASKPASS=", "SSH_ASKPASS=", "GIT_TERMINAL_PROMPT=0", "FUSION_PUBLISH_TOKEN="+request.Token)
	if proxyURL := publicationProxyURL(request); proxyURL != "" {
		command.Env = append(command.Env, "HTTPS_PROXY="+proxyURL, "https_proxy="+proxyURL)
	}
	if output, err := command.CombinedOutput(); err != nil {
		return PublishResult{}, fmt.Errorf("push Git task branch: %w: %s", err, strings.TrimSpace(string(output)))
	}
	var number int
	var mergeRequestURL string
	switch request.Provider {
	case "github":
		parts := strings.Split(repositoryPath, "/")
		if len(parts) != 2 {
			return PublishResult{}, errors.New("GitHub origin must identify one owner and repository")
		}
		number, mergeRequestURL, err = provider.createGitHubPullRequest(ctx, request, parts[0], parts[1], task.branch)
	case "gitlab":
		number, mergeRequestURL, err = provider.createGitLabMergeRequest(ctx, request, repositoryPath, task.branch)
	default:
		return PublishResult{}, errors.New("unsupported Git publication provider")
	}
	if err != nil {
		return PublishResult{}, err
	}
	return PublishResult{Provider: request.Provider, Branch: task.branch, URL: mergeRequestURL, Number: number}, nil
}

func (provider *GitWorktree) prepareGitCredentialHelper(ctx context.Context, directory string) (string, error) {
	var path string
	err := func() error {
		file, err := os.CreateTemp(directory, ".git-publication-credentials-*")
		if err != nil {
			return err
		}
		path = file.Name()
		_, writeErr := file.WriteString(`case "$1" in
get) printf 'username=x-access-token\npassword=%s\n' "$FUSION_PUBLISH_TOKEN" ;;
esac
`)
		return errors.Join(writeErr, file.Close())
	}()
	if err != nil && path != "" {
		err = errors.Join(err, os.Remove(path))
	}
	return path, err
}

// Git只为!credential.helper调用shell；路径整体引用，令牌只从子进程环境读取。
func gitCredentialHelperCommand(path string) string {
	return "!/bin/sh '" + strings.ReplaceAll(path, "'", "'\\''") + "'"
}

func requirePublishableDiff(ctx context.Context, repository, baseRevision, finalRevision string) error {
	if baseRevision == "" || finalRevision == "" {
		return errors.New("Git publication requires resolved base and task branch revisions")
	}
	command := gitCommand(ctx, "-C", repository, "diff", "--quiet", baseRevision+"..."+finalRevision, "--")
	err := command.Run()
	if err == nil {
		return errors.New("MR publication requires a non-empty diff")
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) && exitError.ExitCode() == 1 {
		return nil
	}
	return fmt.Errorf("inspect MR publication diff: %w", err)
}

func remoteRepositoryPath(ctx context.Context, repositoryPath string) (string, error) {
	output, err := gitCommand(ctx, "-C", repositoryPath, "remote", "get-url", "origin").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("resolve Git origin: %w", err)
	}
	parsed, err := url.Parse(strings.TrimSpace(string(output)))
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" || parsed.User != nil {
		return "", errors.New("automatic merge requests require an HTTPS Git origin")
	}
	parts := strings.Split(strings.Trim(strings.TrimSuffix(parsed.Path, ".git"), "/"), "/")
	if len(parts) < 2 {
		return "", errors.New("Git origin must identify a namespace and repository")
	}
	return strings.Join(parts, "/"), nil
}

func publicationProxyURL(request PublishRequest) string {
	if strings.TrimSpace(request.ProxyAddress) == "" {
		return ""
	}
	proxy := &url.URL{Scheme: "http", Host: request.ProxyAddress}
	if request.ProxyUser != "" || request.ProxyToken != "" {
		proxy.User = url.UserPassword(request.ProxyUser, request.ProxyToken)
	}
	return proxy.String()
}

func withoutInheritedProxy(environment []string) []string {
	filtered := make([]string, 0, len(environment))
	for _, binding := range environment {
		name, _, _ := strings.Cut(binding, "=")
		switch strings.ToUpper(name) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY":
			continue
		}
		filtered = append(filtered, binding)
	}
	return filtered
}

func (provider *GitWorktree) createGitHubPullRequest(ctx context.Context, request PublishRequest, owner, repository, branch string) (int, string, error) {
	client, err := publicationHTTPClient(request)
	if err != nil {
		return 0, "", err
	}
	body, err := json.Marshal(map[string]string{
		"title": request.Title,
		"head":  branch,
		"base":  request.BaseBranch,
		"body":  publicationBody(request),
	})
	if err != nil {
		return 0, "", err
	}
	apiBaseURL := request.APIBaseURL
	if strings.TrimSpace(apiBaseURL) == "" {
		apiBaseURL = provider.config.GitHubAPIBaseURL
	}
	endpoint := strings.TrimSuffix(apiBaseURL, "/") + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repository) + "/pulls"
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	httpRequest.Header.Set("Authorization", "Bearer "+request.Token)
	httpRequest.Header.Set("Accept", "application/vnd.github+json")
	httpRequest.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := client.Do(httpRequest)
	if err != nil {
		return 0, "", fmt.Errorf("create GitHub merge request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnprocessableEntity {
		return findExistingGitHubPullRequest(ctx, client, endpoint, request, owner, branch)
	}
	if response.StatusCode != http.StatusCreated {
		return 0, "", fmt.Errorf("create GitHub merge request returned %s", response.Status)
	}
	var result struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil || result.Number <= 0 || result.HTMLURL == "" {
		return 0, "", errors.New("GitHub merge request response is invalid")
	}
	return result.Number, result.HTMLURL, nil
}

func (provider *GitWorktree) createGitLabMergeRequest(ctx context.Context, request PublishRequest, repositoryPath, branch string) (int, string, error) {
	client, err := publicationHTTPClient(request)
	if err != nil {
		return 0, "", err
	}
	values := url.Values{"source_branch": {branch}, "target_branch": {request.BaseBranch}, "title": {request.Title}, "description": {publicationBody(request)}}
	endpoint := strings.TrimSuffix(request.APIBaseURL, "/") + "/projects/" + url.PathEscape(repositoryPath) + "/merge_requests"
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return 0, "", err
	}
	httpRequest.Header.Set("PRIVATE-TOKEN", request.Token)
	httpRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.Do(httpRequest)
	if err != nil {
		return 0, "", fmt.Errorf("create GitLab merge request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusConflict || response.StatusCode == http.StatusBadRequest {
		return findExistingGitLabMergeRequest(ctx, client, endpoint, request, branch)
	}
	if response.StatusCode != http.StatusCreated {
		return 0, "", fmt.Errorf("create GitLab merge request returned %s", response.Status)
	}
	var result struct {
		IID    int    `json:"iid"`
		WebURL string `json:"web_url"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil || result.IID <= 0 || result.WebURL == "" {
		return 0, "", errors.New("GitLab merge request response is invalid")
	}
	return result.IID, result.WebURL, nil
}

func validateTaskID(taskID string) error {
	if taskID == "" {
		return errors.New("task ID is required")
	}
	if taskID == "." || taskID == ".." || strings.ContainsAny(taskID, `/\\`) {
		return errors.New("task ID must be a single path segment")
	}
	return nil
}

var _ Provider = (*GitWorktree)(nil)
var _ AttemptCodeStore = (*GitWorktree)(nil)
var _ TaskPublisher = (*GitWorktree)(nil)
