package project

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func threadWorkspaceFixture(t *testing.T, names ...string) (*ThreadWorkspace, api.Thread) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projectRoot, err := DevelopmentProjectRootResolver(root)(t.Context(), "workspace-1", "project-1", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"inputs", "repositories", "artifacts"} {
		if err = os.MkdirAll(filepath.Join(projectRoot, scope), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	thread := api.Thread{ID: "thread-one", WorkspaceID: "workspace-1", ProjectID: "project-1", ParentConversationID: "parent", Name: "project-1--thread-one", State: api.ThreadActive, Context: api.ProjectContext{Project: api.Project{ID: "project-1", WorkspaceID: "workspace-1", UserID: "user-1", RootPath: projectRoot, Name: "项目", Instructions: "冻结约定", Revision: 1}}}
	for _, name := range names {
		directory := filepath.Join(projectRoot, "repositories", name)
		if err = os.MkdirAll(directory, 0o750); err != nil {
			t.Fatal(err)
		}
		runGit(t, directory, "init")
		runGit(t, directory, "config", "user.name", "Test")
		runGit(t, directory, "config", "user.email", "test@example.invalid")
		writeRepoFile(t, directory, "hello.txt", "original\n")
		runGit(t, directory, "add", "hello.txt")
		runGit(t, directory, "commit", "-m", "initial")
		thread.Repositories = append(thread.Repositories, api.ThreadRepository{Path: name})
	}
	writeRepoFile(t, filepath.Join(projectRoot, "inputs"), "brief.md", "frozen brief")
	return NewThreadWorkspace(root), thread
}

func preparedThread(t *testing.T, workspace *ThreadWorkspace, thread api.Thread) api.Thread {
	t.Helper()
	prepared, err := workspace.Prepare(t.Context(), thread)
	if err != nil {
		t.Fatal(err)
	}
	return prepared
}

func TestThreadWorkspaceCreatesRealIsolatedWorktreesAndFrozenInputs(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a", "repo-b")
	first := preparedThread(t, workspace, seed)
	seed.ID, seed.Name = "thread-two", "project-1--thread-two"
	second := preparedThread(t, workspace, seed)
	for index, repo := range first.Repositories {
		if repo.WorktreePath == second.Repositories[index].WorktreePath || repo.Head == "" {
			t.Fatal("worktrees are not isolated")
		}
		reader, err := newTrustedRepositoryReader(t.Context(), repo.WorktreePath, workspace.root)
		if err != nil {
			t.Fatal(err)
		}
		branch, err := reader.Run(t.Context(), "symbolic-ref", "--quiet", "--short", "HEAD")
		_ = reader.Close()
		if err != nil || strings.TrimSpace(string(branch)) != "skybot/"+first.Name {
			t.Fatalf("branch=%s %v", branch, err)
		}
		content, err := os.ReadFile(filepath.Join(repo.WorktreePath, "hello.txt"))
		if err != nil || string(content) != "original\n" {
			t.Fatalf("checkout=%s %v", content, err)
		}
	}
	writeRepoFile(t, first.Repositories[0].WorktreePath, "hello.txt", "first thread")
	content, _ := os.ReadFile(filepath.Join(second.Repositories[0].WorktreePath, "hello.txt"))
	if string(content) != "original\n" {
		t.Fatal("other thread changed")
	}
	writeRepoFile(t, filepath.Join(seed.Context.Project.RootPath, "inputs"), "brief.md", "later brief")
	first = preparedThread(t, NewThreadWorkspace(workspace.root), first)
	content, _ = os.ReadFile(filepath.Join(first.RootPath, "inputs", "brief.md"))
	if string(content) != "frozen brief" {
		t.Fatal("inputs drifted")
	}
}

func TestThreadWorkspaceDirtyPreflightPrecedesAllRemovalAndPreservesHistory(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a", "repo-b")
	thread := preparedThread(t, workspace, seed)
	writeRepoFile(t, thread.Repositories[1].WorktreePath, "hello.txt", "modified\n")
	writeRepoFile(t, thread.Repositories[0].WorktreePath, "untracked.txt", "new\n")
	writeRepoFile(t, filepath.Join(thread.RootPath, "artifacts"), "result.md", "成果")
	if _, err := workspace.Cleanup(t.Context(), thread, false); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("dirty cleanup=%v", err)
	}
	for _, repo := range thread.Repositories {
		if _, err := os.Stat(repo.WorktreePath); err != nil {
			t.Fatal("preflight removed a worktree")
		}
	}
	cleaned, err := workspace.Cleanup(t.Context(), thread, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range thread.Repositories {
		if _, err = os.Stat(repo.WorktreePath); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("worktree still exists")
		}
		runGit(t, workspace.sourceRepository(thread, repo), "show-ref", "--verify", "refs/heads/skybot/"+thread.Name)
	}
	content, err := os.ReadFile(filepath.Join(cleaned.RootPath, "repositories", "repo-b", "hello.txt"))
	if err != nil || string(content) != "modified\n" {
		t.Fatalf("archive=%s %v", content, err)
	}
	content, err = os.ReadFile(filepath.Join(cleaned.RootPath, "artifacts", "result.md"))
	if err != nil || string(content) != "成果" {
		t.Fatalf("artifact=%s %v", content, err)
	}
	archive, err := workspace.readRepositoryArchive(cleaned, "repo-b")
	if err != nil || archive.Diffs["hello.txt"].Original != "original\n" || archive.Diffs["hello.txt"].Modified != "modified\n" {
		t.Fatalf("diff=%+v %v", archive, err)
	}
	if _, err = NewThreadWorkspace(workspace.root).Cleanup(t.Context(), cleaned, true); err != nil {
		t.Fatalf("cleanup replay=%v", err)
	}
}

func TestThreadWorkspaceNoRepositoryStillHasPersistentInputsAndArtifacts(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	thread := preparedThread(t, workspace, seed)
	writeRepoFile(t, filepath.Join(thread.RootPath, "inputs"), "upload.bin", string([]byte{0, 1, 255}))
	writeRepoFile(t, filepath.Join(thread.RootPath, "artifacts"), "result.md", "结果")
	cleaned, err := workspace.Cleanup(t.Context(), thread, false)
	if err != nil {
		t.Fatal(err)
	}
	bytes, err := os.ReadFile(filepath.Join(cleaned.RootPath, "inputs", "upload.bin"))
	if err != nil || string(bytes) != string([]byte{0, 1, 255}) {
		t.Fatalf("bytes=%v %v", bytes, err)
	}
}

type threadStoreFixture struct{ threads map[string]api.Thread }

func (s *threadStoreFixture) Thread(_ context.Context, workspace, id string) (api.Thread, error) {
	thread, ok := s.threads[id]
	if !ok || workspace != thread.WorkspaceID {
		return api.Thread{}, conversations.ErrNotFound
	}
	return thread, nil
}

func (s *threadStoreFixture) Binding(ctx context.Context, workspace, id string) (api.Conversation, error) {
	thread, err := s.Thread(ctx, workspace, id)
	return api.Conversation{ID: thread.ID, WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID}, err
}

func (s *threadStoreFixture) ProjectContext(_ context.Context, _, _ string) (api.ProjectContext, error) {
	return api.ProjectContext{}, errors.New("thread resolver must not read mutable project context")
}

func TestThreadWorkspaceAPIsReadOnlyArchiveAndRejectFrozenClone(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	store := &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}
	handler := WithThreadWorkspaces(NewProjectSessionWorkspaceHandler(workspace.root, "user-1", ProjectDirectoryResolverForStore(store, workspace.root)), store, workspace)
	writeRepoFile(t, thread.Repositories[0].WorktreePath, "hello.txt", "new text")
	target := "/internal/v1/session-workspaces/repository-diff?workspaceId=workspace-1&conversationId=thread-one&repository=repo-a&path=hello.txt"
	var diff sessionRepositoryDiffResponse
	decodeRepositoryResponse(t, serveRepository(t, handler, target), &diff)
	if diff.Modified != "new text" {
		t.Fatal(diff)
	}
	assertThreadPostRejected(t, handler, "/clone", thread)
	thread, err := workspace.Cleanup(t.Context(), thread, true)
	if err != nil {
		t.Fatal(err)
	}
	thread.State = api.ThreadCleaned
	store.threads[thread.ID] = thread
	decodeRepositoryResponse(t, serveRepository(t, handler, target), &diff)
	if diff.Original != "original\n" || diff.Modified != "new text" {
		t.Fatal(diff)
	}
	for _, route := range []string{"/prepare", "/file-edit", "/material-import", "/edit-control/acquire", "/edit-control/renew", "/file-edit-reconcile"} {
		assertThreadPostRejected(t, handler, route, thread)
	}
	if _, err = ThreadExecutionRootResolver(store, workspace.root)(t.Context(), thread.WorkspaceID, thread.ID, ""); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("cleaned execution=%v", err)
	}
}

func assertThreadPostRejected(t *testing.T, handler http.Handler, route string, thread api.Thread) {
	t.Helper()
	body, _ := json.Marshal(sessionWorkspaceRequest{WorkspaceID: thread.WorkspaceID, ConversationID: thread.ID})
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces"+route)
	request.Body = io.NopCloser(strings.NewReader(string(body)))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("%s status=%d %s", route, recorder.Code, recorder.Body.String())
	}
}

func TestThreadWorkspaceInheritsUpstreamBaselineAndMountsArtifacts(t *testing.T) {
	t.Parallel()
	workspace, upSeed := threadWorkspaceFixture(t, "repo-a")
	upPrepared := preparedThread(t, workspace, upSeed)
	// 上游 Thread 在独立分支提交改动并输出 artifacts 文件
	writeRepoFile(t, upPrepared.Repositories[0].WorktreePath, "feature.txt", "from-upstream\n")
	runGit(t, upPrepared.Repositories[0].WorktreePath, "add", "feature.txt")
	runGit(t, upPrepared.Repositories[0].WorktreePath, "commit", "-m", "upstream feature")
	upHeadReader, err := newTrustedRepositoryReader(t.Context(), upPrepared.Repositories[0].WorktreePath, workspace.root)
	if err != nil {
		t.Fatal(err)
	}
	upHeadBytes, err := upHeadReader.Run(t.Context(), "rev-parse", "--verify", "HEAD")
	_ = upHeadReader.Close()
	if err != nil {
		t.Fatal(err)
	}
	upHead := strings.TrimSpace(string(upHeadBytes))
	writeRepoFile(t, filepath.Join(upPrepared.RootPath, "artifacts"), "report.md", "upstream-artifact")

	downSeed := upSeed
	downSeed.ID = "thread-two"
	downSeed.Name = "project-1--thread-two"
	downSeed.Repositories = []api.ThreadRepository{{Path: "repo-a"}}
	downSeed.UpstreamDeliveries = []api.ThreadUpstreamDelivery{{
		WorkItemID:  "work-up",
		ThreadID:    upPrepared.ID,
		Title:       "上游任务",
		DeliveryID:  "del-1",
		InheritBase: true,
		Repositories: []api.ThreadRepository{{
			Path:   "repo-a",
			Name:   "repo-a",
			Branch: upPrepared.Repositories[0].Branch,
			Head:   upHead,
		}},
	}}
	downPrepared := preparedThread(t, workspace, downSeed)
	if downPrepared.Repositories[0].Head != upHead || downPrepared.Repositories[0].BaseBranch != upPrepared.Repositories[0].Branch {
		t.Fatalf("expected inherited head=%s branch=%s, got %+v", upHead, upPrepared.Repositories[0].Branch, downPrepared.Repositories[0])
	}
	featureContent, err := os.ReadFile(filepath.Join(downPrepared.Repositories[0].WorktreePath, "feature.txt"))
	if err != nil || string(featureContent) != "from-upstream\n" {
		t.Fatalf("downstream worktree missing upstream commit content: %q err=%v", featureContent, err)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(downPrepared.RootPath, "inputs", "upstream-dependencies.json"))
	if err != nil || !strings.Contains(string(manifestBytes), "work-up") {
		t.Fatalf("missing upstream-dependencies.json: %s err=%v", manifestBytes, err)
	}
	artifactCopy, err := os.ReadFile(filepath.Join(downPrepared.RootPath, "inputs", "upstream", "work-up", "report.md"))
	if err != nil || string(artifactCopy) != "upstream-artifact" {
		t.Fatalf("missing upstream artifact copy: %q err=%v", artifactCopy, err)
	}

	// 若继承的 commit OID 在对象库中不存在，必须以 ErrConflict 拒绝，不能静默回退 main
	badSeed := upSeed
	badSeed.ID = "thread-bad-upstream"
	badSeed.Name = "project-1--thread-bad"
	badSeed.Repositories = []api.ThreadRepository{{Path: "repo-a"}}
	badSeed.UpstreamDeliveries = []api.ThreadUpstreamDelivery{{
		WorkItemID:  "work-up",
		ThreadID:    upPrepared.ID,
		InheritBase: true,
		Repositories: []api.ThreadRepository{{
			Path: "repo-a",
			Name: "repo-a",
			Head: strings.Repeat("0", 40),
		}},
	}}
	if _, err := workspace.Prepare(t.Context(), badSeed); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("expected ErrConflict for unreachable upstream head, got %v", err)
	}
}
