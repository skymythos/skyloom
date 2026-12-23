package workspaceagent

import (
	"context"
	"encoding/json"
	"sort"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type recallTurnReader interface {
	ListRecallTurns(context.Context, string, api.RecallTurnQuery) (api.RecallTurnPage, error)
}

// ListRecallTurns 只读取已接受的 Turn；分页位置按扫描末项推进，空授权页不代表结束。
func (a *Application) ListRecallTurns(ctx context.Context, p iam.Principal, q api.RecallTurnQuery) (api.RecallTurnPage, error) {
	if p.SubjectID == "" || p.IsService() || p.Status != iam.UserActive || !p.CanAccessWorkspace(q.WorkspaceID) {
		return api.RecallTurnPage{}, ErrForbidden
	}
	if a == nil || a.turns == nil {
		return api.RecallTurnPage{}, ErrCapabilityUnavailable
	}
	reader, ok := a.turns.repository.(recallTurnReader)
	if !ok {
		return api.RecallTurnPage{}, ErrCapabilityUnavailable
	}
	return reader.ListRecallTurns(ctx, p.SubjectID, q)
}
func (r *LocalConversationRepository) ListRecallTurns(ctx context.Context, user string, q api.RecallTurnQuery) (api.RecallTurnPage, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	if err := validRecallQuery(user, q); err != nil {
		return api.RecallTurnPage{}, err
	}
	body, err := json.Marshal(q)
	if err != nil {
		return api.RecallTurnPage{}, err
	}
	var local api.RecallTurnPage
	if !r.usePGAuthority() {
		if err = r.call(ctx, user, api.Request{Operation: api.OperationRecallTurnsList, WorkspaceID: q.WorkspaceID, Value: body}, &local); err != nil {
			return local, err
		}
	}
	if r.PostgresRepository == nil || r.pool == nil {
		return local, nil
	}
	hosted, err := r.PostgresRepository.ListRecallTurns(ctx, user, q)
	if err != nil {
		return api.RecallTurnPage{}, err
	}
	return mergeRecallPages(local, hosted, q.Limit)
}
func validRecallQuery(user string, q api.RecallTurnQuery) error {
	if user == "" || q.WorkspaceID == "" || q.EmployeeID == "" || q.Limit < 1 || q.Limit > 20 {
		return ErrInvalid
	}
	if _, err := api.ParseRecallTurnCursor(q.Cursor); err != nil {
		return ErrInvalid
	}
	return nil
}
func recallBefore(a, b api.RecallTurn) bool {
	return a.CreatedAt.Before(b.CreatedAt) || a.CreatedAt.Equal(b.CreatedAt) && a.TurnID < b.TurnID
}
func recallCursor(v api.RecallTurn) string {
	return api.FormatRecallTurnCursor(api.RecallTurnCursor{CreatedAt: v.CreatedAt, TurnID: v.TurnID})
}

// 两个存储共享一个时间/id游标，只推进到双方都已扫描的边界，避免过滤空页跳过另一端记录。
func mergeRecallPages(a, b api.RecallTurnPage, limit int) (api.RecallTurnPage, error) {
	items := append(append([]api.RecallTurn{}, a.Items...), b.Items...)
	sort.Slice(items, func(i, j int) bool { return recallBefore(items[j], items[i]) })
	boundary, err := recallScanBoundary(a, b)
	if err != nil {
		return api.RecallTurnPage{}, err
	}

	if len(items) > limit && (boundary == nil || recallBefore(*boundary, items[limit-1])) {
		v := items[limit-1]
		boundary = &v
	}
	out := api.RecallTurnPage{Items: []api.RecallTurn{}, HasMore: a.HasMore || b.HasMore || len(items) > limit}
	out.Items = boundedRecallItems(items, boundary)

	if out.HasMore && boundary != nil {
		out.NextCursor = recallCursor(*boundary)
	}
	return out, nil
}
func recallPage(items []api.RecallTurn, q api.RecallTurnQuery) api.RecallTurnPage {
	sort.Slice(items, func(i, j int) bool { return recallBefore(items[j], items[i]) })
	out := api.RecallTurnPage{Items: []api.RecallTurn{}, HasMore: len(items) > q.Limit}
	if len(items) > q.Limit {
		items = items[:q.Limit]
	}
	for _, v := range items {
		for _, s := range v.Sources {
			if s.Enabled && s.Kind == "employee_identity" && s.ID == q.EmployeeID {
				out.Items = append(out.Items, v)
				break
			}
		}
	}
	if out.HasMore && len(items) > 0 {
		out.NextCursor = recallCursor(items[len(items)-1])
	}
	return out
}
func projectRecallTurn(c Conversation, t Turn) api.RecallTurn {
	v := api.RecallTurn{WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID, ConversationID: c.ID, ThreadID: c.ThreadID, TurnID: t.ID, Query: assistantMessageBody(t.Text), CreatedAt: t.CreatedAt, PersonalMemorySnapshotID: t.PersonalMemorySnapshotID, PersonalMemorySnapshotSHA256: t.PersonalMemorySnapshotSHA256}
	if t.Instructions != nil {
		v.Sources = api.RecallInstructionSources(t.Instructions.Sources)
	}
	return v
}

// RecallConversation 供只读召回鉴权重开会话，不触发模型用量或执行准备。
func (a *Application) RecallConversation(ctx context.Context, p iam.Principal, workspace, id string) (ConversationDetail, error) {
	if a == nil || a.turns == nil || p.SubjectID == "" || p.IsService() || p.Status != iam.UserActive || !p.CanAccessWorkspace(workspace) {
		return ConversationDetail{}, ErrForbidden
	}
	d, err := a.turns.GetConversation(ctx, p.SubjectID, workspace, id)
	if err != nil {
		return d, err
	}
	if d.Conversation.UserID != p.SubjectID || d.Conversation.WorkspaceID != workspace {
		return ConversationDetail{}, ErrForbidden
	}
	return d, nil
}

func recallScanBoundary(a, b api.RecallTurnPage) (*api.RecallTurn, error) {
	var boundary *api.RecallTurn
	for _, page := range []api.RecallTurnPage{a, b} {
		if !page.HasMore {
			continue
		}
		c, err := api.ParseRecallTurnCursor(page.NextCursor)
		if err != nil || c.TurnID == "" {
			return nil, ErrInvalid
		}
		v := api.RecallTurn{TurnID: c.TurnID, CreatedAt: c.CreatedAt}
		if boundary == nil || recallBefore(*boundary, v) {
			boundary = &v
		}
	}
	return boundary, nil
}
func boundedRecallItems(items []api.RecallTurn, boundary *api.RecallTurn) []api.RecallTurn {
	out := []api.RecallTurn{}
	seen := map[string]bool{}
	for _, v := range items {
		if boundary != nil && recallBefore(v, *boundary) {
			continue
		}
		if !seen[v.TurnID] {
			out = append(out, v)
			seen[v.TurnID] = true
		}
	}
	return out
}
