package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectWorkDirectoryResult struct {
	Items      []workspaceagent.ProjectWorkSummary `json:"items"`
	NextCursor string                              `json:"nextCursor"`
	Search     string                              `json:"search"`
}

func recallProjectWork(t *testing.T, f *threadToolFixture, args workspaceagent.ProjectWorkRecallArguments, result any) []byte {
	t.Helper()
	raw, err := f.call(t, "project_work_recall__v1", string(workspaceagent.DispatchPayloadForTest(args)), "recall")
	if err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(raw, result) != nil {
		t.Fatal(string(raw))
	}
	return raw
}

func recallDirectoryThreads(f *threadToolFixture, ids ...string) {
	threads := []api.Thread{}
	for _, id := range ids {
		thread := f.repo.thread
		thread.ID, thread.Title, thread.Objective = id, "兼容 "+id, "修复转换链路"
		thread.Context.Project.Instructions = strings.Repeat("冻结资料不应灌入工作目录", 100)
		threads = append(threads, thread)
	}
	f.repo.response["project.thread.list"] = workspaceagent.DispatchPayloadForTest(threads)
}

// 搜索沿稳定身份翻页，状态变化不导致既有身份重复出现，冻结上下文不进入目录。
func TestProjectWorkRecallDirectoryIsBoundedAndStable(t *testing.T) {
	f := newThreadToolFixture(t)
	recallDirectoryThreads(f, "c", "a", "b")
	var first projectWorkDirectoryResult
	raw := recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{Query: "兼容", Limit: 2}, &first)
	if len(first.Items) != 2 || first.Items[0].ThreadID != "a" || first.Items[1].ThreadID != "b" || first.NextCursor == "" || first.Search != "work_metadata_only" {
		t.Fatalf("directory=%s", raw)
	}
	if strings.Contains(string(raw), "冻结资料") || len(first.Items[0].References) != 1 {
		t.Fatal("full project context leaked into directory or no continuation reference")
	}
	recallDirectoryThreads(f, "a", "c", "b")
	var second projectWorkDirectoryResult
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{Query: "兼容", Cursor: first.NextCursor, Limit: 2}, &second)
	if len(second.Items) != 1 || second.Items[0].ThreadID != "c" || second.NextCursor != "" {
		t.Fatalf("unstable continuation=%+v", second)
	}
}

func TestProjectWorkRecallCursorCannotChangeScopeOrQuery(t *testing.T) {
	f := newThreadToolFixture(t)
	recallDirectoryThreads(f, "a", "b")
	var first projectWorkDirectoryResult
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{Limit: 1}, &first)
	queries := []workspaceagent.ProjectWorkRecallArguments{{Cursor: "malformed"}, {Cursor: first.NextCursor, Query: "different"}}
	for _, query := range queries {
		if _, err := f.call(t, "project_work_recall__v1", string(workspaceagent.DispatchPayloadForTest(query)), "cursor"); err == nil {
			t.Fatalf("cursor accepted=%+v, error=%v", query, err)
		}
	}
	scope := workspaceagent.ProjectThreadScopeForTest(workspaceagent.TestProjectThreadScope{Project: f.repo.project})
	q := workspaceagent.ProjectWorkRecallArguments{Cursor: first.NextCursor}
	for _, change := range []func(){func() { (*scope.ProjectPtrForTest()).ID = "foreign" }, func() { f.turn.ConversationID = "foreign" }, func() { f.turn.WorkspaceID = "foreign" }, func() { f.principal.SubjectID = "foreign" }} {
		change()
		if _, err := workspaceagent.ProjectWorkRecallAnchor(q, f.principal, f.turn, scope); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatal("cursor crossed scope")
		}
	}
}

func TestProjectWorkRecallDirectoryRejectsForeignRecordsAndDependencyFailures(t *testing.T) {
	for _, corrupt := range []func(*api.Thread){func(th *api.Thread) { th.ParentConversationID = "foreign" }, func(th *api.Thread) { th.ProjectID = "foreign" }, func(th *api.Thread) { th.Context.Project.UserID = "foreign" }, func(th *api.Thread) { th.WorkspaceID = "foreign" }} {
		f := newThreadToolFixture(t)
		corrupt(&f.repo.thread)
		if _, err := f.call(t, "project_work_recall__v1", `{}`, "scope"); err == nil {
			t.Fatalf("foreign metadata exposed: %v", err)
		}
	}
	f := newThreadToolFixture(t)
	f.repo.response["project.thread.list"] = json.RawMessage(`not-json`)
	if _, err := f.call(t, "project_work_recall__v1", `{}`, "decode"); err == nil {
		t.Fatalf("invalid source became empty success: %v", err)
	}
	f.repo.failure = errors.New("runner unavailable")
	if _, err := f.call(t, "project_work_recall__v1", `{}`, "failure"); err == nil {
		t.Fatal("dependency failure became empty success")
	}
}

func TestProjectWorkRecallFindsUnstartedDispatchWithoutCreatingAThread(t *testing.T) {
	f, repository, q := newDispatchFixture(t)
	q.ExistingThreadID = ""
	record := dispatchTestRecord(workspaceagent.DispatchID(f.principal, q))
	record.Operation.ProjectThreadDispatchRequest = q
	record.Operation.UserID = f.principal.SubjectID
	record.Operation.OrganizationID = workspaceagent.DispatchOrganization(f.principal, q.WorkspaceID)
	record.Operation.ThreadID = "planned-thread"
	_, err := repository.CreateDispatch(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	var result projectWorkDirectoryResult
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{Query: q.WorkItemID}, &result)
	if len(result.Items) != 1 || result.Items[0].ThreadID != "planned-thread" || result.Items[0].WorkItemID != q.WorkItemID || result.Items[0].State != record.Operation.Phase {
		t.Fatalf("dispatch disappeared=%+v", result)
	}
	for _, request := range f.repo.requests {
		if request.Operation == "project.thread.create" {
			t.Fatal("read-only recall created a Thread")
		}
	}
}

func TestProjectWorkRecallReadOnlyAcrossModesAndArchivedProject(t *testing.T) {
	f := newThreadToolFixture(t)
	f.repo.project.Archived = true
	f.repo.thread.Archived = true
	f.repo.thread.State = api.ThreadCleaned
	f.turn.WorkMode = workspaceagent.WorkModePlan
	_, _ = f.repo.UpdateConversationActionMode(t.Context(), "user-a", "workspace-a", "main", workspaceagent.ActionModeConfirmEach, 1)
	var result projectWorkDirectoryResult
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{}, &result)
	if len(result.Items) != 1 || !result.Items[0].Archived || result.Items[0].State != string(api.ThreadCleaned) {
		t.Fatalf("archived work missing=%+v", result)
	}
	var detail workspaceagent.ProjectWorkContext
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{ThreadID: f.repo.thread.ID}, &detail)
	if !detail.Work.Archived {
		t.Fatal("archived work could not be read")
	}
}

func TestProjectWorkRecallRejectsInvalidInputAndRevokedOwner(t *testing.T) {
	f := newThreadToolFixture(t)
	for _, input := range []string{`{"limit":13}`, `{"threadId":"thread-a","query":"mixed"}`, `{"messageId":"m"}`, `{"threadId":"thread-a","textOffset":1}`, `{"threadId":"thread-a","messageId":"m","beforeMessageId":"n"}`, `{"workspaceId":"foreign"}`, `{"textOffset":-1}`} {
		if _, err := f.call(t, "project_work_recall__v1", input, "invalid"); err == nil {
			t.Fatalf("invalid recall accepted: %s", input)
		}
	}
	f.repo.bindingFailure = workspaceagent.ErrForbidden
	if _, err := f.call(t, "project_work_recall__v1", `{}`, "revoked"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("revoked source was read: %v", err)
	}
}

func TestProjectWorkRecallLegacyListUsesSummaryAndRecallContinuation(t *testing.T) {
	f := newThreadToolFixture(t)
	ids := []string{}
	for _, id := range "abcdefghijklm" {
		ids = append(ids, string(id))
	}
	recallDirectoryThreads(f, ids...)
	raw, err := f.call(t, "project_thread_list__v1", `{}`, "legacy-list")
	var page projectWorkDirectoryResult
	if err != nil || json.Unmarshal(raw, &page) != nil || len(page.Items) != 12 || page.NextCursor == "" || page.Items[0].ID != "a" {
		t.Fatalf("list=%s, error=%v", raw, err)
	}
	if strings.Contains(string(raw), "冻结资料") || strings.Contains(string(raw), `"context"`) {
		t.Fatal("legacy list bypassed context budget")
	}
	var next projectWorkDirectoryResult
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{Cursor: page.NextCursor}, &next)
	if len(next.Items) != 1 || next.Items[0].ID != "m" {
		t.Fatalf("legacy continuation=%+v", next)
	}
}

func TestProjectWorkRecallSummaryKeepsObjectiveProgress(t *testing.T) {
	f := newThreadToolFixture(t)
	at := time.Now().UTC()
	f.repo.thread.LastTurnStatus, f.repo.thread.ActiveTurnCount = "running", 1
	f.repo.thread.Overview = &api.ThreadOverview{ExecutionState: "running", LastProgressAt: &at, Blocker: &api.ThreadBlocker{Reason: "等待上游"}, Progress: &api.ThreadProgress{Summary: "准备完成"}}
	var result projectWorkDirectoryResult
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{}, &result)
	work := result.Items[0]
	if work.LastTurnStatus != "running" || work.ActiveTurnCount != 1 {
		t.Fatalf("progress lost=%+v", work)
	}
}

func TestProjectWorkRecallAcceptsResponsesStrictEmptyDefaultsAndFlagsConflict(t *testing.T) {
	f := newThreadToolFixture(t)
	recallDirectoryThreads(f, "a")
	for _, payload := range []string{
		`{"query":"兼容","cursor":"","limit":0,"threadId":"","beforeMessageId":"","messageId":"","textOffset":0,"readSource":false}`,
		`{"query":"兼容","cursor":"","limit":12,"threadId":"","beforeMessageId":"","messageId":"","textOffset":0,"readSource":false}`,
	} {
		raw, err := f.call(t, "project_work_recall__v1", payload, "responses-empty")
		if err != nil {
			t.Fatalf("payload=%s err=%v", payload, err)
		}
		var result projectWorkDirectoryResult
		if json.Unmarshal(raw, &result) != nil || len(result.Items) != 1 || result.Items[0].ThreadID != "a" {
			t.Fatalf("payload=%s result=%s", payload, raw)
		}
	}
	if _, err := f.call(t, "project_work_recall__v1", `{"threadId":".","query":"兼容"}`, "conflict"); !errors.Is(err, agentruntime.ErrRuntimeToolInvalidArguments) {
		t.Fatalf("conflicting recall arguments error = %v, want ErrRuntimeToolInvalidArguments", err)
	}
}
