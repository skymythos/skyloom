package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// SetProjectDispatch 绑定持久意图仓储和实时用户解析器；生产后台从此端口恢复，不依赖请求存活。
func (a *Application) SetProjectDispatch(repository ProjectDispatchRepository, principals ProjectDispatchPrincipalResolver) error {
	if a == nil || repository == nil || principals == nil {
		return ErrInvalid
	}
	a.dispatches = repository
	a.dispatchPrincipals = principals
	return nil
}
func dispatchOrganization(p iam.Principal, workspace string) string {
	for _, m := range p.Memberships {
		if m.WorkspaceID == workspace && m.OrganizationID != "" {
			return m.OrganizationID
		}
	}
	// 旧静态主体未携带组织，仍隔离在默认组织而非接受调用方指定。
	return iam.DefaultOrganizationID
}
func dispatchID(p iam.Principal, q ProjectThreadDispatchRequest) string {
	o := ProjectThreadDispatchOperation{ProjectThreadDispatchRequest: q, OrganizationID: dispatchOrganization(p, q.WorkspaceID), UserID: p.SubjectID}
	return "dispatch-" + dispatchHash([]string{dispatchWorkKey(o), strconv.FormatUint(q.OperationRevision, 10)})
}
func dispatchDigest(q ProjectThreadDispatchRequest) string {
	q.ExpectedRevision = 0
	q.RequestID = ""
	return dispatchHash(q)
}
func (a *Application) dispatchParent(ctx context.Context, p iam.Principal, q ProjectThreadDispatchRequest) (Turn, projectThreadScope, error) {
	if p.IsService() || !p.CanAccessWorkspace(q.WorkspaceID) {
		return Turn{}, projectThreadScope{}, ErrForbidden
	}
	detail, err := a.turns.GetConversation(ctx, p.SubjectID, q.WorkspaceID, q.ParentConversationID)
	if err != nil {
		return Turn{}, projectThreadScope{}, err
	}
	var source Turn
	for _, t := range detail.Turns {
		if q.SourceTurnID == "" || t.ID == q.SourceTurnID {
			source = t
		}
	}
	if source.ID == "" {
		return source, projectThreadScope{}, ErrNotFound
	}
	source = mainInputSourceTurn(detail, source)
	scope, err := a.projectThreadScope(ctx, p, source, q.ProjectID)
	return source, scope, err
}

// DispatchProjectThread 只登记持久意图，成功返回 pending_capacity 不是执行受理。
// 例如相同业务键与摘要重试返回原操作；摘要变化返回 ErrIdempotencyConflict，不新建 Thread。
func (a *Application) DispatchProjectThread(ctx context.Context, p iam.Principal, q ProjectThreadDispatchRequest) (ProjectThreadDispatchOperation, error) {
	if a == nil || a.dispatches == nil {
		return ProjectThreadDispatchOperation{}, ErrCapabilityUnavailable
	}
	q, err := normalizeDispatch(q)
	if err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	authority, routeErr := a.RunnerDispatchAuthority(ctx, p, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if routeErr != nil {
		return ProjectThreadDispatchOperation{}, routeErr
	}
	if authority != nil {
		return a.createRunnerDispatch(ctx, p, *authority, q)
	}
	source, scope, err := a.dispatchParent(ctx, p, q)
	if err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	old, err := a.dispatches.GetDispatch(ctx, dispatchID(p, q))
	if err == nil {
		if old.InputSHA256 != dispatchDigest(q) {
			return old.Operation, ErrIdempotencyConflict
		}
		return old.Operation, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return ProjectThreadDispatchOperation{}, err
	}
	record, err := a.newDispatchRecord(ctx, p, q, source, scope)
	if err != nil {
		return record.Operation, err
	}
	return a.persistNewProjectDispatch(ctx, p, source, record)
}
func (a *Application) persistNewProjectDispatch(ctx context.Context, p iam.Principal, source Turn, record dispatchRecord) (ProjectThreadDispatchOperation, error) {
	if record.Operation.Phase == "planned" {
		return record.Operation, nil
	}
	if a.DispatchRootAdmission != nil {
		if err := a.DispatchRootAdmission(ctx, p, source, record.Operation.ProjectID); err != nil {
			return record.Operation, err
		}
	}
	persisted, err := a.dispatches.CreateDispatch(ctx, record)
	return persisted.Operation, err
}

func (a *Application) newDispatchRecord(ctx context.Context, p iam.Principal, q ProjectThreadDispatchRequest, source Turn, scope projectThreadScope) (dispatchRecord, error) {
	now := time.Now().UTC()
	o := ProjectThreadDispatchOperation{ProjectThreadDispatchRequest: q, ID: dispatchID(p, q), OrganizationID: dispatchOrganization(p, q.WorkspaceID), UserID: p.SubjectID, Revision: 1, Phase: "pending_capacity", CreatedAt: now, UpdatedAt: now}
	if scope.project.Archived {
		return dispatchRecord{Operation: o}, ErrConflict
	}
	record := dispatchRecord{Operation: o, InputSHA256: dispatchDigest(q), EnvironmentGeneration: scope.conversation.EnvironmentGeneration, SourceTurn: source.ID, SourceMessageID: source.MessageID, AvailableAt: now}
	if normalizedWorkMode(source.WorkMode) == WorkModePlan {
		record.Operation.Phase = "planned"
		return record, nil
	}
	settings, err := a.dispatchActionSettings(ctx, p, q)
	if err != nil {
		return record, err
	}
	if settings.EffectiveMode == ActionModeConfirmEach {
		record.Operation.Phase = "awaiting_approval"
	}
	if err = a.freezeDispatchThreadIdentity(ctx, p, &record, source, scope); err != nil {
		return record, err
	}
	if record.Operation.ExistingThreadID == "" {
		if err = a.freezeDispatchModel(ctx, p, &record.Operation); err != nil {
			return record, err
		}
	}
	if a.ResolveProjectDispatchMachine != nil {
		machine, e := a.ResolveProjectDispatchMachine(ctx, p.SubjectID, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
		if e != nil {
			return record, e
		}
		ctx = environment.WithMachine(ctx, machine)
	}
	freezeDispatchRecord(ctx, &record, scope)
	return record, nil
}
func freezeDispatchRecord(ctx context.Context, r *dispatchRecord, scope projectThreadScope) {
	o := &r.Operation
	if o.ThreadID == "" {
		o.ThreadID = ThreadResourceID(o.UserID, o.WorkspaceID, o.ProjectID, "work-item-"+dispatchWorkKey(*o))
	}
	if o.Repositories == nil {
		o.Repositories = make([]string, 0, len(scope.project.Repositories))
		for _, repository := range scope.project.Repositories {
			if !slices.Contains(scope.project.DetachedRepositories, repository.Directory) {
				o.Repositories = append(o.Repositories, repository.Directory)
			}
		}
		sort.Strings(o.Repositories)
	}
	r.Target, _ = environment.RuntimeConstraintFromContext(ctx)
	r.MachineID, _ = environment.Selected(ctx)
	o.RequestSHA256 = dispatchHash([]any{dispatchDigest(o.ProjectThreadDispatchRequest), r.Target, r.MachineID, r.EnvironmentGeneration})
}
func (a *Application) dispatchActionSettings(ctx context.Context, p iam.Principal, q ProjectThreadDispatchRequest) (ActionModeSettings, error) {
	if a.actionModes == nil {
		return ActionModeSettings{}, ErrCapabilityUnavailable
	}
	return a.actionModes.Settings(ctx, p.SubjectID, q.WorkspaceID, q.ParentConversationID)
}

// GetProjectThreadDispatch 返回当前主体自身作用域中的派发事实。
func (a *Application) GetProjectThreadDispatch(ctx context.Context, p iam.Principal, workspace, project, parent, workItem string, revision uint64) (ProjectThreadDispatchOperation, error) {
	if a == nil || a.dispatches == nil {
		return ProjectThreadDispatchOperation{}, ErrCapabilityUnavailable
	}
	q := ProjectThreadDispatchRequest{WorkspaceID: workspace, ProjectID: project, ParentConversationID: parent, WorkItemID: workItem, OperationRevision: revision}
	if !validDispatchIDs(q) || revision == 0 {
		return ProjectThreadDispatchOperation{}, ErrInvalid
	}
	if !canReadDispatchScope(p, workspace) {
		return ProjectThreadDispatchOperation{}, ErrForbidden
	}
	authority, routeErr := a.RunnerDispatchAuthority(ctx, p, workspace, project, parent)
	if routeErr != nil {
		return ProjectThreadDispatchOperation{}, routeErr
	}
	if authority != nil {
		value, readErr := a.getRunnerDispatch(ctx, p, *authority, workItem, revision)
		if readErr != nil {
			return ProjectThreadDispatchOperation{}, readErr
		}
		return runnerPublicOperation(value.Operation)
	}
	record, err := a.dispatches.GetDispatch(ctx, dispatchID(p, q))
	if err == nil && !validDispatchPrincipal(p, record.Operation) {
		return ProjectThreadDispatchOperation{}, ErrForbidden
	}
	return record.Operation, err
}
func (a *Application) dispatchDecisionRecord(ctx context.Context, p iam.Principal, q ProjectThreadDispatchDecision) (dispatchRecord, bool, error) {
	o, err := a.GetProjectThreadDispatch(ctx, p, q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.WorkItemID, q.OperationRevision)
	if err != nil {
		return dispatchRecord{}, false, err
	}
	r, err := a.dispatches.GetDispatch(ctx, o.ID)
	if err != nil {
		return r, false, err
	}
	key, digest := dispatchCommandIdentity(q)
	if previous, ok := r.Commands[key]; ok {
		if previous != digest {
			return r, false, ErrIdempotencyConflict
		}
		return r, true, nil
	}
	if o.Revision != q.ExpectedRevision || o.RequestSHA256 != q.RequestSHA256 {
		return r, false, ErrConflict
	}
	if r.Commands == nil {
		r.Commands = map[string]string{}
	}
	r.Commands[key] = digest
	return r, false, nil
}
func dispatchCommandIdentity(q ProjectThreadDispatchDecision) (string, string) {
	digest := dispatchHash(q)
	key := q.RequestID
	if key == "" {
		key = digest
	}
	return key, digest
}

// DecideProjectThreadDispatch 只能由受管用户命令调用；批准同事务开放 outbox，不直接执行 Runner RPC。
func (a *Application) DecideProjectThreadDispatch(ctx context.Context, p iam.Principal, q ProjectThreadDispatchDecision) (ProjectThreadDispatchOperation, error) {
	authority, routeErr := a.RunnerDispatchAuthority(ctx, p, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if routeErr != nil {
		return ProjectThreadDispatchOperation{}, routeErr
	}
	if authority != nil {
		return a.decideRunnerDispatch(ctx, p, *authority, q, false)
	}
	record, replay, err := a.dispatchDecisionRecord(ctx, p, q)
	if err != nil {
		return record.Operation, err
	}
	if replay {
		return record.Operation, nil
	}
	o := &record.Operation
	if o.Phase != "awaiting_approval" {
		return *o, ErrConflict
	}
	if q.Decision != "approve" && q.Decision != "reject" {
		return *o, ErrInvalid
	}
	if q.Decision == "reject" {
		o.Phase = "rejected"
		if record.Submission != nil {
			// 提交结果不明后切入审批，拒绝仍须关闭原 Runner 准入并核对迟到受理。
			o.CancelRequested = true
			o.Phase = "cancel_requested"
		}
	} else {
		o.ApprovedRevision = o.OperationRevision
		o.ApprovedSHA256 = o.RequestSHA256
		o.Phase = "pending_capacity"
	}
	record.AvailableAt = time.Now().UTC()
	record, err = a.dispatches.SaveDispatch(ctx, record, o.Revision, 0, true)
	return record.Operation, err
}

// CancelProjectThreadDispatch 请求停止后续准入；已有受理须由对账确认停止后才返回 cancelled。
func (a *Application) CancelProjectThreadDispatch(ctx context.Context, p iam.Principal, q ProjectThreadDispatchDecision) (ProjectThreadDispatchOperation, error) {
	authority, routeErr := a.RunnerDispatchAuthority(ctx, p, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if routeErr != nil {
		return ProjectThreadDispatchOperation{}, routeErr
	}
	if authority != nil {
		return a.decideRunnerDispatch(ctx, p, *authority, q, true)
	}
	record, replay, err := a.dispatchDecisionRecord(ctx, p, q)
	if err != nil {
		return record.Operation, err
	}
	if replay || dispatchTerminal(record.Operation.Phase) {
		return record.Operation, nil
	}
	record.Operation.CancelRequested = true
	if record.Operation.Phase == "awaiting_approval" && record.Submission == nil {
		record.Operation.Phase = "cancelled"
	} else {
		record.Operation.Phase = "cancel_requested"
	}
	// 撤销正在运行的协调者租约，让它不能再写入新阶段；迟到 RPC 仍由稳定 key 对账。
	revision := record.Operation.Revision
	record.AvailableAt = time.Now().UTC()
	record, err = a.dispatches.SaveDispatch(ctx, record, revision, 0, true)
	return record.Operation, err
}

func dispatchPayload(value any) json.RawMessage { data, _ := json.Marshal(value); return data }

// ListProjectThreadDispatches 包含尚无 Thread 的提案和准备失败，供用户查看与受管批准。
func (a *Application) ListProjectThreadDispatches(ctx context.Context, p iam.Principal, workspace, project, parent string) ([]ProjectThreadDispatchOperation, error) {
	if a == nil || a.dispatches == nil {
		return nil, ErrCapabilityUnavailable
	}
	if !canReadDispatchScope(p, workspace) {
		return nil, ErrForbidden
	}
	records, err := a.dispatchRecordsForScope(ctx, p, workspace, project, parent)
	if err != nil {
		return nil, err
	}
	values := make([]ProjectThreadDispatchOperation, 0, len(records))
	for _, v := range records {
		if v.Operation.OrganizationID == dispatchOrganization(p, workspace) {
			values = append(values, v.Operation)
		}
	}
	return values, nil
}

// 读取持久意图和登记取消不依赖开发机在线。记录只由已核验的主会话创建，
// 当前用户、组织和 Workspace 权限仍实时检查；执行副作用前另核对 Runner 权威。
func canReadDispatchScope(p iam.Principal, workspace string) bool {
	return p.SubjectID != "" && !p.IsService() && p.CanAccessWorkspace(workspace)
}

func validDispatchIDs(q ProjectThreadDispatchRequest) bool {
	for _, id := range []string{q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.WorkItemID} {
		if !validDispatchField(id) {
			return false
		}
	}
	return true
}

func validDispatchField(id string) bool {
	return id != "" && len(id) <= 200 && strings.TrimSpace(id) == id && !strings.ContainsAny(id, "\x00\r\n")
}

func normalizeDispatchCriteria(criteria []string) error {
	for i, v := range criteria {
		criteria[i] = strings.TrimSpace(v)
		if criteria[i] == "" || len(v) > 8000 {
			return ErrInvalid
		}
	}
	return nil
}

func (a *Application) freezeExistingDispatch(ctx context.Context, p iam.Principal, r *dispatchRecord, thread api.Thread) error {
	if thread.State != api.ThreadActive || thread.Archived {
		return ErrConflict
	}
	child, err := a.turns.GetConversationBinding(ctx, p.SubjectID, thread.ID)
	if err != nil {
		return err
	}
	o := &r.Operation
	if o.RuntimeID != "" && o.RuntimeID != child.RuntimeID {
		return ErrConflict
	}
	if o.ModelRef != nil && dispatchHash(o.ModelRef) != dispatchHash(thread.ModelRef) {
		return ErrConflict
	}
	paths := make([]string, 0, len(thread.Repositories))
	for _, repository := range thread.Repositories {
		paths = append(paths, repository.Path)
	}
	sort.Strings(paths)
	if o.Repositories != nil && dispatchHash(o.Repositories) != dispatchHash(paths) {
		return ErrConflict
	}
	o.RuntimeID = child.RuntimeID
	o.ModelRef = thread.ModelRef
	o.Repositories = paths
	return nil
}

func (a *Application) freezeDispatchThreadIdentity(ctx context.Context, p iam.Principal, r *dispatchRecord, source Turn, scope projectThreadScope) error {
	o := &r.Operation
	o.ThreadID = o.ExistingThreadID
	records, err := a.dispatchRecordsForScope(ctx, p, o.WorkspaceID, o.ProjectID, o.ParentConversationID)
	if err != nil {
		return err
	}
	previous := previousDispatchThread(records, o.WorkItemID)
	if previous != "" {
		if o.ThreadID != "" && o.ThreadID != previous {
			return ErrConflict
		}
		o.ThreadID = previous
	}
	if o.ThreadID == "" {
		o.ThreadID = ThreadResourceID(o.UserID, o.WorkspaceID, o.ProjectID, "work-item-"+dispatchWorkKey(*o))
	}
	thread, err := a.ownedProjectThread(ctx, p, source, scope, o.ThreadID)
	if errors.Is(err, ErrNotFound) && o.ExistingThreadID == "" && previous == "" {
		return validateDispatchRepositoryScope(scope.project, o.Repositories)
	}
	if err != nil {
		return err
	}
	o.ExistingThreadID = o.ThreadID
	return a.freezeExistingDispatch(ctx, p, r, thread)
}

func previousDispatchThread(records []dispatchRecord, work string) string {
	var latest ProjectThreadDispatchOperation
	for _, r := range records {
		if r.Operation.WorkItemID == work && r.Operation.OperationRevision > latest.OperationRevision {
			latest = r.Operation
		}
	}
	return latest.ThreadID
}
