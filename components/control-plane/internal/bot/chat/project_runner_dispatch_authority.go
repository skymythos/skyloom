package workspaceagent

import (
	"context"
	"encoding/json"

	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func runnerScope(p iam.Principal, workspace, project, parent string) native.ProjectDispatchAuthority {
	return native.ProjectDispatchAuthority{OrganizationID: dispatchOrganization(p, workspace), UserID: p.SubjectID, WorkspaceID: workspace, ProjectID: project, ParentConversationID: parent}
}

// PrepareRunnerDispatchScope 只给已协商新协议的主会话一次性选主，存量 PG scope 继续旧路径。
func (a *Application) PrepareRunnerDispatchScope(ctx context.Context, p iam.Principal, run native.RunRequest, accepted api.Accept) (*native.ProjectDispatchAuthority, error) {
	repo, ok := a.dispatches.(runnerDispatchRegistry)
	if !ok {
		return nil, nil
	}
	var turn Turn
	if err := convertLocal(accepted.Turn, &turn); err != nil {
		return nil, err
	}
	scope, err := a.projectThreadScope(ctx, p, turn, accepted.Conversation.ProjectID)
	if err != nil {
		return nil, err
	}
	value, err := a.runnerDispatchScopeTarget(ctx, p, run.WorkspaceID, scope.project.ID, run.ConversationID)
	if err != nil {
		return nil, err
	}
	authority, err := repo.ClaimRunnerDispatchAuthority(ctx, value)
	if err != nil || authority == nil {
		return authority, err
	}
	if err = validateRunnerDispatchTarget(*authority, value.MachineID); err != nil {
		return nil, err
	}
	if _, err = a.CallRunnerProjectDispatch(ctx, p, api.DispatchActivate, api.ProjectDispatchCommand{Authority: *authority}); err != nil {
		return nil, err
	}
	if err = a.registerProjectWorkbenchMutation(ctx, p, api.Request{Operation: "project.main.bind", WorkspaceID: run.WorkspaceID, ProjectID: scope.project.ID}, dispatchPayload(scope.project)); err != nil {
		return nil, err
	}
	return authority, nil
}

func (a *Application) runnerDispatchScopeTarget(ctx context.Context, p iam.Principal, workspace, project, parent string) (native.ProjectDispatchAuthority, error) {
	value := runnerScope(p, workspace, project, parent)
	if a.ResolveProjectDispatchMachine == nil {
		return value, nil
	}
	var err error
	value.MachineID, err = a.ResolveProjectDispatchMachine(ctx, p.SubjectID, workspace, project, parent)
	if err != nil || value.MachineID == "" {
		return value, err
	}
	// 个人机器缺少受信回收端点，只保留已有 PG 历史进入原子 legacy 选主。
	records, err := a.dispatches.ListDispatches(ctx, p.SubjectID, workspace, project, parent)
	if err != nil {
		return value, err
	}
	if !containsRunnerLegacyScope(records, value) {
		return value, ErrCapabilityUnavailable
	}
	return value, nil
}

func validateRunnerDispatchTarget(authority native.ProjectDispatchAuthority, machine string) error {
	if authority.MachineID != machine {
		return ErrConflict
	}
	if authority.MachineID != "" {
		return ErrCapabilityUnavailable
	}
	return nil
}

func containsRunnerLegacyScope(records []dispatchRecord, scope native.ProjectDispatchAuthority) bool {
	for _, record := range records {
		if dispatchScopeKey(record.Operation) == runnerAuthorityKey(scope) {
			return true
		}
	}
	return false
}

func (a *Application) RunnerDispatchAuthority(ctx context.Context, p iam.Principal, workspace, project, parent string) (*native.ProjectDispatchAuthority, error) {
	if !canReadDispatchScope(p, workspace) {
		return nil, ErrForbidden
	}
	repo, ok := a.dispatches.(runnerDispatchRegistry)
	if !ok {
		return nil, nil
	}
	return repo.RunnerDispatchAuthority(ctx, runnerScope(p, workspace, project, parent))
}

// RunnerDispatchAuthorities 有界轮转已确定由 Runner 拥有的主会话，不按 owner 合并机器。
func (a *Application) RunnerDispatchAuthorities(ctx context.Context) ([]native.ProjectDispatchAuthority, error) {
	if a == nil || a.isPGAuthorityActive() {
		return nil, nil
	}
	repo, ok := a.dispatches.(runnerDispatchRegistry)
	if !ok {
		return nil, nil
	}
	return repo.RunnerDispatchAuthorities(ctx)
}

// CallRunnerProjectDispatch 复用当前主体和已绑定机器的受控连接，不在失败时回退到 PG。
func (a *Application) CallRunnerProjectDispatch(ctx context.Context, p iam.Principal, operation string, command api.ProjectDispatchCommand) (json.RawMessage, error) {
	scope := command.Authority
	if !canReadDispatchScope(p, scope.WorkspaceID) || scope.UserID != p.SubjectID || scope.OrganizationID != dispatchOrganization(p, scope.WorkspaceID) || scope.Epoch == 0 {
		return nil, ErrForbidden
	}
	repo, ok := a.turns.repository.(projectRepository)
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	ctx = environment.WithMachine(iam.WithPrincipal(ctx, p), scope.MachineID)
	return repo.CallProject(ctx, p.SubjectID, api.Request{Operation: operation, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ConversationID: scope.ParentConversationID, Value: dispatchPayload(command)})
}

// RunnerDispatchApproved 只信任平台保存的人工决定，批准绑定 scope epoch 与冻结要求摘要。
func (a *Application) RunnerDispatchApproved(ctx context.Context, p iam.Principal, record api.ProjectDispatchRecord) (bool, error) {
	authority, err := a.RunnerDispatchAuthority(ctx, p, record.Operation.WorkspaceID, record.Operation.ProjectID, record.Operation.ParentConversationID)
	if err != nil {
		return false, err
	}
	if authority == nil || *authority != record.Authority {
		return false, ErrForbidden
	}
	repo := a.dispatches.(runnerDispatchRegistry)
	if err = recoverRunnerDispatchDecisions(ctx, repo, record); err != nil {
		return false, err
	}
	return repo.RunnerDispatchApproved(ctx, *authority, record.Operation)
}
