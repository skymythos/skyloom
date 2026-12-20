package application

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

type projectThreadSeed struct {
	Project       api.Project
	Main          workspaceagent.Conversation
	First, Second api.Thread
}

func TestProjectThreadsHTTPRunnerWorkspaceIntegration(t *testing.T) {
	f := newProjectThreadRunnerFixture(t)
	seed := f.seed()
	f.assertIsolation(seed)
	f.assertFrozenContext(&seed)
	f.assertActualThreadExecution(seed.First)
	f.assertFileWriteSourceGuards(seed.First, seed.Second)
	f.assertCleanupAndArchive(seed)
	f.stop()
	f.start()
	thread := f.thread(seed.Project.ID, seed.First.ID)
	if thread.State != api.ThreadCleaned || thread.ReviewStatus != api.ThreadReviewPending {
		t.Fatalf("restart thread %+v", thread)
	}
	if got := f.readFile(thread.ID, "inputs", "thread-note.md"); string(got) != "属于实现 Thread 的资料" {
		t.Fatalf("restart input %q", got)
	}
	f.request(http.MethodPost, "send", map[string]any{"workspaceId": "workspace", "conversationId": thread.ID, "text": "不允许恢复已清理Thread"}, http.StatusConflict, nil)
}

func TestProjectThreadsBrowserFixture(t *testing.T) {
	if os.Getenv("FUSION_PROJECT_THREADS_BROWSER") != "1" {
		t.Skip("explicit local production-browser fixture")
	}
	f := newProjectThreadRunnerFixture(t)
	seed := f.seed()
	f.browser(seed)
}

func (f *projectThreadRunnerFixture) seed() projectThreadSeed {
	f.t.Helper()
	var seed projectThreadSeed
	f.request(http.MethodPost, "projects/create", map[string]any{
		"workspaceId": "workspace", "name": "SkyBot 项目验收", "instructions": "先核对资料，再提交实现与验收记录。", "kind": "project",
		"repositories": []api.RepositoryBinding{
			{ConnectorID: "fixture", RepositoryURL: f.remote.repositoryURL("fusion-console")},
			{ConnectorID: "fixture", RepositoryURL: f.remote.repositoryURL("agent-runner")},
		},
	}, 200, &seed.Project)
	if len(seed.Project.Repositories) != 2 {
		f.t.Fatalf("project bindings %+v", seed.Project.Repositories)
	}
	var detail workspaceagent.ConversationDetail
	f.request(http.MethodPost, "conversation-prepare", map[string]any{"workspaceId": "workspace", "projectId": seed.Project.ID, "runtimeId": "codex"}, 200, &detail)
	seed.Main = detail.Conversation
	f.request(http.MethodPost, "project-main-bind", map[string]any{"workspaceId": "workspace", "projectId": seed.Project.ID, "conversationId": seed.Main.ID}, 200, &seed.Project)
	f.waitRepositoryClones(seed.Project)
	f.edit(seed.Main.ID, "inputs", "brief.md", "upload", "", "# 项目资料\n启动时冻结的需求说明。\n")
	seed.First = f.createThread(seed, "界面实现", f.repositoryDirectories(seed.Project))
	seed.Second = f.createThread(seed, "独立验收", f.repositoryDirectories(seed.Project))
	f.edit(seed.First.ID, "inputs", "thread-note.md", "upload", "", "属于实现 Thread 的资料")
	f.edit(seed.First.ID, "artifacts", "执行记录.md", "create", "", "# 执行记录\n\n已整理变更，等待主会话验收。\n")
	f.edit(seed.Second.ID, "artifacts", "验收清单.md", "create", "", "# 验收清单\n\n- 检查资料隔离\n- 检查代码变更\n")
	return seed
}

func (f *projectThreadRunnerFixture) repositoryDirectories(project api.Project) []string {
	directories := make([]string, 0, len(project.Repositories))
	for _, binding := range project.Repositories {
		directories = append(directories, binding.Directory)
	}
	return directories
}

func (f *projectThreadRunnerFixture) waitRepositoryClones(project api.Project) {
	f.t.Helper()
	expected := make(map[string]api.RepositoryBinding, len(project.Repositories))
	for _, binding := range project.Repositories {
		expected["repositories/"+binding.Directory] = binding
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		jobs, err := f.app.ListProjectRepositoryClones(f.t.Context(), f.owner, "workspace", project.ID)
		if err != nil {
			f.t.Fatal(err)
		}
		latest := make(map[string]workspaceagent.RepositoryCloneJob, len(jobs))
		for _, job := range jobs {
			if old, ok := latest[job.Path]; !ok || job.UpdatedAt.After(old.UpdatedAt) {
				latest[job.Path] = job
			}
		}
		if f.repositoryClonesReady(latest, expected, project.ID) {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("repository clones not ready: %+v", latest)
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-f.t.Context().Done():
			f.t.Fatal("repository clone wait canceled")
		}
	}
}

func (f *projectThreadRunnerFixture) repositoryClonesReady(jobs map[string]workspaceagent.RepositoryCloneJob, expected map[string]api.RepositoryBinding, projectID string) bool {
	for path := range expected {
		job, ok := jobs[path]
		if !ok {
			return false
		}
		switch job.State {
		case workspaceagent.RepositoryCloneSucceeded:
		case workspaceagent.RepositoryCloneFailed, workspaceagent.RepositoryCloneInterrupted:
			f.t.Fatalf("repository clone %s failed: %s", path, job.ErrorCode)
		default:
			return false
		}
	}
	repositories, err := f.app.ListProjectRepositories(f.t.Context(), f.owner, "workspace", projectID)
	if err != nil {
		return false
	}
	for _, binding := range expected {
		ready := false
		for _, repository := range repositories.Repositories {
			if (repository.Path == binding.Directory || repository.Path == "repositories/"+binding.Directory) && strings.TrimSpace(repository.Head) != "" {
				ready = true
				break
			}
		}
		if !ready {
			return false
		}
	}
	return true
}

func (f *projectThreadRunnerFixture) git(root string, args ...string) string {
	f.t.Helper()
	cmd := exec.CommandContext(f.t.Context(), "git", append([]string{"-C", root}, args...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("fixture git %v: %v\n%s", args, err, output)
	} else {
		return string(output)
	}
	return ""
}

func (f *projectThreadRunnerFixture) createThread(seed projectThreadSeed, title string, repositories []string) api.Thread {
	f.t.Helper()
	var thread api.Thread
	f.request(http.MethodPost, "project-thread-create", map[string]any{"workspaceId": "workspace", "projectId": seed.Project.ID, "parentConversationId": seed.Main.ID, "title": title, "objective": "按项目资料处理独立目标，并提供可核对的结果。", "repositories": repositories}, 200, &thread)
	if thread.State != api.ThreadActive || thread.ID == "" || thread.WorkspaceID != "workspace" || thread.ProjectID != seed.Project.ID || thread.ParentConversationID != seed.Main.ID {
		f.t.Fatalf("create thread %+v", thread)
	}
	return thread
}

func (f *projectThreadRunnerFixture) thread(project, id string) api.Thread {
	f.t.Helper()
	var thread api.Thread
	f.request(http.MethodGet, "project-thread?workspaceId=workspace&projectId="+url.QueryEscape(project)+"&conversationId="+url.QueryEscape(id), nil, 200, &thread)
	return thread
}

func (f *projectThreadRunnerFixture) control(id string) workspaceedit.Control {
	f.t.Helper()
	var control workspaceedit.Control
	f.request(http.MethodGet, "session-file-edit-control?workspaceId=workspace&conversationId="+url.QueryEscape(id)+"&clientId=fixture-client", nil, 200, &control)
	if control.State != "ready" || control.Generation != 7 || control.SourceFence == "" || control.GrantID != "" || control.Fence != 0 {
		f.t.Fatalf("ordinary edit control %+v", control)
	}
	return control
}

func (f *projectThreadRunnerFixture) edit(id, scope, name, action, revision, content string) {
	f.t.Helper()
	control := f.control(id)
	value := workspaceedit.FileEditRequest{WorkspaceID: "workspace", ConversationID: id, Scope: scope, Action: action, Path: name, Revision: revision, ContentBase64: base64.StdEncoding.EncodeToString([]byte(content)), ClientID: "fixture-client", RequestID: fmt.Sprintf("intent-%d", time.Now().UnixNano()), Generation: control.Generation, SourceFence: control.SourceFence}
	var result workspaceedit.FileEditResult
	f.request(http.MethodPost, "session-file-edit", value, 200, &result)
	if result.Phase != workspaceedit.PhaseCompleted {
		f.t.Fatalf("edit receipt %+v", result)
	}
}

func (f *projectThreadRunnerFixture) file(id, scope, name string) conversationworkspace.FileChunk {
	f.t.Helper()
	var chunk conversationworkspace.FileChunk
	f.request(http.MethodGet, "session-file-read?workspaceId=workspace&conversationId="+url.QueryEscape(id)+"&scope="+scope+"&path="+url.QueryEscape(name)+"&offset=0&limit=65536", nil, 200, &chunk)
	return chunk
}

func (f *projectThreadRunnerFixture) readFile(id, scope, name string) []byte {
	f.t.Helper()
	chunk := f.file(id, scope, name)
	data, err := base64.StdEncoding.DecodeString(chunk.ContentBase64)
	if err != nil {
		f.t.Fatal(err)
	}
	return data
}

func (f *projectThreadRunnerFixture) assertIsolation(seed projectThreadSeed) {
	f.t.Helper()
	if seed.First.RootPath == seed.Second.RootPath || seed.First.Name == seed.Second.Name || len(seed.First.Repositories) != 2 {
		f.t.Fatalf("Thread isolation %+v %+v", seed.First, seed.Second)
	}
	for _, repo := range seed.First.Repositories {
		branch := strings.TrimSpace(f.git(repo.WorktreePath, "branch", "--show-current"))
		if branch != "skybot/"+seed.First.Name {
			f.t.Fatalf("worktree branch %s", branch)
		}
	}
	var files conversationworkspace.FileList
	f.request(http.MethodGet, "session-files-list?workspaceId=workspace&conversationId="+seed.Second.ID+"&scope=inputs", nil, 200, &files)
	for _, file := range files.Files {
		if file.Path == "thread-note.md" {
			f.t.Fatal("Thread input crossed into another Thread")
		}
	}
	if string(f.readFile(seed.First.ID, "inputs", "thread-note.md")) != "属于实现 Thread 的资料" {
		f.t.Fatal("upload bytes changed")
	}
	for _, thread := range []api.Thread{seed.First, seed.Second} {
		var detail workspaceagent.ConversationDetail
		f.request(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+thread.ID, nil, 200, &detail)
		if detail.Conversation.ThreadID != thread.ID || detail.Conversation.ParentConversationID != seed.Main.ID || len(detail.Messages) != 0 {
			f.t.Fatalf("independent detail %+v", detail)
		}
	}
	f.createThread(seed, "无仓库分析", []string{})
}

func (f *projectThreadRunnerFixture) assertFrozenContext(seed *projectThreadSeed) {
	f.t.Helper()
	initial := seed.First.Context.Project.Instructions
	f.request(http.MethodPost, "projects/update", map[string]any{"workspaceId": "workspace", "projectId": seed.Project.ID, "name": seed.Project.Name, "instructions": "后来的规则不修改既有 Thread。", "archived": false, "expectedRevision": seed.Project.Revision}, 200, &seed.Project)
	frozen := f.thread(seed.Project.ID, seed.First.ID)
	if frozen.Context.Project.Instructions != initial || frozen.Context.Project.Revision == seed.Project.Revision {
		f.t.Fatalf("context drift %+v", frozen.Context.Project)
	}
	f.edit(seed.Main.ID, "inputs", "brief.md", "write", f.file(seed.Main.ID, "inputs", "brief.md").Revision, "后来更新的项目资料")
	if !strings.Contains(string(f.readFile(seed.First.ID, "inputs", "brief.md")), "启动时冻结") {
		f.t.Fatal("Thread input snapshot drifted")
	}
}

func (f *projectThreadRunnerFixture) assertActualThreadExecution(thread api.Thread) {
	f.t.Helper()
	f.request(http.MethodPost, "send", map[string]any{"workspaceId": "workspace", "conversationId": thread.ID, "text": "记录这一轮独立执行结果"}, 202, nil)
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var detail workspaceagent.ConversationDetail
		f.request(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+thread.ID, nil, 200, &detail)
		if len(detail.Turns) == 1 && detail.Turns[0].Status == workspaceagent.TurnSucceeded && len(detail.Messages) >= 2 {
			if f.thread(thread.ProjectID, thread.ID).ReviewStatus != api.ThreadReviewPending {
				f.t.Fatal("execution result became automatic acceptance")
			}
			return
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			f.t.Fatalf("fixture execution did not complete: %+v", detail)
		}
	}
}

func (f *projectThreadRunnerFixture) assertFileWriteSourceGuards(first, second api.Thread) {
	f.t.Helper()
	control := f.control(first.ID)
	original := workspaceedit.FileEditRequest{WorkspaceID: "workspace", ConversationID: first.ID, Scope: "inputs", Action: "create", Path: "wrong-source.txt", ContentBase64: "YQ==", ClientID: "fixture-client", RequestID: "invalid-source", Generation: control.Generation, SourceFence: control.SourceFence}
	for index, change := range []func(*workspaceedit.FileEditRequest){
		func(value *workspaceedit.FileEditRequest) { value.Generation++ },
		func(value *workspaceedit.FileEditRequest) { value.SourceFence = "other-source" },
		func(value *workspaceedit.FileEditRequest) { value.ConversationID = second.ID },
	} {
		value := original
		value.RequestID = fmt.Sprintf("invalid-source-%d", index)
		change(&value)
		f.request(http.MethodPost, "session-file-edit", value, 409, nil)
	}
}

func (f *projectThreadRunnerFixture) assertCleanupAndArchive(seed projectThreadSeed) {
	f.t.Helper()
	repository := f.threadRepository(seed.First, "fusion-console")
	path := repository.Path + "/hello.txt"
	f.edit(seed.First.ID, "repositories", path, "write", f.file(seed.First.ID, "repositories", path).Revision, "changed by Thread\n")
	f.assertActualDiff(seed.First)
	thread := f.thread(seed.Project.ID, seed.First.ID)
	control := f.control(thread.ID)
	f.request(http.MethodPost, "project-thread-cleanup", map[string]any{"workspaceId": "workspace", "projectId": seed.Project.ID, "conversationId": thread.ID, "expectedRevision": thread.Revision, "discardChanges": false}, 409, nil)
	thread = f.thread(seed.Project.ID, thread.ID)
	if thread.State != api.ThreadActive {
		f.t.Fatalf("dirty rejection left Thread closed: %+v", thread)
	}
	f.request(http.MethodPost, "project-thread-cleanup", map[string]any{"workspaceId": "workspace", "projectId": seed.Project.ID, "conversationId": thread.ID, "expectedRevision": thread.Revision, "discardChanges": true}, 200, &thread)
	if thread.State != api.ThreadCleaned {
		f.t.Fatalf("cleanup %+v", thread)
	}
	for _, repo := range seed.First.Repositories {
		if _, err := os.Stat(repo.WorktreePath); !os.IsNotExist(err) {
			f.t.Fatalf("registered worktree remains %s: %v", repo.WorktreePath, err)
		}
		f.git(filepath.Join(seed.Project.RootPath, "repositories", repo.Path), "show-ref", "--verify", "refs/heads/skybot/"+thread.Name)
	}
	if string(f.readFile(thread.ID, "repositories", path)) != "changed by Thread\n" {
		f.t.Fatal("archive lost code snapshot")
	}
	f.assertActualDiff(thread)
	f.request(http.MethodGet, "session-file-edit-control?workspaceId=workspace&conversationId="+url.QueryEscape(thread.ID)+"&clientId=fixture-client", nil, http.StatusServiceUnavailable, nil)
	value := workspaceedit.FileEditRequest{WorkspaceID: "workspace", ConversationID: thread.ID, Scope: "inputs", Action: "create", Path: "late.txt", ContentBase64: "YQ==", ClientID: "fixture-client", RequestID: "late-write", Generation: control.Generation, SourceFence: control.SourceFence}
	f.request(http.MethodPost, "session-file-edit", value, 409, nil)
	if got := f.readFile(seed.Second.ID, "repositories", path); string(got) != "original\n" {
		f.t.Fatalf("cleanup touched another Thread: %q", got)
	}
}

func (f *projectThreadRunnerFixture) assertActualDiff(thread api.Thread) {
	f.t.Helper()
	repository := f.threadRepository(thread, "fusion-console")
	var diff conversationworkspace.RepositoryDiff
	f.request(http.MethodGet, "session-repository-diff?workspaceId=workspace&conversationId="+url.QueryEscape(thread.ID)+"&repository="+url.QueryEscape(repository.Path)+"&path=hello.txt", nil, 200, &diff)
	if diff.Original != "original\n" || diff.Modified != "changed by Thread\n" {
		f.t.Fatalf("real diff %+v", diff)
	}
}

func (f *projectThreadRunnerFixture) threadRepository(thread api.Thread, name string) api.ThreadRepository {
	f.t.Helper()
	for _, repository := range thread.Repositories {
		if repository.Name == name {
			return repository
		}
	}
	f.t.Fatalf("Thread %s lacks repository %s: %+v", thread.ID, name, thread.Repositories)
	return api.ThreadRepository{}
}
