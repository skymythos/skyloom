// Package tasksource 将真实 Task 审批适配为公共事项；不持有独立审批权限名单。
package tasksource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"strings"
	"time"
)

const Kind = "task_completion_approval"

type TaskPort interface {
	ListInteractionTasks(context.Context, string, int) (taskcontract.InteractionTaskPage, error)
	GetInteractionTask(context.Context, string, string) (taskcontract.InteractionTask, error)
	GetApprovalExecution(context.Context, string, string) (runnerport.Execution, error)
	DecideCompletionApprovalAuthorized(context.Context, taskcontract.CompletionApprovalInput, func(context.Context) error) (runnerport.Execution, error)
	GetCompletionApprovalResult(context.Context, taskcontract.CompletionApprovalInput) (runnerport.CommandResult, error)
	ReconcileCompletionApproval(context.Context, taskcontract.CompletionApprovalInput) (runnerport.CommandResult, error)
}
type Source struct {
	tasks     TaskPort
	store     interaction.ItemStore
	authorize interaction.ReceiptAuthorizer
}

func New(tasks TaskPort, store interaction.ItemStore, authorize interaction.ReceiptAuthorizer) (*Source, error) {
	if tasks == nil || store == nil || authorize == nil {
		return nil, interaction.ErrInvalid
	}
	if hookRegistrar, ok := tasks.(interface {
		SetTaskDeletedHook(func(context.Context, string, string) error)
	}); ok {
		if invalidator, ok := store.(interface {
			InvalidateResource(context.Context, string, string, string, time.Time) error
		}); ok {
			hookRegistrar.SetTaskDeletedHook(func(ctx context.Context, workspaceID, taskID string) error {
				return invalidator.InvalidateResource(ctx, workspaceID, Kind, taskID, time.Now().UTC())
			})
		}
	}
	return &Source{tasks, store, authorize}, nil
}

func (s *Source) TaskSummaryRevision(ctx context.Context, scope interaction.Scope) (string, error) {
	reader, ok := s.tasks.(interface {
		InteractionTaskViewRevision(context.Context, string, string) (string, error)
	})
	if !ok {
		return "", nil
	}
	if err := s.authorize(ctx, scope); err != nil {
		return "", err
	}
	return reader.InteractionTaskViewRevision(ctx, scope.ActorUserID, scope.WorkspaceID)
}

func summaryTaskIDs(scope interaction.Scope, items []interaction.Item) ([]string, error) {
	ids := make([]string, len(items))
	for i, item := range items {
		if item.SourceKind != Kind || item.WorkspaceID != scope.WorkspaceID || item.State != "pending" || item.SourceRef.ResourceID == "" {
			return nil, interaction.ErrUnavailable
		}
		ids[i] = item.SourceRef.ResourceID
	}
	return ids, nil
}

type taskGenerationReader interface {
	InteractionTaskGenerations(context.Context, string, string, []string) (map[string]uint64, error)
}

func (s *Source) SupportsSummaryWindow() bool {
	_, ok := s.tasks.(taskGenerationReader)
	return ok
}

func (s *Source) VisibleTaskSummaries(ctx context.Context, scope interaction.Scope, items []interaction.Item) ([]interaction.Item, error) {
	ids, err := summaryTaskIDs(scope, items)
	if err != nil {
		return nil, err
	}
	reader, ok := s.tasks.(taskGenerationReader)
	if !ok {
		return s.authorizeIndividually(ctx, scope, items)
	}
	if err := s.authorize(ctx, scope); err != nil {
		return nil, err
	}
	generations, err := reader.InteractionTaskGenerations(ctx, scope.ActorUserID, scope.WorkspaceID, ids)
	if err != nil {
		return nil, err
	}
	visible := make([]interaction.Item, 0, len(items))
	for _, item := range items {
		ref := item.SourceRef
		if ref.ExecutionGeneration > 0 && generations[ref.ResourceID] == ref.ExecutionGeneration {
			visible = append(visible, item)
		}
	}
	return visible, nil
}

func (s *Source) authorizeIndividually(ctx context.Context, scope interaction.Scope, items []interaction.Item) ([]interaction.Item, error) {
	visible := make([]interaction.Item, 0, len(items))
	for _, item := range items {
		if err := s.AuthorizeItem(ctx, scope, item); err != nil {
			if errors.Is(err, interaction.ErrNotFound) {
				continue
			}
			return nil, err
		}
		visible = append(visible, item)
	}
	return visible, nil
}

func (s *Source) AuthorizeItem(ctx context.Context, scope interaction.Scope, item interaction.Item) error {
	if scope.WorkspaceID == "" || scope.ActorUserID == "" || item.WorkspaceID != scope.WorkspaceID || item.SourceKind != Kind {
		return interaction.ErrForbidden
	}
	if err := s.authorize(ctx, scope); err != nil {
		return err
	}
	_, err := s.tasks.GetInteractionTask(ctx, scope.WorkspaceID, item.SourceRef.ResourceID)
	if errors.Is(err, taskcontract.ErrTaskNotFound) {
		return interaction.ErrNotFound
	}
	return err
}
func digest(value any) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func project(task taskcontract.InteractionTask, pending runnerport.PendingApproval) interaction.Item {
	version := digest(struct {
		Workspace, Task string
		Pending         runnerport.PendingApproval
	}{task.WorkspaceID, task.TaskID, pending})
	item := interaction.Item{ItemID: "task-approval:" + version, WorkspaceID: task.WorkspaceID, RecipientUserID: task.CreatedByUserID, SourceKind: Kind,
		SourceRef:      interaction.SourceRef{ResourceID: task.TaskID, RequestID: pending.ID, WorkNodeID: pending.WorkNodeID, ExecutionGeneration: pending.ExecutionGeneration, ArtifactDigest: pending.Artifact.Digest},
		RequestVersion: version, Title: task.Title, State: "pending", RequestedAt: pending.RequestedAt, ObservedAt: time.Now().UTC(), Freshness: "fresh", Actions: actions(), Evidence: interaction.Evidence{Name: pending.Artifact.Name, Path: pending.Artifact.Path, Digest: pending.Artifact.Digest}}
	if !pending.ExpiresAt.IsZero() {
		expires := pending.ExpiresAt
		item.ExpiresAt = &expires
		if !time.Now().Before(expires) {
			item.State = "invalidated"
			item.Actions = []interaction.Action{}
		}
	}
	item.ViewRevision = projectionRevision(item)
	return item
}
func actions() []interaction.Action {
	return []interaction.Action{{ActionID: "approve", Label: "批准", RequiresReason: false}, {ActionID: "request_changes", Label: "要求修改", RequiresReason: true}, {ActionID: "reject", Label: "拒绝", RequiresReason: true}}
}
func validPending(p runnerport.PendingApproval) bool {
	return p.RequestVersionSupported && p.ID != "" && p.WorkNodeID != "" && p.ExecutionGeneration > 0 && p.Artifact.Digest != "" && !p.RequestedAt.IsZero()
}
func (s *Source) RefreshItem(ctx context.Context, item interaction.Item) (interaction.Item, error) {
	task, err := s.tasks.GetInteractionTask(ctx, item.WorkspaceID, item.SourceRef.ResourceID)
	if err != nil {
		return interaction.Item{}, err
	}
	execution, err := s.tasks.GetApprovalExecution(ctx, item.WorkspaceID, item.SourceRef.ResourceID)
	if err != nil {
		return interaction.Item{}, err
	}
	if pending := execution.PendingApproval; pending != nil {
		if !validPending(*pending) {
			return interaction.Item{}, interaction.ErrUnavailable
		}
		current := project(task, *pending)
		if current.ItemID == item.ItemID {
			return current, nil
		}
	}
	// 已无同一 incarnation 请求：旧事项关闭，且只从真实决定日志生成结果。
	item.State = "resolved"
	item.Actions = []interaction.Action{}
	item.Freshness = "fresh"
	item.ObservedAt = time.Now().UTC()
	for _, record := range execution.ApprovalJournal {
		if matchesItem(record, item) {
			item.DomainOutcome = outcome(record)
			break
		}
	}
	item.ViewRevision = projectionRevision(item)
	return item, nil
}

// RefreshResource 提供带 taskId 列表的有界即时发现；资格校验先于来源读取。
func (s *Source) RefreshResource(ctx context.Context, scope interaction.Scope, taskID string) error {
	if err := s.authorize(ctx, scope); err != nil {
		return err
	}
	task, err := s.tasks.GetInteractionTask(ctx, scope.WorkspaceID, taskID)
	if errors.Is(err, taskcontract.ErrTaskNotFound) {
		return interaction.ErrNotFound
	}
	if err != nil {
		return err
	}
	return s.observeTask(ctx, task)
}
func (s *Source) observeTask(ctx context.Context, task taskcontract.InteractionTask) error {
	execution, err := s.tasks.GetApprovalExecution(ctx, task.WorkspaceID, task.TaskID)
	if err != nil {
		return err
	}
	if execution.PendingApproval != nil {
		if !validPending(*execution.PendingApproval) {
			return interaction.ErrUnavailable
		}
		if err = s.store.UpsertItem(ctx, project(task, *execution.PendingApproval)); err != nil {
			return err
		}
	}
	// 每轮仅处理一页旧投影，下一轮及详情读取继续收敛；不宣称全量已同步。
	previous, _, err := s.store.ListStoredItems(ctx, task.WorkspaceID, interaction.ListOptions{TaskID: task.TaskID, Limit: 100})
	if err != nil {
		return err
	}
	for _, item := range previous {
		if execution.PendingApproval != nil && project(task, *execution.PendingApproval).ItemID == item.ItemID {
			continue
		}
		refreshed := item
		refreshed.State = "resolved"
		refreshed.Actions = []interaction.Action{}
		refreshed.Freshness = "fresh"
		refreshed.ObservedAt = time.Now().UTC()
		for _, record := range execution.ApprovalJournal {
			if matchesItem(record, item) {
				refreshed.DomainOutcome = outcome(record)
				break
			}
		}
		refreshed.ViewRevision = projectionRevision(refreshed)
		if err = s.store.UpsertItem(ctx, refreshed); err != nil {
			return err
		}
	}
	return nil
}

// ScanPage 不吞错误；单个 Runner 失联不阻挡持久游标继续枚举其它 Task。
func (s *Source) ScanPage(ctx context.Context, cursor string, limit int) (string, error) {
	page, err := s.tasks.ListInteractionTasks(ctx, cursor, limit)
	if err != nil {
		return cursor, err
	}
	var failures []error
	for _, task := range page.Tasks {
		taskCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = s.observeTask(taskCtx, task)
		cancel()
		if err != nil {
			failures = append(failures, fmt.Errorf("observe task %s: %w", task.TaskID, err))
		}
		if ctx.Err() != nil {
			return cursor, ctx.Err()
		}
	}
	return page.NextCursor, errors.Join(failures...)
}

type prepared struct {
	Item  interaction.Item
	Input taskcontract.CompletionApprovalInput
}

func (s *Source) Prepare(ctx context.Context, intent interaction.Intent) (interaction.PreparedAction, error) {
	item, err := s.store.GetStoredItem(ctx, intent.WorkspaceID, intent.ItemID)
	if err != nil {
		return interaction.PreparedAction{}, err
	}
	if err = s.AuthorizeItem(ctx, intent.Scope, item); err != nil {
		return interaction.PreparedAction{}, err
	}
	if intent.RequestVersion != item.RequestVersion {
		return interaction.PreparedAction{}, interaction.ErrVersionConflict
	}
	if item.State != "pending" {
		return interaction.PreparedAction{}, interaction.ErrAlreadyResolved
	}
	for field := range intent.Inputs {
		if field != "reason" {
			return interaction.PreparedAction{}, interaction.ErrInvalid
		}
	}
	reason := strings.TrimSpace(intent.Inputs["reason"])
	switch intent.ActionID {
	case "approve":
	case "request_changes", "reject":
		if reason == "" {
			return interaction.PreparedAction{}, interaction.ErrInvalid
		}
	default:
		return interaction.PreparedAction{}, interaction.ErrInvalid
	}
	if len(reason) > 32768 {
		return interaction.PreparedAction{}, interaction.ErrInvalid
	}
	current, err := s.RefreshItem(ctx, item)
	if err != nil {
		return interaction.PreparedAction{}, fmt.Errorf("%w: %v", interaction.ErrUnavailable, err)
	}
	if current.State != "pending" {
		return interaction.PreparedAction{}, interaction.ErrAlreadyResolved
	}
	if current.RequestVersion != intent.RequestVersion {
		return interaction.PreparedAction{}, interaction.ErrVersionConflict
	}
	if current.ExpiresAt != nil && !time.Now().Before(*current.ExpiresAt) {
		return interaction.PreparedAction{}, interaction.ErrAlreadyResolved
	}
	input := taskcontract.CompletionApprovalInput{WorkspaceID: intent.WorkspaceID, TaskID: item.SourceRef.ResourceID, ApprovalID: item.SourceRef.RequestID, RequestedByUserID: intent.ActorUserID, ExpectedExecutionGeneration: item.SourceRef.ExecutionGeneration, Decision: taskcontract.CompletionApprovalDecision(intent.ActionID), Reason: reason, ExpectedArtifactDigest: item.SourceRef.ArtifactDigest, ExpectedRequestedAt: item.RequestedAt, ExpectedWorkNodeID: item.SourceRef.WorkNodeID}
	raw, err := json.Marshal(prepared{Item: item, Input: input})
	return interaction.PreparedAction{SchemaVersion: 1, Payload: raw}, err
}
func (s *Source) decode(op interaction.Operation) (prepared, error) {
	var value prepared
	if op.SchemaVersion != 1 || json.Unmarshal(op.Payload, &value) != nil {
		return prepared{}, interaction.ErrInvalid
	}
	// 身份与来源命令只由不可变操作提供，不接受准备 JSON 覆盖。
	if value.Item.ItemID != op.ItemID || value.Item.RequestVersion != op.RequestVersion || value.Item.WorkspaceID != op.WorkspaceID || value.Input.WorkspaceID != op.WorkspaceID || value.Input.TaskID != value.Item.SourceRef.ResourceID || value.Input.ApprovalID != value.Item.SourceRef.RequestID || value.Input.ExpectedExecutionGeneration != value.Item.SourceRef.ExecutionGeneration || value.Input.ExpectedArtifactDigest != value.Item.SourceRef.ArtifactDigest || !value.Input.ExpectedRequestedAt.Equal(value.Item.RequestedAt) || value.Input.ExpectedWorkNodeID != value.Item.SourceRef.WorkNodeID || string(value.Input.Decision) != op.ActionID || value.Input.Reason != strings.TrimSpace(op.Inputs["reason"]) {
		return prepared{}, interaction.ErrInvalid
	}
	value.Input.RequestedByUserID = op.ActorUserID
	value.Input.IdempotencyKey = op.SourceCommandKey
	return value, nil
}
func (s *Source) Authorize(ctx context.Context, op interaction.Operation) error {
	value, err := s.decode(op)
	if err != nil {
		return err
	}
	return s.AuthorizeItem(ctx, op.Scope, value.Item)
}
func (s *Source) Apply(ctx context.Context, op interaction.Operation) (interaction.Resolution, error) {
	value, err := s.decode(op)
	if err != nil {
		return interaction.Resolution{}, err
	}
	execution, err := s.tasks.DecideCompletionApprovalAuthorized(ctx, value.Input, func(ctx context.Context) error { return s.AuthorizeItem(ctx, op.Scope, value.Item) })
	if err != nil {
		if errors.Is(err, interaction.ErrForbidden) {
			return interaction.Resolution{State: interaction.Rejected, FailureCode: "forbidden"}, nil
		}
		// 此类型化错误只来自 Runner 审批启动前的条件拒绝。仅处理收到的明确响应；
		// 丢响应后的 not_found/无 journal 快照仍不能证明未执行，Lookup保持unknown。
		if errors.Is(err, taskcontract.ErrStageNotResumable) {
			return interaction.Resolution{State: interaction.Rejected, FailureCode: "request_changed"}, nil
		}
		return interaction.Resolution{}, err
	}
	return resolution(execution, op, value)
}
func outcome(record runnerport.ApprovalRecord) json.RawMessage {
	raw, _ := json.Marshal(struct {
		ApprovalID string                      `json:"approvalId"`
		Decision   runnerport.ApprovalDecision `json:"decision"`
		DecidedAt  time.Time                   `json:"decidedAt"`
	}{record.ApprovalID, record.Decision, record.DecidedAt})
	return raw
}
func resolution(execution runnerport.Execution, op interaction.Operation, value prepared) (interaction.Resolution, error) {
	if execution.WorkspaceID != op.WorkspaceID || execution.TaskID != value.Input.TaskID {
		return interaction.Resolution{}, runnerport.ErrProtocolViolation
	}
	for _, record := range execution.ApprovalJournal {
		if record.CommandID == op.SourceCommandKey && record.ApprovalID == value.Input.ApprovalID {
			switch record.Decision {
			case runnerport.ApprovalApprove, runnerport.ApprovalRequestChanges, runnerport.ApprovalReject, runnerport.ApprovalTimeout:
			default:
				return interaction.Resolution{}, runnerport.ErrProtocolViolation
			}
			return interaction.Resolution{State: interaction.Confirmed, Outcome: outcome(record)}, nil
		}
	}
	return interaction.Resolution{}, interaction.ErrUnavailable
}
func (s *Source) Lookup(ctx context.Context, op interaction.Operation) (interaction.LookupResult, error) {
	value, err := s.decode(op)
	if err != nil {
		return interaction.LookupResult{}, err
	}
	result, err := s.tasks.GetCompletionApprovalResult(ctx, value.Input)
	if err != nil {
		return interaction.LookupResult{}, err
	}
	switch result.Status {
	case runnerport.CommandResultNotFound:
		return interaction.LookupResult{State: interaction.OutcomeNotFound}, nil
	case runnerport.CommandResultInProgress:
		return interaction.LookupResult{State: interaction.OutcomeProcessing}, nil
	case runnerport.CommandResultCompleted:
		if result.Execution == nil {
			return interaction.LookupResult{}, runnerport.ErrProtocolViolation
		}
		resolved, err := resolution(*result.Execution, op, value)
		if err != nil {
			return interaction.LookupResult{State: interaction.OutcomeUnknown}, nil
		}
		return interaction.LookupResult{State: interaction.OutcomeConfirmed, Resolution: resolved}, nil
	default:
		return interaction.LookupResult{State: interaction.OutcomeUnknown}, nil
	}
}

// ReconcileResult 在核心持久确认前修复 CP 代次；Lookup 仍保持纯读，且不会重发审批。
func (s *Source) ReconcileResult(ctx context.Context, op interaction.Operation, resolved interaction.Resolution) error {
	value, err := s.decode(op)
	if err != nil {
		return err
	}
	if resolved.State != interaction.Confirmed || value.Input.Decision != taskcontract.CompletionApprovalRequestChanges {
		return nil
	}
	result, err := s.tasks.ReconcileCompletionApproval(ctx, value.Input)
	if err != nil {
		return err
	}
	if result.Status != runnerport.CommandResultCompleted || result.Execution == nil {
		return interaction.ErrUnavailable
	}
	actual, err := resolution(*result.Execution, op, value)
	if err != nil {
		return err
	}
	if string(actual.Outcome) != string(resolved.Outcome) {
		return runnerport.ErrProtocolViolation
	}
	return nil
}

func matchesItem(record runnerport.ApprovalRecord, item interaction.Item) bool {
	return record.ApprovalID == item.SourceRef.RequestID && record.ExecutionGeneration == item.SourceRef.ExecutionGeneration && record.WorkNodeID == item.SourceRef.WorkNodeID && record.ArtifactDigest == item.SourceRef.ArtifactDigest && !record.RequestedAt.IsZero() && record.RequestedAt.Equal(item.RequestedAt)
}

func projectionRevision(item interaction.Item) string {
	item.ObservedAt = time.Time{}
	item.ViewRevision = ""
	return digest(item)
}
