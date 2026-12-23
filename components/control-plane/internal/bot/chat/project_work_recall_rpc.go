package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *Application) readProjectWorkPage(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, q api.ProjectWorkRecallRequest) (api.ProjectWorkRecallResponse, error) {
	q.ParentConversationID = turn.ConversationID
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: api.ProjectWorkRecallOperation, WorkspaceID: turn.WorkspaceID, ProjectID: scope.project.ID, Value: dispatchPayload(q)})
	var result api.ProjectWorkRecallResponse
	if err != nil {
		return result, err
	}
	if len(raw) > 256<<10 || json.Unmarshal(raw, &result) != nil || len(result.Items) > q.Limit {
		return result, ErrAgentServerUnavailable
	}
	for _, work := range result.Items {
		if !projectWorkThreadScope(recallWorkThread(work), p, turn, scope) {
			return result, ErrForbidden
		}
	}
	if result.Work != nil && (!projectWorkThreadScope(recallWorkThread(*result.Work), p, turn, scope) || result.Work.ID != q.ThreadID) {
		return result, ErrForbidden
	}
	return result, nil
}

func recallWorkThread(work api.ProjectWorkRecallThread) api.Thread {
	thread := api.Thread{ID: work.ID, Kind: work.Kind, WorkspaceID: work.WorkspaceID, ProjectID: work.ProjectID, ParentConversationID: work.ParentConversationID, WorkItemID: work.WorkItemID, OperationRevision: work.OperationRevision, RequirementsRevision: work.RequirementsRevision, ExecutionGeneration: work.ExecutionGeneration, Title: work.Title, Objective: work.Objective, State: work.State, ReviewStatus: work.ReviewStatus, ReviewNote: work.ReviewNote, Archived: work.Archived, SourceTurnID: work.SourceTurnID, Revision: work.Revision, AcceptanceCriteria: work.AcceptanceCriteria, LastTurnStatus: work.LastTurnStatus, ActiveTurnCount: work.ActiveTurnCount}
	thread.Context.Project = api.Project{ID: work.ProjectID, WorkspaceID: work.WorkspaceID, UserID: work.UserID, Revision: work.ProjectRevision}
	if work.LatestDeliveryID != "" {
		thread.Overview = &api.ThreadOverview{LatestDelivery: &api.DeliveryRevision{ID: work.LatestDeliveryID, ThreadID: work.ID}}
	}
	return thread
}

func (a *Application) projectWorkDirectory(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, q projectWorkRecallArguments, anchor string) ([]projectWorkSummary, bool, error) {
	items, err := a.pendingRecallWork(ctx, p, turn, scope, q, anchor)
	if err != nil {
		return nil, false, err
	}
	if len(items) > q.Limit {
		return items[:q.Limit], true, nil
	}
	after := strings.TrimPrefix(anchor, "thread:")
	if !strings.HasPrefix(anchor, "thread:") {
		after = ""
	}
	page, err := a.readProjectWorkPage(ctx, p, turn, scope, api.ProjectWorkRecallRequest{Query: q.Query, AfterThreadID: after, Limit: max(1, q.Limit-len(items))})
	if err != nil {
		return nil, false, err
	}
	for _, work := range page.Items {
		items = append(items, summarizeProjectWork(recallWorkThread(work)))
	}
	more := len(items) > q.Limit || page.NextThreadID != ""
	return items[:min(len(items), q.Limit)], more, nil
}

// pendingRecallWork 仅对尚未准备好的派发核对轻量 Thread 元数据，不拉全部工作上下文。
func (a *Application) pendingRecallWork(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, q projectWorkRecallArguments, anchor string) ([]projectWorkSummary, error) {
	items := []projectWorkSummary{}
	if a.dispatches == nil || strings.HasPrefix(anchor, "thread:") {
		return items, nil
	}
	operations, err := a.ListProjectThreadDispatches(ctx, p, turn.WorkspaceID, scope.project.ID, turn.ConversationID)
	if err != nil {
		return nil, err
	}
	sort.Slice(operations, func(i, j int) bool { return operations[i].ID < operations[j].ID })
	for _, op := range operations {
		if !projectWorkOperationScope(op, p, turn, scope) {
			return nil, ErrForbidden
		}
		if !projectWorkPendingMatch(q, anchor, op) {
			continue
		}
		work, include, err := a.pendingRecallThread(ctx, p, turn, scope, op)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}
		items = append(items, summarizePendingRecallWork(op, work))
		if len(items) > q.Limit {
			break
		}
	}
	return items, nil
}

func summarizePendingRecallWork(op ProjectThreadDispatchOperation, work *api.ProjectWorkRecallThread) projectWorkSummary {
	ref := projectWorkDispatchReference(op.WorkItemID, op.OperationRevision)
	item := projectWorkSummary{Key: "dispatch:" + op.ID, ThreadID: op.ThreadID, WorkItemID: op.WorkItemID, Revision: op.Revision, OperationRevision: op.OperationRevision, Title: projectWorkText(op.Title, 160), Objective: projectWorkText(op.Objective, 600), State: op.Phase, References: []projectWorkReference{ref}}
	if work != nil {
		item.Open = work.State == api.ThreadActive && !work.Archived
		item.Archived = work.Archived
	}
	return item
}

// pendingRecallThread 也保留已存在 Thread 尚未绑定的后续版本，避免召回只看到旧执行。
// 已绑定版本继续由 Thread 元数据表达；未知读取错误不能伪装成工作不存在。
func (a *Application) pendingRecallThread(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, op ProjectThreadDispatchOperation) (*api.ProjectWorkRecallThread, bool, error) {
	page, err := a.readProjectWorkPage(ctx, p, turn, scope, api.ProjectWorkRecallRequest{ThreadID: op.ThreadID, Limit: 1, MetadataOnly: true})
	if errors.Is(err, ErrNotFound) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	work := page.Work
	return work, work != nil && work.WorkItemID == op.WorkItemID && op.OperationRevision > work.OperationRevision, nil
}

func projectWorkPendingMatch(q projectWorkRecallArguments, anchor string, op ProjectThreadDispatchOperation) bool {
	return "dispatch:"+op.ID > anchor && projectWorkMatches(q.Query, op.WorkItemID, op.Title, op.Objective)
}

type dispatchSourceIdentity struct{ TurnID, MessageID string }

func (a *Application) recallDispatchSource(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, work api.ProjectWorkRecallThread) (string, error) {
	source, err := a.recallDispatchSourceIdentity(ctx, p, turn, scope, work)
	return source.TurnID, err
}

func (a *Application) recallDispatchSourceIdentity(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, work api.ProjectWorkRecallThread) (dispatchSourceIdentity, error) {
	if a.dispatches == nil {
		return dispatchSourceIdentity{}, nil
	}
	if work.WorkItemID == "" || work.OperationRevision == 0 {
		return a.unboundRecallDispatchSourceIdentity(ctx, p, turn, scope, work.ID)
	}
	q := ProjectThreadDispatchRequest{WorkspaceID: turn.WorkspaceID, ProjectID: scope.project.ID, ParentConversationID: turn.ConversationID, WorkItemID: work.WorkItemID, OperationRevision: work.OperationRevision}
	record, err := a.dispatchRecordForScope(ctx, p, q)
	if errors.Is(err, ErrNotFound) {
		return dispatchSourceIdentity{}, nil
	}
	if err != nil {
		return dispatchSourceIdentity{}, err
	}
	if !projectWorkOperationScope(record.Operation, p, turn, scope) || record.Operation.ThreadID != work.ID {
		return dispatchSourceIdentity{}, ErrForbidden
	}
	return dispatchSourceIdentity{record.SourceTurn, record.SourceMessageID}, nil
}

func (a *Application) unboundRecallDispatchSourceIdentity(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, thread string) (dispatchSourceIdentity, error) {
	records, err := a.dispatchRecordsForScope(ctx, p, turn.WorkspaceID, scope.project.ID, turn.ConversationID)
	if err != nil {
		return dispatchSourceIdentity{}, err
	}
	var selected dispatchRecord
	for _, record := range records {
		if !projectWorkOperationScope(record.Operation, p, turn, scope) {
			return dispatchSourceIdentity{}, ErrForbidden
		}
		if record.Operation.ThreadID != thread {
			continue
		}
		if selected.SourceTurn != "" && selected.Operation.WorkItemID != record.Operation.WorkItemID {
			return dispatchSourceIdentity{}, ErrConflict
		}
		if record.Operation.OperationRevision > selected.Operation.OperationRevision {
			selected = record
		}
	}
	return dispatchSourceIdentity{selected.SourceTurn, selected.SourceMessageID}, nil
}
