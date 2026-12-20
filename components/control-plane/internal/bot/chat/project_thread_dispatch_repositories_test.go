package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectDispatchRejectsUnassociatedRepositoryBeforePersistence(t *testing.T) {
	for _, selected := range []string{"repo-1744db53e6d228f2", "foreign/skills", "detached/skills"} {
		t.Run(selected, func(t *testing.T) {
			f, store, repo, q := dispatchRecoveryFixture(t)
			repo.missingThread, q.ExistingThreadID = true, ""
			repo.project.Repositories = []api.RepositoryBinding{{Directory: "repo-1744db53e6d228f2/skills"}, {Directory: "detached/skills"}}
			repo.project.DetachedRepositories = []string{"detached/skills"}
			q.Repositories = []string{selected}
			_, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
			if !errors.Is(err, workspaceagent.ErrInvalid) || !strings.Contains(err.Error(), "repo-1744db53e6d228f2/skills") {
				t.Fatalf("expected actionable repository rejection, got %v", err)
			}
			records, err := store.ListDispatches(t.Context(), f.principal.SubjectID, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
			if err != nil || len(records) != 0 || repo.createCalls != 0 || repo.submitCalls != 0 {
				t.Fatalf("invalid scope produced work: records=%d creates=%d submits=%d err=%v", len(records), repo.createCalls, repo.submitCalls, err)
			}
		})
	}
}

func TestProjectDispatchFailedThreadKeepsFrozenRepositoryScope(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	// 已创建 Thread 重试准备时使用原冻结资料，不因项目后来解绑仓库而重写。
	failed := repo.thread
	failed.State = api.ThreadFailed
	failed.Repositories = []api.ThreadRepository{{Path: "repo-id/skills", Name: "skills"}}
	repo.response["project.thread.get"], err = json.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	// 持久创建命令的幂等查询返回原 Thread；resume 仅恢复冻结准备，不创建新 Thread。
	repo.response["project.thread.lookup"] = repo.response["project.thread.get"]
	restored := failed
	restored.State = api.ThreadActive
	repo.response["project.thread.resume"], err = json.Marshal(restored)
	if err != nil {
		t.Fatal(err)
	}
	credentials := &threadSyncCredentials{err: workspaceagent.ErrPersonalCredentialUnavailable}
	(*f.app.RepositoryCredentialsPtrForTest()) = credentials
	repo.project.Repositories = []api.RepositoryBinding{{Directory: "other/skills"}}
	repo.project.DetachedRepositories = []string{"repo-id/skills"}
	store.Mu.Lock()
	record := store.Records[op.ID]
	record.Operation.ExistingThreadID = ""
	record.Operation.Repositories = []string{"repo-id/skills"}
	record.AvailableAt = time.Time{}
	store.Records[op.ID] = record
	store.Mu.Unlock()
	if err = f.app.ReconcileProjectDispatches(t.Context()); err != nil {
		t.Fatal(err)
	}
	current, _ := store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase != "thread_ready" || repo.createCalls != 0 || len(credentials.calls) != 0 {
		t.Fatalf("frozen thread could not resume: %+v creates=%d credential resolutions=%d", current.Operation, repo.createCalls, len(credentials.calls))
	}
	var resumes []api.Request
	for _, request := range repo.requests {
		if request.Operation == "project.thread.resume" {
			resumes = append(resumes, request)
		}
	}
	var input api.ThreadCreate
	if len(resumes) != 1 || json.Unmarshal(resumes[0].Value, &input) != nil || strings.Join(input.Repositories, ",") != "repo-id/skills" {
		t.Fatalf("resume changed frozen repository selection: %+v", resumes)
	}
}

func TestProjectDispatchRepositoryInheritanceAndExplicitScope(t *testing.T) {
	for _, test := range []struct {
		name     string
		selected []string
		want     string
	}{
		{name: "inherited", want: "repo-id/skills"},
		{name: "empty", selected: []string{}},
		{name: "selected", selected: []string{"repositories/repo-id/skills"}, want: "repo-id/skills"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, _, repo, q := dispatchRecoveryFixture(t)
			repo.missingThread, q.ExistingThreadID = true, ""
			repo.project.Repositories = []api.RepositoryBinding{{Directory: "repo-id/skills"}, {Directory: "detached"}}
			repo.project.DetachedRepositories = []string{"detached"}
			q.Repositories = test.selected
			op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
			if err != nil || op.Repositories == nil || strings.Join(op.Repositories, ",") != test.want {
				t.Fatalf("scope=%v want=%q err=%v", op.Repositories, test.want, err)
			}
		})
	}
}

func TestProjectDispatchLegacyInvalidRepositoryDoesNotCreateThread(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	repo.missingThread, q.ExistingThreadID = true, ""
	repo.project.Repositories = []api.RepositoryBinding{{Directory: "repo-id/skills"}}
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟升级前已冻结错误路径的持久记录，不替换它的工作身份或请求摘要。
	store.Mu.Lock()
	record := store.Records[op.ID]
	record.Operation.Repositories = []string{"repo-id"}
	record.Operation.Phase = "preparing_thread"
	record.AvailableAt = time.Time{}
	store.Records[op.ID] = record
	store.Mu.Unlock()
	if err = f.app.ReconcileProjectDispatches(t.Context()); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("expected repository rejection, got %v", err)
	}
	current, err := store.GetDispatch(t.Context(), op.ID)
	if err != nil || current.Operation.Phase != "blocked" || !strings.Contains(current.Operation.FailureMessage, "repo-id/skills") || repo.createCalls != 0 || repo.submitCalls != 0 {
		t.Fatalf("legacy invalid scope: operation=%+v creates=%d submits=%d err=%v", current.Operation, repo.createCalls, repo.submitCalls, err)
	}
	if current.Operation.RequestSHA256 != op.RequestSHA256 || current.Operation.Repositories[0] != "repo-id" {
		t.Fatal("changed frozen request while classifying invalid scope")
	}
	_, err = f.app.CancelProjectThreadDispatch(t.Context(), f.principal, workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: current.Operation.Revision, RequestSHA256: op.RequestSHA256})
	if err != nil {
		t.Fatal(err)
	}
	advanceDispatch(t, f, store, op.ID)
	current, _ = store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase != "cancelled" || repo.createCalls != 0 || repo.submitCalls != 0 {
		t.Fatalf("invalid dispatch did not cancel before execution: %+v", current.Operation)
	}
}
