package sandboxprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestGitWorktreeArchivesOnlyTaskGitRefs(t *testing.T) {
	t.Parallel()
	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")
	baseDir := filepath.Join(t.TempDir(), "sandboxes")
	source := NewGitWorktree(GitWorktreeConfig{BaseDir: baseDir, Repository: repository})
	sandbox, err := source.Prepare(t.Context(), Request{TaskID: "task-archive", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	workDir, err := source.PrepareAttempt(t.Context(), sandbox, AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "restored.txt"), []byte("archived"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := source.SnapshotAttempt(t.Context(), sandbox, AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"}, workDir); err != nil {
		t.Fatal(err)
	}
	var bundle bytes.Buffer
	if err := source.ExportTaskGitBundle(t.Context(), sandbox, &bundle); err != nil {
		t.Fatal(err)
	}

	destinationRepository := filepath.Join(t.TempDir(), "destination-repository")
	runGit(t, "", "clone", repository, destinationRepository)
	destination := NewGitWorktree(GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "destination-sandboxes"), Repository: destinationRepository})
	destinationSandbox, err := destination.Prepare(t.Context(), Request{TaskID: "task-archive", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := destination.ImportTaskGitBundle(t.Context(), destinationSandbox, bytes.NewReader(bundle.Bytes())); err != nil {
		t.Fatal(err)
	}
	if _, files, err := destination.ListAttemptCode(t.Context(), "task-archive", AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"}); err != nil || len(files) == 0 {
		t.Fatalf("restored snapshot files=%#v err=%v", files, err)
	}
	if _, err := destination.RestoreAttempt(t.Context(), destinationSandbox, AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"}, "unrelated"); err == nil {
		t.Fatal("restored an attempt from an unrelated revision")
	}
	if _, err := destination.RestoreAttempt(t.Context(), destinationSandbox, AttemptRequest{WorkNodeID: "../outside", AttemptID: "attempt-1"}, ""); err == nil {
		t.Fatal("restored an attempt outside its task")
	}
	revision, _, err := destination.ListAttemptCode(t.Context(), "task-archive", AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"})
	if err != nil {
		t.Fatal(err)
	}
	restoredDir, err := destination.RestoreAttempt(t.Context(), destinationSandbox, AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"}, revision)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(restoredDir, "restored.txt")); err != nil || string(data) != "archived" {
		t.Fatalf("frozen attempt content = %q, %v", data, err)
	}
}

func TestWithoutInheritedProxyRemovesUpperAndLowerCaseBindings(t *testing.T) {
	t.Parallel()
	filtered := withoutInheritedProxy([]string{"PATH=/bin", "HTTP_PROXY=http://control-plane", "https_proxy=http://control-plane", "All_Proxy=socks5://control-plane", "no_proxy=*", "CUSTOM=value"})
	if got := strings.Join(filtered, "\n"); got != "PATH=/bin\nCUSTOM=value" {
		t.Fatalf("filtered environment = %q", got)
	}
}

func TestGitWorktreePrepareCreatesIsolatedTaskBranch(t *testing.T) {
	t.Parallel()

	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")

	provider := NewGitWorktree(GitWorktreeConfig{
		BaseDir:    filepath.Join(t.TempDir(), "sandboxes"),
		Repository: repository,
	})
	sandbox, err := provider.Prepare(context.Background(), Request{TaskID: "task-000001", BaseBranch: "main"})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if sandbox.ID != "git-worktree:task-000001" {
		t.Fatalf("sandbox ID = %q", sandbox.ID)
	}
	workDir, err := provider.PrepareAttempt(context.Background(), sandbox, AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"})
	if err != nil {
		t.Fatalf("prepare attempt: %v", err)
	}
	if sandbox.RootDir == "" || workDir == "" || sandbox.RootDir == workDir {
		t.Fatalf("runtime and code directories are not isolated: %+v", sandbox)
	}
	if got := strings.TrimSpace(runGit(t, workDir, "branch", "--show-current")); got != "fusion-attempts/task-000001/code/attempt-1" {
		t.Fatalf("worktree branch = %q", got)
	}
	if _, err := os.Stat(filepath.Join(workDir, "README.md")); err != nil {
		t.Fatalf("worktree does not contain repository files: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sandbox.RootDir, "README.md")); !os.IsNotExist(err) {
		t.Fatalf("runtime directory unexpectedly contains repository files: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "DELIVERED.md"), []byte("# delivered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := provider.PromoteAttempt(context.Background(), sandbox, AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"}, workDir); err != nil {
		t.Fatalf("promote attempt: %v", err)
	}
	reviewDir, err := provider.PrepareAttempt(context.Background(), sandbox, AttemptRequest{WorkNodeID: "review", AttemptID: "attempt-1"})
	if err != nil {
		t.Fatalf("prepare dependent review: %v", err)
	}
	if content, err := os.ReadFile(filepath.Join(reviewDir, "DELIVERED.md")); err != nil || string(content) != "# delivered\n" {
		t.Fatalf("dependent stage did not inherit promoted change: %q, %v", content, err)
	}
}

func TestGitWorktreePromoteAttemptRejectsStaleParallelAttempt(t *testing.T) {
	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")

	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "sandboxes"), Repository: repository})
	sandbox, err := provider.Prepare(t.Context(), Request{TaskID: "task-cas", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	first := AttemptRequest{WorkNodeID: "implement", AttemptID: "attempt-1"}
	second := AttemptRequest{WorkNodeID: "review", AttemptID: "attempt-1"}
	firstDir, err := provider.PrepareAttempt(t.Context(), sandbox, first)
	if err != nil {
		t.Fatal(err)
	}
	secondDir, err := provider.PrepareAttempt(t.Context(), sandbox, second)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(firstDir, "FIRST.md"), []byte("first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secondDir, "SECOND.md"), []byte("second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := provider.PromoteAttempt(t.Context(), sandbox, first, firstDir); err != nil {
		t.Fatalf("promote first attempt: %v", err)
	}
	firstRevision := strings.TrimSpace(runGit(t, repository, "rev-parse", "refs/heads/fusion/task-cas"))
	if err := provider.PromoteAttempt(t.Context(), sandbox, second, secondDir); err == nil {
		t.Fatal("stale parallel attempt overwrote the promoted task branch")
	}
	if got := strings.TrimSpace(runGit(t, repository, "rev-parse", "refs/heads/fusion/task-cas")); got != firstRevision {
		t.Fatalf("task branch revision = %q, want preserved %q", got, firstRevision)
	}
	if content, err := runGitOutput(repository, "show", "fusion/task-cas:FIRST.md"); err != nil || content != "first\n" {
		t.Fatalf("first promoted file = %q, %v", content, err)
	}
	if _, err := runGitOutput(repository, "show", "fusion/task-cas:SECOND.md"); err == nil {
		t.Fatal("stale attempt content reached task branch")
	}
}

func TestGitWorktreePromoteAttemptAllowsSerialSuccessorAndIdempotentRetry(t *testing.T) {
	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")

	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "sandboxes"), Repository: repository})
	sandbox, err := provider.Prepare(t.Context(), Request{TaskID: "task-serial", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	first := AttemptRequest{WorkNodeID: "implement", AttemptID: "attempt-1"}
	firstDir, err := provider.PrepareAttempt(t.Context(), sandbox, first)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(firstDir, "IMPLEMENT.md"), []byte("implemented\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := provider.PromoteAttempt(t.Context(), sandbox, first, firstDir); err != nil {
		t.Fatal(err)
	}
	if err := provider.PromoteAttempt(t.Context(), sandbox, first, firstDir); err != nil {
		t.Fatalf("same revision retry must be idempotent: %v", err)
	}

	second := AttemptRequest{WorkNodeID: "deliver", AttemptID: "attempt-1"}
	secondDir, err := provider.PrepareAttempt(t.Context(), sandbox, second)
	if err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(secondDir, "IMPLEMENT.md")); err != nil || string(content) != "implemented\n" {
		t.Fatalf("serial successor did not inherit promoted code: %q, %v", content, err)
	}
	if err := os.WriteFile(filepath.Join(secondDir, "DELIVER.md"), []byte("delivered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := provider.PromoteAttempt(t.Context(), sandbox, second, secondDir); err != nil {
		t.Fatalf("promote serial successor: %v", err)
	}
	if content, err := runGitOutput(repository, "show", "fusion/task-serial:IMPLEMENT.md"); err != nil || content != "implemented\n" {
		t.Fatalf("implementation after successor = %q, %v", content, err)
	}
	if content, err := runGitOutput(repository, "show", "fusion/task-serial:DELIVER.md"); err != nil || content != "delivered\n" {
		t.Fatalf("delivery after successor = %q, %v", content, err)
	}
}

func TestGitWorktreeAttachExistingRebuildsOnlyInMemoryState(t *testing.T) {
	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")
	config := GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "sandboxes"), Repository: repository}
	request := Request{TaskID: "task-reattach", BaseBranch: "main"}
	first := NewGitWorktree(config)
	sandbox, err := first.Prepare(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	before := runGit(t, repository, "for-each-ref", "--format=%(refname)", "refs/heads")
	second := NewGitWorktree(config)
	if err := second.AttachExisting(t.Context(), sandbox, request); err != nil {
		t.Fatal(err)
	}
	after := runGit(t, repository, "for-each-ref", "--format=%(refname)", "refs/heads")
	if after != before {
		t.Fatalf("AttachExisting mutated Git refs:\nbefore=%s\nafter=%s", before, after)
	}
	if _, err := second.PrepareAttempt(t.Context(), sandbox, AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"}); err != nil {
		t.Fatalf("attached provider could not create next attempt: %v", err)
	}
}

func TestGitWorktreePrepareRejectsFrozenRevisionWithoutNamedBranch(t *testing.T) {
	t.Parallel()

	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")
	baseRevision := strings.TrimSpace(runGit(t, repository, "rev-parse", "HEAD"))
	runGit(t, repository, "checkout", "--detach", baseRevision)
	runGit(t, repository, "update-ref", "-d", "refs/heads/main")

	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "sandboxes"), Repository: repository})
	_, err := provider.Prepare(t.Context(), Request{TaskID: "task-frozen", BaseBranch: "main", BaseRevision: baseRevision})
	if err == nil {
		t.Fatal("a frozen SHA must not substitute for the requested branch")
	}
}

func TestGitWorktreePrepareFallsBackToOriginBranch(t *testing.T) {
	t.Parallel()

	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")
	baseRevision := strings.TrimSpace(runGit(t, repository, "rev-parse", "HEAD"))
	runGit(t, repository, "update-ref", "refs/remotes/origin/main", baseRevision)
	runGit(t, repository, "checkout", "--detach", baseRevision)
	runGit(t, repository, "update-ref", "-d", "refs/heads/main")

	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "sandboxes"), Repository: repository})
	sandbox, err := provider.Prepare(t.Context(), Request{TaskID: "task-origin", BaseBranch: "main"})
	if err != nil {
		t.Fatalf("prepare from origin tracking branch: %v", err)
	}
	workDir, err := provider.PrepareAttempt(t.Context(), sandbox, AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(runGit(t, workDir, "rev-parse", "HEAD")); got != baseRevision {
		t.Fatalf("attempt base revision = %q, want %q", got, baseRevision)
	}
}

func TestGitWorktreePrepareRejectsDetachedHeadWithoutRequestedBranch(t *testing.T) {
	t.Parallel()

	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")
	baseRevision := strings.TrimSpace(runGit(t, repository, "rev-parse", "HEAD"))
	runGit(t, repository, "checkout", "--detach", baseRevision)
	runGit(t, repository, "update-ref", "-d", "refs/heads/main")

	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "sandboxes"), Repository: repository})
	_, err := provider.Prepare(t.Context(), Request{TaskID: "task-detached", BaseBranch: "main"})
	if err == nil {
		t.Fatal("missing requested branch must not fall back to HEAD")
	}
}

func TestGitWorktreePrepareAttemptIsolatesParallelStages(t *testing.T) {
	t.Parallel()

	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")
	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "sandboxes"), Repository: repository})
	sandbox, err := provider.Prepare(context.Background(), Request{TaskID: "task-parallel", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		stage string
		path  string
		err   error
	}
	results := make(chan result, 2)
	var group sync.WaitGroup
	for _, stage := range []string{"code", "review"} {
		stage := stage
		group.Add(1)
		go func() {
			defer group.Done()
			path, err := provider.PrepareAttempt(context.Background(), sandbox, AttemptRequest{WorkNodeID: stage, AttemptID: "attempt-1"})
			results <- result{stage: stage, path: path, err: err}
		}()
	}
	group.Wait()
	close(results)
	paths := make(map[string]string)
	for result := range results {
		if result.err != nil {
			t.Fatalf("prepare %s: %v", result.stage, result.err)
		}
		paths[result.stage] = result.path
		wantBranch := "fusion-attempts/task-parallel/" + result.stage + "/attempt-1"
		if got := strings.TrimSpace(runGit(t, result.path, "branch", "--show-current")); got != wantBranch {
			t.Fatalf("%s branch = %q, want %q", result.stage, got, wantBranch)
		}
	}
	if paths["code"] == paths["review"] {
		t.Fatalf("parallel worknodes share worktree %q", paths["code"])
	}
	if err := provider.Release(context.Background(), sandbox); err != nil {
		t.Fatalf("release: %v", err)
	}
	for stage, path := range paths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s worktree still exists after release: %v", stage, err)
		}
		branch := "fusion-attempts/task-parallel/" + stage + "/attempt-1"
		if gitBranchExists(repository, branch) {
			t.Fatalf("attempt branch %q still exists after release", branch)
		}
	}
}

func TestGitWorktreeFreezesAndReadsStageCodeAfterWorktreeRelease(t *testing.T) {
	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")
	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "sandboxes"), Repository: repository})
	sandbox, err := provider.Prepare(t.Context(), Request{TaskID: "task-files", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	attempt := AttemptRequest{WorkNodeID: "code", AttemptID: "attempt-1"}
	workDir, err := provider.PrepareAttempt(t.Context(), sandbox, attempt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("package files\n", 10000)
	if err := os.WriteFile(filepath.Join(workDir, "src/files.go"), []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_AUTHOR_NAME", "Inherited Author")
	t.Setenv("GIT_AUTHOR_EMAIL", "inherited-author@example.test")
	t.Setenv("GIT_COMMITTER_NAME", "Inherited Committer")
	t.Setenv("GIT_COMMITTER_EMAIL", "inherited-committer@example.test")
	revision, err := provider.SnapshotAttempt(t.Context(), sandbox, attempt, workDir)
	if err != nil || len(revision) != 40 {
		t.Fatalf("SnapshotAttempt() = %q, %v", revision, err)
	}
	identity := strings.TrimSpace(runGit(t, repository, "show", "-s", "--format=%an|%ae|%cn|%ce", revision))
	if identity != "fusion-bot|no-reply@skymythos.ai|fusion-bot|no-reply@skymythos.ai" {
		t.Fatalf("snapshot identity = %q", identity)
	}
	if err := provider.Release(t.Context(), sandbox); err != nil {
		t.Fatal(err)
	}
	listedRevision, files, err := provider.ListAttemptCode(t.Context(), "task-files", attempt)
	if err != nil || listedRevision != revision {
		t.Fatalf("ListAttemptCode() revision = %q, files=%#v, err=%v", listedRevision, files, err)
	}
	var found bool
	for _, file := range files {
		if file.Path == "src/files.go" && file.Size == int64(len(want)) {
			found = true
		}
	}
	if !found {
		t.Fatalf("files = %#v, want src/files.go", files)
	}
	var got strings.Builder
	for offset := int64(0); ; {
		chunk, err := provider.ReadAttemptCode(t.Context(), "task-files", attempt, "src/files.go", offset, 4096)
		if err != nil {
			t.Fatal(err)
		}
		got.Write(chunk.Data)
		if chunk.Done {
			break
		}
		offset = chunk.NextOffset
	}
	if got.String() != want {
		t.Fatalf("read length = %d, want %d", got.Len(), len(want))
	}
	if _, err := provider.ReadAttemptCode(t.Context(), "task-files", attempt, "../secret", 0, 10); err == nil {
		t.Fatal("ReadAttemptCode accepted traversal")
	}
	if _, _, err := provider.ListAttemptCode(t.Context(), "other-task", attempt); !os.IsNotExist(err) {
		t.Fatalf("cross-task list error = %v, want not exist", err)
	}
}

func gitBranchExists(repository, branch string) bool {
	command := exec.Command("git", "-C", repository, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return command.Run() == nil
}

func TestGitWorktreeRejectsUnsafeTaskID(t *testing.T) {
	t.Parallel()

	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: t.TempDir(), Repository: t.TempDir()})
	if _, err := provider.Prepare(context.Background(), Request{TaskID: "../escape", BaseBranch: "main"}); err == nil {
		t.Fatal("Prepare accepted an unsafe task ID")
	}
}

func TestGitWorktreeCreatesGitHubPullRequestWithoutPuttingTokenInPayload(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/repos/skymythos/codex-insights/pulls" {
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer publish-secret" {
			t.Fatalf("authorization = %q", request.Header.Get("Authorization"))
		}
		var payload map[string]string
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["head"] != "fusion/task-1" || payload["base"] != "main" || payload["body"] != "Verified delivery" || strings.Contains(strings.Join([]string{payload["title"], payload["body"]}, " "), "publish-secret") {
			t.Fatalf("payload = %#v", payload)
		}
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"number":17,"html_url":"https://github.com/skymythos/codex-insights/pull/17"}`))
	}))
	t.Cleanup(server.Close)
	provider := NewGitWorktree(GitWorktreeConfig{GitHubAPIBaseURL: server.URL})
	number, mergeRequestURL, err := provider.createGitHubPullRequest(t.Context(), PublishRequest{TaskID: "task-1", Title: "Fix tests", Body: "Verified delivery", BaseBranch: "main", Token: "publish-secret"}, "skymythos", "codex-insights", "fusion/task-1")
	if err != nil || number != 17 || mergeRequestURL != "https://github.com/skymythos/codex-insights/pull/17" {
		t.Fatalf("createGitHubPullRequest() = %d, %q, %v", number, mergeRequestURL, err)
	}
}

func TestGitWorktreeCreatesGitLabMergeRequest(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.EscapedPath() != "/projects/platform%2Fservice/merge_requests" {
			t.Fatalf("request = %s %s", request.Method, request.URL.EscapedPath())
		}
		if request.Header.Get("PRIVATE-TOKEN") != "member-token" {
			t.Fatalf("private token = %q", request.Header.Get("PRIVATE-TOKEN"))
		}
		if err := request.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if request.Form.Get("source_branch") != "fusion/task-2" || request.Form.Get("target_branch") != "main" || strings.Contains(request.Form.Encode(), "member-token") {
			t.Fatalf("form = %#v", request.Form)
		}
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"iid":9,"web_url":"https://gitlab.example/platform/service/-/merge_requests/9"}`))
	}))
	t.Cleanup(server.Close)
	provider := NewGitWorktree(GitWorktreeConfig{})
	number, mergeRequestURL, err := provider.createGitLabMergeRequest(t.Context(), PublishRequest{TaskID: "task-2", Title: "Deliver", BaseBranch: "main", Token: "member-token", APIBaseURL: server.URL}, "platform/service", "fusion/task-2")
	if err != nil || number != 9 || mergeRequestURL != "https://gitlab.example/platform/service/-/merge_requests/9" {
		t.Fatalf("createGitLabMergeRequest() = %d, %q, %v", number, mergeRequestURL, err)
	}
}

func runGit(t *testing.T, directory string, arguments ...string) string {
	t.Helper()
	command := exec.Command("git", arguments...)
	if directory != "" {
		command.Dir = directory
	}
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(arguments, " "), err, output)
	}
	return string(output)
}

func runGitOutput(directory string, arguments ...string) (string, error) {
	command := exec.Command("git", arguments...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	return string(output), err
}
