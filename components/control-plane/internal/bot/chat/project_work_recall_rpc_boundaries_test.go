package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type recallDispatchBoundaryRepository struct {
	workspaceagent.ProjectDispatchRepository
	records []workspaceagent.DispatchRecordForTest
	record  workspaceagent.DispatchRecordForTest
	getErr  error
	listErr error
}

func (r *recallDispatchBoundaryRepository) GetDispatch(context.Context, string) (workspaceagent.DispatchRecordForTest, error) {
	return r.record, r.getErr
}

func (r *recallDispatchBoundaryRepository) ListDispatches(context.Context, string, string, string, string) ([]workspaceagent.DispatchRecordForTest, error) {
	return r.records, r.listErr
}

func recallBoundaryWork(f *threadToolFixture) api.ProjectWorkRecallThread {
	return api.ProjectWorkRecallThread{ID: f.repo.thread.ID, UserID: f.principal.SubjectID, WorkspaceID: f.turn.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: f.turn.ConversationID, Title: "工作", State: api.ThreadActive}
}

// 公开入口须拒绝损坏的内部响应，不能将协议错误表现为没有工作。
func TestProjectWorkRecallRPCRejectsMalformedAndOversizedPages(t *testing.T) {
	for name, raw := range map[string]json.RawMessage{
		"malformed":    json.RawMessage(`{"items":`),
		"wrong_type":   json.RawMessage(`{"items":{}}`),
		"oversized":    json.RawMessage(`{"padding":"` + strings.Repeat("x", 256<<10) + `"}`),
		"missing_work": json.RawMessage(`{"items":[]}`),
	} {
		t.Run(name, func(t *testing.T) {
			f := newThreadToolFixture(t)
			f.repo.response[api.ProjectWorkRecallOperation] = raw
			if _, err := f.call(t, "project_work_recall__v1", `{"threadId":"thread-a"}`, name); err == nil {
				t.Fatal("invalid RPC response became successful context")
			}
		})
	}
	f := newThreadToolFixture(t)
	work := recallBoundaryWork(f)
	f.repo.response[api.ProjectWorkRecallOperation] = workspaceagent.DispatchPayloadForTest(api.ProjectWorkRecallResponse{Items: []api.ProjectWorkRecallThread{work, work}})
	if _, err := f.call(t, "project_work_recall__v1", `{"limit":1}`, "too-many"); err == nil {
		t.Fatal("runner page exceeded requested limit")
	}
}

func TestProjectWorkRecallRPCRejectsCrossScopePages(t *testing.T) {
	changes := map[string]func(*api.ProjectWorkRecallThread){
		"owner":     func(w *api.ProjectWorkRecallThread) { w.UserID = "foreign" },
		"workspace": func(w *api.ProjectWorkRecallThread) { w.WorkspaceID = "foreign" },
		"project":   func(w *api.ProjectWorkRecallThread) { w.ProjectID = "foreign" },
		"parent":    func(w *api.ProjectWorkRecallThread) { w.ParentConversationID = "foreign" },
		"thread":    func(w *api.ProjectWorkRecallThread) { w.ID = "other-thread" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			f := newThreadToolFixture(t)
			work := recallBoundaryWork(f)
			change(&work)
			f.repo.response[api.ProjectWorkRecallOperation] = workspaceagent.DispatchPayloadForTest(api.ProjectWorkRecallResponse{Work: &work})
			if _, err := f.call(t, "project_work_recall__v1", `{"threadId":"thread-a"}`, name); err == nil {
				t.Fatal("foreign context accepted")
			}
			if name == "thread" {
				return
			}
			f.repo.response[api.ProjectWorkRecallOperation] = workspaceagent.DispatchPayloadForTest(api.ProjectWorkRecallResponse{Items: []api.ProjectWorkRecallThread{work}})
			if _, err := f.call(t, "project_work_recall__v1", `{}`, name+"-directory"); err == nil {
				t.Fatal("foreign directory record accepted")
			}
		})
	}
}

func TestProjectWorkRecallRPCMissingMessageAndUnavailableTransport(t *testing.T) {
	f := newThreadToolFixture(t)
	work := recallBoundaryWork(f)
	f.repo.response[api.ProjectWorkRecallOperation] = workspaceagent.DispatchPayloadForTest(api.ProjectWorkRecallResponse{Work: &work})
	if _, err := f.call(t, "project_work_recall__v1", `{"threadId":"thread-a","messageId":"unknown"}`, "missing-message"); err == nil {
		t.Fatal("missing message became empty success")
	}
	f.repo.failure = workspaceagent.ErrAgentServerUnavailable
	scope := workspaceagent.ProjectThreadScopeForTest(workspaceagent.TestProjectThreadScope{Project: f.repo.project})
	_, err := f.app.ReadProjectWorkPageForTest(t.Context(), f.principal, f.turn, scope, api.ProjectWorkRecallRequest{Limit: 1})
	if !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("transport failure lost: %v", err)
	}
}

func recallBoundaryRecord(f *threadToolFixture) workspaceagent.DispatchRecordForTest {
	record := dispatchTestRecord("recall-boundary")
	record.Operation.UserID = f.principal.SubjectID
	record.Operation.OrganizationID = workspaceagent.DispatchOrganization(f.principal, f.turn.WorkspaceID)
	record.Operation.WorkspaceID = f.turn.WorkspaceID
	record.Operation.ProjectID = f.repo.project.ID
	record.Operation.ParentConversationID = f.turn.ConversationID
	record.Operation.ThreadID = f.repo.thread.ID
	record.SourceTurn = "original-source"
	return record
}

func TestProjectWorkRecallDispatchSourcePreservesFailuresAndScope(t *testing.T) {
	for _, failure := range []error{workspaceagent.ErrAgentServerUnavailable, workspaceagent.ErrForbidden} {
		f := newThreadToolFixture(t)
		work := recallBoundaryWork(f)
		work.WorkItemID, work.OperationRevision = "work", 1
		(*f.app.DispatchesPtrForTest()) = &recallDispatchBoundaryRepository{getErr: failure}
		f.repo.response[api.ProjectWorkRecallOperation] = workspaceagent.DispatchPayloadForTest(api.ProjectWorkRecallResponse{Work: &work})
		if _, err := f.call(t, "project_work_recall__v1", `{"threadId":"thread-a"}`, "source-error"); err == nil {
			t.Fatal("source lookup failure became unavailable success")
		}
	}
	f := newThreadToolFixture(t)
	scope := workspaceagent.ProjectThreadScopeForTest(workspaceagent.TestProjectThreadScope{Project: f.repo.project})
	work := recallBoundaryWork(f)
	work.WorkItemID, work.OperationRevision = "work", 1
	repository := &recallDispatchBoundaryRepository{getErr: workspaceagent.ErrNotFound}
	(*f.app.DispatchesPtrForTest()) = repository
	source, err := f.app.RecallDispatchSourceForTest(t.Context(), f.principal, f.turn, scope, work)
	if err != nil || source != "" {
		t.Fatalf("unknown source=%q, error=%v", source, err)
	}
	repository.getErr, repository.record = nil, recallBoundaryRecord(f)
	repository.record.Operation.ThreadID = "foreign-thread"
	if _, err = f.app.RecallDispatchSourceForTest(t.Context(), f.principal, f.turn, scope, work); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign source accepted: %v", err)
	}
}

func TestProjectWorkRecallUnboundSourceRequiresUniqueAuthorizedWork(t *testing.T) {
	f := newThreadToolFixture(t)
	scope := workspaceagent.ProjectThreadScopeForTest(workspaceagent.TestProjectThreadScope{Project: f.repo.project})
	work := recallBoundaryWork(f)
	repository := &recallDispatchBoundaryRepository{listErr: workspaceagent.ErrAgentServerUnavailable}
	(*f.app.DispatchesPtrForTest()) = repository
	if _, err := f.app.RecallDispatchSourceForTest(t.Context(), f.principal, f.turn, scope, work); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("list failure lost: %v", err)
	}
	record := recallBoundaryRecord(f)
	other := record
	other.Operation.ThreadID = "other-thread"
	repository.listErr, repository.records = nil, []workspaceagent.DispatchRecordForTest{other, record}
	source, err := f.app.RecallDispatchSourceForTest(t.Context(), f.principal, f.turn, scope, work)
	if err != nil || source != record.SourceTurn {
		t.Fatalf("source=%q, error=%v", source, err)
	}
	other.Operation.ThreadID, other.Operation.WorkItemID = work.ID, "ambiguous-work"
	repository.records = append(repository.records, other)
	if _, err = f.app.RecallDispatchSourceForTest(t.Context(), f.principal, f.turn, scope, work); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("ambiguous source accepted: %v", err)
	}
	other.Operation.UserID = "foreign"
	repository.records = []workspaceagent.DispatchRecordForTest{other}
	if _, err = f.app.RecallDispatchSourceForTest(t.Context(), f.principal, f.turn, scope, work); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign source accepted: %v", err)
	}
}

func TestProjectWorkRecallPendingSourceFailureIsNotEmptyDirectory(t *testing.T) {
	f := newThreadToolFixture(t)
	repository := &recallDispatchBoundaryRepository{listErr: workspaceagent.ErrAgentServerUnavailable}
	(*f.app.DispatchesPtrForTest()) = repository
	if _, err := f.call(t, "project_work_recall__v1", `{}`, "dispatch-list-failure"); err == nil {
		t.Fatal("dispatch list failure became empty directory")
	}
	record := recallBoundaryRecord(f)
	record.Operation.UserID = "foreign"
	repository.listErr, repository.records = nil, []workspaceagent.DispatchRecordForTest{record}
	if _, err := f.call(t, "project_work_recall__v1", `{}`, "dispatch-list-scope"); err == nil {
		t.Fatal("foreign dispatch entered directory")
	}
	record.Operation.UserID = f.principal.SubjectID
	repository.records = []workspaceagent.DispatchRecordForTest{record}
	f.repo.response[api.ProjectWorkRecallOperation] = json.RawMessage(`invalid`)
	if _, err := f.call(t, "project_work_recall__v1", `{}`, "dispatch-metadata-error"); err == nil {
		t.Fatal("malformed metadata was treated as unstarted dispatch")
	}
}
