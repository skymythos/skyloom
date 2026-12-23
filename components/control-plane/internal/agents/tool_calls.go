package agentsservice

import (
	"context"
	"errors"
	"strconv"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

var errToolSyncPending = errors.New("tool trace still synchronizing")

const (
	// FailureSandboxLost 与 FailureSandboxDeadline 保留历史已落库 Run 的失败码，用于判断轨迹是否部分缺失。
	FailureSandboxLost     = "sandbox_lost"
	FailureSandboxDeadline = "sandbox_deadline_exceeded"
)

type toolTraceStore interface {
	ToolCursor(context.Context, string, string, uint64) (uint64, error)
	SaveToolCalls(context.Context, automation.Run, []automation.ToolCall) error
	ListToolCalls(context.Context, string, string, string, string, int64) (automation.ToolCallPage, error)
	ReadToolCall(context.Context, string, string, string, string) (automation.ToolCall, error)
}
type toolTraceWorker interface {
	ToolCalls(context.Context, string, string, uint64) (automation.ToolSyncPage, error)
}

// syncToolCalls 每轮核对同步一页，终态尚有下一页时保留 Sandbox，下一轮继续。
// 已保存的修订可重复传输；正文写入失败或旧写入者拒绝时不推进游标、不保存终态。
func (s *Service) syncToolCalls(ctx, callCtx context.Context, observed automation.Run) error {
	if observed.TraceVersion == 0 {
		return nil
	}
	store, ok := s.Store.(toolTraceStore)
	if !ok {
		return ErrUnavailable
	}
	worker, ok := s.Workers.(toolTraceWorker)
	if !ok {
		return ErrUnavailable
	}
	after, err := store.ToolCursor(ctx, observed.WorkspaceID, observed.ID, observed.RuntimeGeneration)
	if err != nil {
		return err
	}
	page, err := worker.ToolCalls(callCtx, observed.WorkspaceID, observed.ID, after)
	if err != nil {
		return err
	}
	if err = validateToolPage(observed, page, after); err != nil {
		return err
	}
	if err = s.writeToolFacts(ctx, observed, page.Calls); err != nil {
		return err
	}
	if err = store.SaveToolCalls(ctx, observed, page.Calls); err != nil {
		return err
	}
	if automation.JournalStatus(observed.Status) && page.HasMore {
		return errToolSyncPending
	}
	return nil
}

// ListToolCalls 使用 Run 读权限返回有界元数据页，不能从列表取得参数/结果正文。
func (s *Service) ListToolCalls(ctx context.Context, p iam.Principal, workspace, id, node, attempt, cursor string) (automation.ToolCallPage, error) {
	run, err := s.GetRun(ctx, p, workspace, id)
	if err != nil {
		return automation.ToolCallPage{}, err
	}
	after := int64(0)
	if cursor != "" {
		after, err = strconv.ParseInt(cursor, 10, 64)
		if err != nil || after < 0 {
			return automation.ToolCallPage{}, ErrInvalid
		}
	}
	store, ok := s.Store.(toolTraceStore)
	if !ok {
		return automation.ToolCallPage{}, ErrUnavailable
	}
	page, err := store.ListToolCalls(ctx, workspace, id, node, attempt, after)
	if err != nil {
		return page, err
	}
	page.ContentAllowed = toolContentAllowed(p, run)
	page.Availability = toolTraceAvailability(run)
	for i := range page.Items {
		page.Items[i] = visibleToolCall(run, page.Items[i])
	}
	return page, nil
}

func toolContentAllowed(p iam.Principal, run automation.Run) bool {
	if p.SubjectID == run.CreatedBy || p.HasRole(iam.RoleSystemAdmin) {
		return true
	}
	for _, m := range p.Memberships {
		if m.WorkspaceID == run.WorkspaceID && m.Role == iam.WorkspaceAdmin {
			return true
		}
	}
	return false
}

// ToolCallContent 先验证 Run 归属和正文权限，再由存储审计显式读取。callID 不能跨 Run 使用。
func (s *Service) ToolCallContent(ctx context.Context, p iam.Principal, workspace, id, callID string) (automation.ToolCall, error) {
	run, err := s.GetRun(ctx, p, workspace, id)
	if err != nil {
		return automation.ToolCall{}, err
	}
	if !toolContentAllowed(p, run) {
		return automation.ToolCall{}, ErrForbidden
	}
	if len(callID) != 64 {
		return automation.ToolCall{}, ErrInvalid
	}
	store, ok := s.Store.(toolTraceStore)
	if !ok {
		return automation.ToolCall{}, ErrUnavailable
	}
	call, err := store.ReadToolCall(ctx, workspace, id, callID, p.SubjectID)
	return visibleToolCall(run, call), err
}

func visibleToolCall(run automation.Run, call automation.ToolCall) automation.ToolCall {
	if call.Status == "completed" || call.Status == "failed" {
		return call
	}
	for _, node := range run.Nodes {
		for _, attempt := range node.Attempts {
			if attempt.ID == call.AttemptID && attempt.Status != "running" {
				call.Status = "unknown"
				return call
			}
		}
	}
	if run.Status != "running" && run.Status != "canceling" && run.Status != "queued" {
		call.Status = "unknown"
	}
	return call
}

func validateToolPage(observed automation.Run, page automation.ToolSyncPage, after uint64) error {
	previous := after
	for _, call := range page.Calls {
		if call.RuntimeGeneration != observed.RuntimeGeneration || call.Generation > runGeneration(observed) || call.Sequence <= previous || call.ID == "" {
			return ErrConflict
		}
		previous = call.Sequence
	}
	if page.Next != previous || (page.HasMore && len(page.Calls) == 0) {
		return ErrConflict
	}
	return nil
}

func toolTraceAvailability(run automation.Run) string {
	if run.TraceVersion == 0 {
		return "unavailable"
	}
	if !automation.JournalStatus(run.Status) || run.Failure == FailureSandboxLost || run.Failure == FailureSandboxDeadline {
		return "partial"
	}
	return "available"
}
