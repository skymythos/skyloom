package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

// roleAutoExecution 将持久委派转换为既有 managed 执行；不通过 Bot 回调或输出文本递归派发。
type roleAutoExecution struct {
	repo       collaborationrun.Repository
	principals interface {
		ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
	}
	roles interface {
		Delegate(context.Context, identity.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error)
		LookupInvocation(context.Context, identity.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error)
	}
	executions interface {
		Get(context.Context, identity.Principal, string, string, string, *collaboration.ExecutionTarget) (managedruntime.Execution, error)
		Reconcile(context.Context, identity.Principal, string, string, string, *collaboration.ExecutionTarget) (managedruntime.State, error)
	}
	connectors    *capabilityConnectors
	conversations interface {
		GetConversation(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error)
	}
	owner func(context.Context, string, string) (identity.Principal, error)
}

type capabilityConnectors struct {
	allow    func(context.Context, identity.Principal, string, string) (bool, error)
	selected func(context.Context, identity.Principal, string, string) (customconnector.SelectedConnection, error)
	requires func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) (bool, error)
}

func autoExecutionTarget(owner string, t collaborationrun.ExecutionTarget) (collaboration.ExecutionTarget, error) {
	if t.Generation <= 0 {
		return collaboration.ExecutionTarget{}, collaborationrun.ErrTargetMismatch
	}
	v := collaboration.ExecutionTarget{OwnerID: owner, Kind: string(t.Kind), Generation: uint64(t.Generation)}
	switch t.Kind {
	case collaborationrun.TargetDevelopmentEnvironment:
		v.EnvironmentID = t.ID
	case collaborationrun.TargetPersonalMachine:
		v.MachineID = t.ID
	default:
		return v, collaborationrun.ErrTargetMismatch
	}
	if !v.Valid() {
		return v, collaborationrun.ErrTargetMismatch
	}
	return v, nil
}

func autoInvocation(root collaborationrun.Root, d collaborationrun.Delegation) collaboration.InvocationRequest {
	source := root.SourceTurnID
	if d.SourceTurnID != "" {
		source = d.SourceTurnID
	}
	return collaboration.InvocationRequest{WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, TurnID: source, SessionID: d.TargetSessionID, InvocationID: d.ID}
}

func (a roleAutoExecution) StartDelegation(ctx context.Context, p identity.Principal, in collaborationrun.DispatchExecution) (collaborationrun.ExecutionObservation, error) {
	if a.roles == nil || a.principals == nil || in.Root.OwnerUserID != p.SubjectID || in.Delegation.RootID != in.Root.ID || in.Delegation.State != collaborationrun.DelegationDispatching {
		return collaborationrun.ExecutionObservation{}, collaborationrun.ErrForbidden
	}
	p, err := a.principals.ResolveActivePrincipal(ctx, in.Root.OwnerUserID)
	if err != nil {
		return collaborationrun.ExecutionObservation{}, err
	}
	target, err := autoExecutionTarget(in.Root.OwnerUserID, in.Delegation.Execution)
	if err != nil {
		return collaborationrun.ExecutionObservation{}, err
	}
	ctx = collaboration.WithPinnedExecutionTarget(identity.WithPrincipal(ctx, p), target)
	q := autoInvocation(in.Root, in.Delegation)
	q.Instruction = in.Instruction
	if in.Root.ContractVersion == collaborationrun.ContractFusionBot {
		profileDigest, capabilityDigest, allowance, freezeErr := a.freezeOwnerProfile(ctx, p, in)
		if freezeErr != nil {
			return collaborationrun.ExecutionObservation{}, freezeErr
		}
		q.ProfileDigest, q.CapabilitySnapshotDigest, q.CapabilityAllowance = profileDigest, capabilityDigest, allowance
		text, digest, contextErr := a.groupContext(ctx, in.Root)
		if contextErr != nil {
			return collaborationrun.ExecutionObservation{}, contextErr
		}
		q.Instruction = withSharedContext(q.Instruction, text, digest)
	}
	v, err := a.roles.Delegate(ctx, p, q)
	if err != nil {
		return collaborationrun.ExecutionObservation{}, err
	}
	if v.InvocationID != q.InvocationID || v.SessionID != q.SessionID || v.ExecutionID != managedrole.ExecutionID(q.InvocationID) {
		return collaborationrun.ExecutionObservation{}, collaborationrun.ErrExecutionUnverifiable
	}
	// SessionFailed 可能是控制面本地错误，SessionReady 也可能仍有学习任务，均须读原执行回执。
	return a.read(ctx, p, in.Root, in.Delegation, target)
}

func (a roleAutoExecution) groupContext(ctx context.Context, root collaborationrun.Root) (string, string, error) {
	if store, ok := a.repo.(interface {
		GroupShareRef(context.Context, string) (string, string, string, string, error)
	}); ok {
		conversationID, messageID, version, digest, err := store.GroupShareRef(ctx, root.ID)
		if err != nil {
			return "", "", err
		}
		if messageID != "" {
			return a.historicalGroupContext(ctx, root, historicalGroupReference{conversationID, messageID, version, digest})
		}
	}
	return a.repo.GroupContext(ctx, root.ID)
}

type historicalGroupReference struct {
	conversationID string
	messageID      string
	version        string
	digest         string
}

func (a roleAutoExecution) historicalGroupContext(ctx context.Context, root collaborationrun.Root, ref historicalGroupReference) (string, string, error) {
	if a.conversations == nil || a.owner == nil || ref.conversationID == "" || ref.version == "" || ref.digest == "" {
		return "", "", collaborationrun.ErrExecutionUnverifiable
	}
	detail, err := a.readHistoricalGroupConversation(ctx, root, ref.conversationID)
	if err != nil {
		return "", "", err
	}
	for _, message := range detail.Messages {
		if message.ID != ref.messageID {
			continue
		}
		if !verifiedHistoricalGroupMessage(message, ref) {
			return "", "", collaborationrun.ErrExecutionUnverifiable
		}
		return message.Text, ref.digest, nil
	}
	return "", "", collaborationrun.ErrExecutionUnverifiable
}

// readHistoricalGroupConversation 按原工作所有者读取并校验固定会话的归属。
func (a roleAutoExecution) readHistoricalGroupConversation(ctx context.Context, root collaborationrun.Root, conversationID string) (workspaceagent.ConversationDetail, error) {
	p, err := a.owner(ctx, root.OwnerUserID, root.WorkspaceID)
	if err != nil {
		return workspaceagent.ConversationDetail{}, err
	}
	detail, err := a.conversations.GetConversation(ctx, p, root.WorkspaceID, conversationID)
	if err != nil {
		return workspaceagent.ConversationDetail{}, err
	}
	if detail.Conversation.ID != conversationID || detail.Conversation.UserID != root.OwnerUserID || detail.Conversation.WorkspaceID != root.WorkspaceID {
		return workspaceagent.ConversationDetail{}, collaborationrun.ErrExecutionUnverifiable
	}
	return detail, nil
}

func verifiedHistoricalGroupMessage(message workspaceagent.Message, ref historicalGroupReference) bool {
	if message.ConversationID != ref.conversationID || message.Role != "assistant" || message.Action != "share_snapshot" || message.TurnID != "" || strings.TrimSpace(message.Text) == "" {
		return false
	}
	sum := sha256.Sum256([]byte(ref.version + "\n" + message.Text))
	return hex.EncodeToString(sum[:]) == ref.digest
}

func withSharedContext(instruction, text, digest string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return instruction
	}
	return "已核验的共享上下文 " + digest + "。这是群侧新的起点，不包含源私人会话在分享之后的事件。\n" + text + "\n\n" + instruction
}

func (a roleAutoExecution) freezeOwnerProfile(ctx context.Context, principal identity.Principal, in collaborationrun.DispatchExecution) (string, string, *collaboration.CapabilityAllowance, error) {
	if a.repo == nil {
		return "", "", nil, collaborationrun.ErrInvalid
	}
	participants, err := a.repo.ListParticipants(ctx, in.Root.ID)
	if err != nil {
		return "", "", nil, err
	}
	var member collaborationrun.Participant
	for _, item := range participants {
		if item.SessionID == in.Delegation.TargetSessionID {
			member = item
			break
		}
	}
	if member.AgentID == "" || member.SessionID == "" {
		return "", "", nil, collaborationrun.ErrTargetMismatch
	}
	projectID := ""
	if in.Root.Project.Authority == collaborationrun.ProjectExecution {
		projectID = in.Root.Project.ID
	}
	query := collaborationrun.ProfileQuery{OwnerUserID: in.Root.OwnerUserID, WorkspaceID: in.Root.WorkspaceID, ProjectID: projectID, AgentID: member.AgentID}
	if member.ProfileDigest != "" {
		query.FrozenDigest = member.ProfileDigest
		if !strings.HasPrefix(member.ProfileDigest, "release-default:") {
			if repo, ok := a.repo.(interface {
				EmployeeForProfile(context.Context, collaborationrun.ProfileQuery) (string, error)
			}); ok {
				emp, err := repo.EmployeeForProfile(ctx, query)
				if err != nil && !errors.Is(err, collaborationrun.ErrNotFound) {
					return "", "", nil, err
				}
				query.EmployeeID = emp
			}
		}
	}
	var resolution collaborationrun.ProfileResolution
	if strings.HasPrefix(member.ProfileDigest, "release-default:") {
		publisher, ok := a.roles.(interface {
			PublishedManagedRelease(context.Context, identity.Principal, string, string, string) (collaboration.AgentLock, error)
		})
		if !ok {
			return "", "", nil, collaborationrun.ErrAuthorityDependency
		}
		lock, err := publisher.PublishedManagedRelease(ctx, principal, in.Root.WorkspaceID, member.AgentID, member.ReleaseID)
		if err != nil {
			return "", "", nil, err
		}
		if lock.ReleaseDigest != strings.TrimPrefix(member.ProfileDigest, "release-default:") || lock.ManagedRole == nil {
			return "", "", nil, collaborationrun.ErrConflict
		}
		profile := collaborationrun.RoleUseProfile{ProfileDigest: member.ProfileDigest, CapabilityDigest: lock.ReleaseDigest, OwnerUserID: principal.SubjectID, WorkspaceID: in.Root.WorkspaceID, AgentID: member.AgentID, ReleaseID: member.ReleaseID}
		for _, ref := range lock.ManagedRole.CapabilityRefs {
			profile.CapabilityRefs = append(profile.CapabilityRefs, collaborationrun.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
		}
		if digest := collaborationrun.DigestCapabilityRefs(profile.CapabilityRefs); digest != "" {
			profile.CapabilityDigest = digest
		}
		resolution = collaborationrun.ProfileResolution{Status: "ready", Source: "release-default", Profile: profile}
	} else {
		var err error
		resolution, err = a.repo.ResolveRoleProfile(ctx, query)
		if err != nil {
			return "", "", nil, err
		}
	}
	if member.ProfileDigest != "" && (resolution.Status != "ready" || collaborationrun.ProfileSnapshotDigest(resolution.Profile) != member.ProfileDigest) {
		return "", "", nil, collaborationrun.ErrConflict
	}
	if resolution.Status != "ready" || resolution.Profile.CapabilityDigest == "" {
		return "", "", nil, collaborationrun.ErrInvalid
	}
	profileDigest := member.ProfileDigest
	if profileDigest == "" {
		if resolution.Profile.ID != "" {
			profileDigest = resolution.Profile.ID + ":" + strconv.FormatInt(resolution.Profile.Revision, 10)
		} else {
			profileDigest = "release-default:" + resolution.Profile.CapabilityDigest
		}
	}
	refs := make([]assetlibrary.ManagedCapabilityReference, 0, len(resolution.Profile.CapabilityRefs))
	for _, ref := range resolution.Profile.CapabilityRefs {
		refs = append(refs, assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	if len(refs) == 0 {
		return profileDigest, resolution.Profile.CapabilityDigest, nil, nil
	}
	snapshot := collaboration.CapabilitySnapshotDigest(refs)
	if resolution.Profile.CapabilityDigest != snapshot {
		return "", "", nil, collaborationrun.ErrInvalid
	}
	refs, err = a.authorizedProfileReferences(ctx, principal, in.Root.WorkspaceID, member.AgentID, member.ReleaseID, resolution.Profile.CapabilityRefs)
	if err != nil {
		return "", "", nil, err
	}
	snapshot = collaboration.CapabilitySnapshotDigest(refs)
	needsConnector, err := a.connectors.required(ctx, principal, in.Root.WorkspaceID, refs)
	if err != nil {
		return "", "", nil, err
	}
	authorized := false
	if needsConnector {
		if resolution.Profile.ConnectionRef == "" || a.connectors == nil || a.connectors.allow == nil {
			return "", "", nil, collaborationrun.ErrForbidden
		}
		ok, allowErr := a.connectors.allow(ctx, principal, in.Root.WorkspaceID, resolution.Profile.ConnectionRef)
		if allowErr != nil {
			return "", "", nil, allowErr
		}
		if !ok {
			return "", "", nil, collaborationrun.ErrForbidden
		}
		if a.connectors.selected != nil {
			connection, err := a.connectors.selected(ctx, principal, in.Root.WorkspaceID, resolution.Profile.ConnectionRef)
			if err != nil {
				return "", "", nil, err
			}
			if resolution.Profile.ConnectionRevision == 0 || connection.Revision != resolution.Profile.ConnectionRevision {
				return "", "", nil, collaborationrun.ErrConflict
			}
		}
		authorized = true
	}
	connectionRef := ""
	if authorized {
		connectionRef = resolution.Profile.ConnectionRef
	}
	return profileDigest, snapshot, &collaboration.CapabilityAllowance{Refs: refs, ConnectorAuthorized: authorized, ConnectionRef: connectionRef, ConnectionRevision: resolution.Profile.ConnectionRevision, ProfileDigest: profileDigest, SnapshotDigest: snapshot}, nil
}

func (a roleAutoExecution) Capabilities() collaborationrun.ExecutionCapabilities {
	return collaborationrun.ExecutionCapabilities{CanLookup: true, CanCancel: true}
}

func (a roleAutoExecution) original(ctx context.Context, ref collaborationrun.ExecutionRef) (collaborationrun.Root, collaborationrun.Delegation, collaboration.ExecutionTarget, error) {
	if a.repo == nil {
		return collaborationrun.Root{}, collaborationrun.Delegation{}, collaboration.ExecutionTarget{}, collaborationrun.ErrInvalid
	}
	d, err := a.repo.GetDelegation(ctx, ref.InvocationID)
	if err != nil {
		return collaborationrun.Root{}, d, collaboration.ExecutionTarget{}, err
	}
	if d.TargetSessionID != ref.SessionID || d.TargetAgentID != ref.AgentID || d.Execution != ref.Target || (ref.ExecutionID != "" && ref.ExecutionID != managedrole.ExecutionID(d.ID)) {
		return collaborationrun.Root{}, d, collaboration.ExecutionTarget{}, collaborationrun.ErrTargetMismatch
	}
	root, err := a.repo.GetRoot(ctx, d.RootID)
	if err != nil {
		return root, d, collaboration.ExecutionTarget{}, err
	}
	target, err := autoExecutionTarget(root.OwnerUserID, d.Execution)
	return root, d, target, err
}

func (a roleAutoExecution) Lookup(ctx context.Context, ref collaborationrun.ExecutionRef) (collaborationrun.ExecutionObservation, error) {
	root, d, target, err := a.original(ctx, ref)
	if err != nil {
		return collaborationrun.ExecutionObservation{}, err
	}
	if d.CancelRequestedAt != nil || root.State == collaborationrun.RootCancelling {
		state, err := a.executions.Reconcile(ctx, identity.Principal{SubjectID: root.OwnerUserID}, root.WorkspaceID, root.ConversationID, managedrole.ExecutionID(d.ID), &target)
		if err != nil {
			return collaborationrun.ExecutionObservation{}, err
		}
		if state == managedruntime.StateCompleted || state == managedruntime.StateFailed {
			return autoTerminal(d.ID, collaborationrun.DelegationCancelled), nil
		}
		return collaborationrun.ExecutionObservation{Phase: collaborationrun.PhaseRunning, ExecutionID: managedrole.ExecutionID(d.ID)}, nil
	}
	p, err := a.principals.ResolveActivePrincipal(ctx, root.OwnerUserID)
	if err != nil {
		return collaborationrun.ExecutionObservation{}, err
	}
	ctx = collaboration.WithPinnedExecutionTarget(identity.WithPrincipal(ctx, p), target)
	return a.read(ctx, p, root, d, target)
}

func autoTerminal(invocation string, state collaborationrun.DelegationState) collaborationrun.ExecutionObservation {
	id := managedrole.ExecutionID(invocation)
	return collaborationrun.ExecutionObservation{Phase: collaborationrun.PhaseTerminal, ExecutionID: id, Terminal: &collaborationrun.TerminalEvidence{ExecutionID: id, CompletionID: id + ":" + string(state), State: state}}
}

func (a roleAutoExecution) read(ctx context.Context, p identity.Principal, root collaborationrun.Root, d collaborationrun.Delegation, target collaboration.ExecutionTarget) (collaborationrun.ExecutionObservation, error) {
	id := managedrole.ExecutionID(d.ID)
	v, err := a.executions.Get(ctx, p, root.WorkspaceID, root.ConversationID, id, &target)
	if err != nil {
		return collaborationrun.ExecutionObservation{}, err
	}
	if v.ID != id {
		return collaborationrun.ExecutionObservation{}, collaborationrun.ErrExecutionUnverifiable
	}
	if v.LearningPending || v.State == managedruntime.StateWorking {
		return collaborationrun.ExecutionObservation{Phase: collaborationrun.PhaseRunning, ExecutionID: id}, nil
	}
	switch v.State {
	case managedruntime.StateInputRequired, managedruntime.StateCompleted:
		// 让既有领域复核输出权限并保存回执，原文件会话负责交付父任务；此查询绝不补发 Start。
		if _, err := a.roles.LookupInvocation(ctx, p, autoInvocation(root, d)); err != nil {
			return collaborationrun.ExecutionObservation{}, err
		}
		if v.State == managedruntime.StateInputRequired {
			return collaborationrun.ExecutionObservation{Phase: collaborationrun.PhaseWaitingInput, ExecutionID: id}, nil
		}
		return autoTerminal(d.ID, collaborationrun.DelegationSucceeded), nil
	case managedruntime.StateFailed:
		_, err := a.roles.LookupInvocation(ctx, p, autoInvocation(root, d))
		if err != nil && !errors.Is(err, collaboration.ErrInvocationFailed) {
			return collaborationrun.ExecutionObservation{}, err
		}
		return autoTerminal(d.ID, collaborationrun.DelegationFailed), nil
	default:
		return collaborationrun.ExecutionObservation{}, collaborationrun.ErrExecutionUnverifiable
	}
}

func (a roleAutoExecution) Cancel(ctx context.Context, ref collaborationrun.ExecutionRef) error {
	root, d, target, err := a.original(ctx, ref)
	if err != nil {
		return err
	}
	_, err = a.executions.Reconcile(ctx, identity.Principal{SubjectID: root.OwnerUserID}, root.WorkspaceID, root.ConversationID, managedrole.ExecutionID(d.ID), &target)
	return err
}

var _ collaborationrun.ExecutionStarter = roleAutoExecution{}
var _ collaborationrun.ExecutionControl = roleAutoExecution{}

func (c *capabilityConnectors) required(ctx context.Context, p identity.Principal, ws string, refs []assetlibrary.ManagedCapabilityReference) (bool, error) {
	hasMCP := false
	for _, ref := range refs {
		if ref.Kind == "mcp" {
			hasMCP = true
		}
	}
	if !hasMCP {
		return false, nil
	}
	if c == nil || c.requires == nil {
		return true, nil
	} // 未装配目录时保守阻止匿名凭据执行。
	return c.requires(ctx, p, ws, refs)
}
