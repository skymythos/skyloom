package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/runtimebridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func enrollmentJSON(item collaborationrun.Enrollment) ([]byte, error) {
	return json.Marshal(map[string]string{
		"commandId": item.CommandID, "agentId": item.AgentID, "releaseId": item.ReleaseID,
		"sessionId": item.SessionID, "state": item.State, "reason": item.Reason,
	})
}

func (a *roleAutoRuntime) AdvanceEnrollment(ctx context.Context, enrollment collaborationrun.Enrollment) error {
	if a == nil || a.repo == nil || a.service == nil {
		return collaborationrun.ErrAuthorityDependency
	}
	root, err := a.repo.GetRoot(ctx, enrollment.RootID)
	if err != nil {
		return err
	}
	principal, err := a.authority.owner(ctx, root.OwnerUserID, root.WorkspaceID)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]string{"commandId": enrollment.CommandID, "agentId": enrollment.AgentID, "releaseId": enrollment.ReleaseID, "replaceSessionId": enrollment.ReplacementOf})
	_, err = a.ensureLedMember(ctx, principal, root, raw)
	return err
}

func (a *roleAutoRuntime) LedService() *collaborationrun.Service { return a.service }

// webLedBridge 把同一套招募与委派接到 Web Main 回合工具。旧推荐确认路径保持不变。
type webLedBridge struct{ auto *roleAutoRuntime }

// NewConversationContract 仅使用首轮准入携带的服务端会话事实，不提前读取持久化记录。
// 新会话不可能已有推荐或在途 Work；续聊仍走 TurnContract 保留旧合同和依赖失败。
func (b webLedBridge) NewConversationContract(_ context.Context, principal identity.Principal, conversation api.Conversation) (runtimebridge.TurnContract, error) {
	if b.auto == nil || b.auto.roles == nil {
		return 0, collaborationrun.ErrInvalid
	}
	if principal.SubjectID == "" || conversation.ID == "" || conversation.UserID != principal.SubjectID || !principal.CanAccessWorkspace(conversation.WorkspaceID) || conversation.Type != string(workspaceagent.ConversationTypeAgentSession) {
		return 0, collaborationrun.ErrForbidden
	}
	return selectTurnContract(false, collaborationrun.Root{}, false, conversation.AgentBotID, conversation.UserID, principal.SubjectID), nil
}

func (b webLedBridge) SearchLed(ctx context.Context, principal identity.Principal, workspaceID, _, query string) (json.RawMessage, error) {
	if b.auto == nil || b.auto.roles == nil {
		return nil, collaborationrun.ErrInvalid
	}
	hub, ok := b.auto.roles.(*collaboration.Service)
	if !ok {
		return nil, collaborationrun.ErrInvalid
	}
	agents, err := hub.Discover(ctx, principal, workspaceID, query)
	if err != nil {
		return nil, err
	}
	employees := []employee.View{}
	if directory, ok := b.auto.employees.(interface {
		Candidates(context.Context, identity.Principal, employee.ExecutionScope) ([]employee.View, error)
	}); ok {
		employees, err = directory.Candidates(ctx, principal, employee.ExecutionScope{WorkspaceID: workspaceID})
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]any{"agents": webRoleSearchAgents(agents), "employees": webRoleSearchEmployees(employees, query)})
}

const webRoleSearchLimit = 20

func webRoleSearchAgents(agents []collaboration.AgentSummary) []map[string]string {
	results := make([]map[string]string, 0, min(len(agents), webRoleSearchLimit))
	for _, agent := range agents {
		if agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
			continue
		}
		results = append(results, map[string]string{"assetId": agent.AssetID, "name": webRoleSearchLabel(agent.Name),
			"displayName": webRoleSearchLabel(agent.DisplayName), "releaseId": agent.ReleaseID, "latestVersion": agent.LatestVersion,
			"description": webRoleSearchLabel(agent.Description)})
		if len(results) == webRoleSearchLimit {
			break
		}
	}
	return results
}

func webRoleSearchEmployees(employees []employee.View, query string) []map[string]string {
	results := make([]map[string]string, 0, min(len(employees), webRoleSearchLimit))
	query = strings.ToLower(strings.TrimSpace(query))
	for _, item := range employees {
		if !strings.Contains(strings.ToLower(item.DisplayName+" "+item.Responsibility), query) {
			continue
		}
		results = append(results, map[string]string{"employeeId": item.EmployeeID, "displayName": webRoleSearchLabel(item.DisplayName),
			"responsibility": webRoleSearchLabel(item.Responsibility), "readiness": string(item.Readiness.State)})
		if len(results) == webRoleSearchLimit {
			break
		}
	}
	return results
}

func webRoleSearchLabel(s string) string {
	runes := []rune(s)
	return string(runes[:min(len(runes), 80)])
}

func (b webLedBridge) EnsureLedMember(ctx context.Context, principal identity.Principal, workspaceID, conversationID, turnID string, raw json.RawMessage) (json.RawMessage, error) {
	if !validWebEnrollmentIdentity(raw) {
		return nil, collaborationrun.ErrInvalid
	}
	root, err := b.fusionRoot(ctx, principal, workspaceID, conversationID, turnID, true)
	if err != nil {
		return nil, err
	}
	return b.auto.ensureLedMember(ctx, principal, root, raw)
}

func validWebEnrollmentIdentity(raw json.RawMessage) bool {
	var input struct {
		EmployeeID string `json:"employeeId"`
		AgentID    string `json:"agentId"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return false
	}
	if strings.TrimSpace(input.EmployeeID) != input.EmployeeID || strings.TrimSpace(input.AgentID) != input.AgentID {
		return false
	}
	if input.EmployeeID == "" || input.AgentID == "" {
		return input.EmployeeID != "" || input.AgentID != ""
	}
	return input.EmployeeID == input.AgentID
}

func (b webLedBridge) TurnContract(ctx context.Context, principal identity.Principal, workspaceID, conversationID, _ string) (runtimebridge.TurnContract, error) {
	if b.auto == nil || b.auto.roles == nil {
		return 0, collaborationrun.ErrInvalid
	}
	state, err := b.auto.roles.List(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return 0, err
	}
	if hasPendingRecommendations(state.Recommendations) {
		return runtimebridge.TurnContractLegacy, nil
	}
	return b.resolveActiveTurnContract(ctx, principal, workspaceID, conversationID)
}

func hasPendingRecommendations(items []collaboration.Recommendation) bool {
	for _, item := range items {
		if item.Status == collaboration.RecommendationPending {
			return true
		}
	}
	return false
}

func (b webLedBridge) resolveActiveTurnContract(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (runtimebridge.TurnContract, error) {
	if b.auto.service == nil || b.auto.conversations == nil {
		return 0, collaborationrun.ErrInvalid
	}
	root, found, err := b.lookupActiveRoot(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return 0, err
	}
	agentBotID, ownerID, err := b.readConversationOwner(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return 0, err
	}
	return selectTurnContract(false, root, found, agentBotID, ownerID, principal.SubjectID), nil
}

func (b webLedBridge) lookupActiveRoot(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (collaborationrun.Root, bool, error) {
	root, err := b.auto.service.ResolveOwnerWork(ctx, principal, collaborationrun.WorkRouteQuery{OwnerUserID: principal.SubjectID, WorkspaceID: workspaceID, ConversationID: conversationID})
	if err == nil {
		return root, true, nil
	}
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return collaborationrun.Root{}, false, nil
	}
	return collaborationrun.Root{}, false, err
}

func (b webLedBridge) readConversationOwner(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (string, string, error) {
	detail, err := b.auto.conversations.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return "", "", err
	}
	if detail.Conversation.ID == conversationID && detail.Conversation.WorkspaceID == workspaceID {
		return detail.Conversation.AgentBotID, detail.Conversation.UserID, nil
	}
	return "", "", nil
}

// selectTurnContract 让旧 pending 和在途旧根继续走确认目录；只有本人 Fusion Bot 的新请求或在途新根走自动招募。
func selectTurnContract(pending bool, root collaborationrun.Root, found bool, agentBotID, ownerID, callerID string) runtimebridge.TurnContract {
	if pending {
		return runtimebridge.TurnContractLegacy
	}
	if found && !root.State.Terminal() {
		if root.ContractVersion == collaborationrun.ContractFusionBot {
			return runtimebridge.TurnContractFusion
		}
		return runtimebridge.TurnContractLegacy
	}
	if agentBotID == workspaceagent.FusionBotAgentID && ownerID == callerID && callerID != "" {
		return runtimebridge.TurnContractFusion
	}
	return runtimebridge.TurnContractLegacy
}

func (b webLedBridge) DelegateLed(ctx context.Context, principal identity.Principal, workspaceID, conversationID, turnID string, raw json.RawMessage) (json.RawMessage, error) {
	var q struct {
		SessionID   string `json:"sessionId"`
		Instruction string `json:"instruction"`
		ReworkOf    string `json:"reworkOf"`
	}
	if json.Unmarshal(raw, &q) != nil || q.SessionID == "" {
		return nil, collaborationrun.ErrInvalid
	}
	q.Instruction = strings.TrimSpace(q.Instruction)
	if q.Instruction == "" || len(q.Instruction) > 16000 {
		return nil, collaborationrun.ErrInvalid
	}
	root, err := b.delegateRoot(ctx, principal, workspaceID, conversationID, turnID, q.SessionID, q.ReworkOf)
	if err != nil {
		return nil, err
	}
	id := "web-" + roleAutoDigest([]string{root.ID, turnID, q.SessionID, q.Instruction, q.ReworkOf})[:40]
	request := collaborationrun.DispatchRequest{RootID: root.ID, CoordinatorID: root.CoordinatorID, DelegationID: id, TargetSessionID: q.SessionID, Instruction: q.Instruction, ReworkOf: q.ReworkOf}
	d, err := b.auto.service.Dispatch(ctx, principal, request, b.auto.control)
	if errors.Is(err, collaborationrun.ErrTargetNotInRoot) && q.ReworkOf == "" {
		if err := b.auto.enrollWebDelegateTarget(ctx, principal, root, q.SessionID); err != nil {
			return nil, err
		}
		d, err = b.auto.service.Dispatch(ctx, principal, request, b.auto.control)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"invocationId": d.ID, "sessionId": d.TargetSessionID, "status": d.State})
}

// delegateRoot 只在首次委派已加入本会话的成员时开立 Work；新根仍须通过本轮真人消息证明。
func (b webLedBridge) delegateRoot(ctx context.Context, principal identity.Principal, workspaceID, conversationID, turnID, sessionID, reworkOf string) (collaborationrun.Root, error) {
	root, err := b.fusionRoot(ctx, principal, workspaceID, conversationID, turnID, false)
	if !errors.Is(err, collaborationrun.ErrNotFound) || reworkOf != "" {
		return root, err
	}
	session, err := b.auto.webDelegateSession(ctx, principal, workspaceID, conversationID, sessionID)
	if err != nil {
		return collaborationrun.Root{}, err
	}
	if err := b.preflightDelegateRoot(ctx, principal, workspaceID, conversationID, turnID, session); err != nil {
		return collaborationrun.Root{}, err
	}
	return b.fusionRoot(ctx, principal, workspaceID, conversationID, turnID, true)
}

// preflightDelegateRoot 在写入 Work 前核实当前真人来源、实时目标和员工配置。
func (b webLedBridge) preflightDelegateRoot(ctx context.Context, principal identity.Principal, workspaceID, conversationID, turnID string, session collaboration.Session) error {
	authority := b.auto.authority
	source, err := authority.turnSource(ctx, principal, workspaceID, conversationID, turnID)
	if err != nil {
		return err
	}
	proof, err := authority.ProveRoot(ctx, principal, collaborationrun.RootProofRequest{Source: source, WorkspaceID: workspaceID, ConversationID: conversationID, TurnID: turnID})
	if err != nil {
		return err
	}
	if proof.FusionBotID != collaborationrun.FusionBotAgentID || proof.MainSessionID != conversationID {
		return collaborationrun.ErrRootAuthorityRejected
	}
	scope := collaborationrun.TargetScope{OrganizationID: proof.OrganizationID, WorkspaceID: workspaceID, ConversationID: conversationID,
		OwnerUserID: proof.OwnerUserID, Audience: proof.Audience}
	live, err := authority.CurrentTarget(ctx, principal, scope, session.ID)
	if err != nil {
		return err
	}
	if !matchesWebDelegateTarget(live, session) {
		return collaborationrun.ErrTargetMismatch
	}
	if live.AgentID == proof.FusionBotID {
		return collaborationrun.ErrSelfDelegation
	}
	if session.Agent.IdentitySource != "employee" {
		return nil
	}
	rootScope := collaborationrun.Root{WorkspaceID: workspaceID, Project: proof.Project, Audience: proof.Audience}
	_, err = b.auto.webDelegateEmployeeProfile(ctx, principal, rootScope, session)
	return err
}

func matchesWebDelegateTarget(live collaborationrun.Participant, session collaboration.Session) bool {
	return live.SessionID == session.ID && live.AgentID == session.Agent.AssetID &&
		live.ReleaseID == session.Agent.ReleaseID && live.ReleaseDigest == session.Agent.ReleaseDigest
}

func (b webLedBridge) fusionRoot(ctx context.Context, principal identity.Principal, workspaceID, conversationID, turnID string, open bool) (collaborationrun.Root, error) {
	if b.auto == nil || b.auto.service == nil {
		return collaborationrun.Root{}, collaborationrun.ErrInvalid
	}
	root, found, err := b.lookupActiveRoot(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return collaborationrun.Root{}, err
	}
	if found {
		return b.bindFusionRoot(ctx, principal, root, turnID)
	}
	if !open {
		return collaborationrun.Root{}, collaborationrun.ErrNotFound
	}
	source, err := b.auto.authority.turnSource(ctx, principal, workspaceID, conversationID, turnID)
	if err != nil {
		return collaborationrun.Root{}, err
	}
	root, err = b.auto.service.OpenRoot(ctx, principal, collaborationrun.OpenRootRequest{
		Proof:                collaborationrun.RootProofRequest{Source: source, WorkspaceID: workspaceID, ConversationID: conversationID, TurnID: turnID},
		ContractVersion:      collaborationrun.ContractFusionBot,
		CoordinatorSessionID: conversationID,
	})
	if err != nil {
		return collaborationrun.Root{}, err
	}
	return b.bindFusionRoot(ctx, principal, root, turnID)
}

func (b webLedBridge) bindFusionRoot(ctx context.Context, principal identity.Principal, root collaborationrun.Root, turnID string) (collaborationrun.Root, error) {
	if root.ContractVersion != collaborationrun.ContractFusionBot {
		return collaborationrun.Root{}, collaborationrun.ErrConflict
	}
	if err := b.auto.bindNativeTurn(ctx, principal, root, turnID); err != nil {
		return collaborationrun.Root{}, err
	}
	return root, nil
}

func (a *roleAutoRuntime) retireEditedEmployee(ctx context.Context, principal identity.Principal, rootID string, member collaborationrun.Participant) error {
	if member.MembershipState != collaborationrun.MembershipActive {
		return nil
	}
	latest, err := a.repo.GetRoot(ctx, rootID)
	if err != nil {
		return err
	}
	_, err = a.service.RetireMember(ctx, principal, rootID, member.SessionID, latest.ParticipantSetRevision)
	return err
}
