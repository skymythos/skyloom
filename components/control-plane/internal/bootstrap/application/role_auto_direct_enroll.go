package application

import (
	"context"
	"errors"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// autoEnrollDirectSession 把同一会话中已被直接 @ 的托管角色会话加入当前 Fusion 根。
// 只使用会话已冻结的发布身份和实时执行目标；不新建会话，不按模型提供的摘要准入，
// 也不绕过员工配置或连接器检查。直接 @ 的会话没有员工配置快照，使用发布默认摘要，
// 后续按 employeeId 准备的员工绑定仍会单独加入，不会被这条临时绑定占用。
func (a *roleAutoRuntime) autoEnrollDirectSession(ctx context.Context, principal identity.Principal, root collaborationrun.Root, session collaboration.Session) error {
	if err := a.canAutoEnrollDirect(root, session); err != nil {
		return err
	}
	profileDigest, commandID := directEnrollmentIdentity(root, session)
	return a.enrollExistingSession(ctx, principal, root, session, profileDigest, commandID)
}

func (a *roleAutoRuntime) enrollExistingSession(ctx context.Context, principal identity.Principal, root collaborationrun.Root, session collaboration.Session, profileDigest, commandID string) error {
	enrollment, err := a.service.BeginEnrollment(ctx, principal, collaborationrun.EnrollmentInput{
		RootID: root.ID, CommandID: commandID, AgentID: session.Agent.AssetID,
		ReleaseID: session.Agent.ReleaseID, ReleaseDigest: session.Agent.ReleaseDigest, ProfileDigest: profileDigest,
	})
	if err != nil {
		return err
	}
	switch enrollment.State {
	case collaborationrun.EnrollmentJoined:
		return nil
	case collaborationrun.EnrollmentBlocked, collaborationrun.EnrollmentCancelled:
		return collaborationrun.ErrTargetNotInRoot
	}
	return a.commitDirectEnrollment(ctx, principal, root, session, enrollment, commandID)
}

// canAutoEnrollDirect 只接受同一会话中仍在线的托管角色；协调者会话不能自我加入。
func (a *roleAutoRuntime) canAutoEnrollDirect(root collaborationrun.Root, session collaboration.Session) error {
	if a == nil || a.service == nil || a.repo == nil {
		return collaborationrun.ErrAuthorityDependency
	}
	if session.ID == "" || session.Status == collaboration.SessionLeft || session.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return collaborationrun.ErrTargetNotInRoot
	}
	if session.Agent.AssetID == root.CoordinatorID {
		return collaborationrun.ErrSelfDelegation
	}
	return nil
}

// directEnrollmentIdentity 由根与会话已冻结的发布身份派生幂等命令，不使用模型提供的摘要。
func directEnrollmentIdentity(root collaborationrun.Root, session collaboration.Session) (profileDigest, commandID string) {
	profileDigest = "release-default:" + session.Agent.ReleaseDigest
	commandID = "direct-join-" + roleAutoDigest([]string{root.ID, session.ID, session.Agent.ReleaseID, session.Agent.ReleaseDigest})[:40]
	return profileDigest, commandID
}

// commitDirectEnrollment 准备已有会话，按实时目标校验发布身份后加入根。
func (a *roleAutoRuntime) commitDirectEnrollment(ctx context.Context, principal identity.Principal, root collaborationrun.Root, session collaboration.Session, enrollment collaborationrun.Enrollment, commandID string) error {
	if _, err := a.service.PrepareEnrollment(ctx, principal, collaborationrun.PrepareEnrollmentInput{RootID: root.ID, CommandID: commandID, SessionID: session.ID}); err != nil {
		return err
	}
	live, err := a.authority.CurrentTarget(ctx, principal, collaborationrun.TargetScope{
		OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID,
		OwnerUserID: root.OwnerUserID, Audience: root.Audience,
	}, session.ID)
	if err != nil {
		return err
	}
	if live.ReleaseID != enrollment.ReleaseID || live.ReleaseDigest != enrollment.ReleaseDigest {
		return collaborationrun.ErrTargetMismatch
	}
	live.ProfileDigest = enrollment.ProfileDigest
	_, err = a.joinEnrollment(ctx, principal, root.ID, commandID, live)
	return err
}

// joinEnrollment 在成员集合被并发更新时重读集合版本并重试一次；其余错误直接返回。
func (a *roleAutoRuntime) joinEnrollment(ctx context.Context, principal identity.Principal, rootID, commandID string, participant collaborationrun.Participant) (collaborationrun.Enrollment, error) {
	for attempt := 0; ; attempt++ {
		current, err := a.repo.GetRoot(ctx, rootID)
		if err != nil {
			return collaborationrun.Enrollment{}, err
		}
		joined, err := a.service.JoinEnrollment(ctx, principal, collaborationrun.JoinEnrollmentInput{
			RootID: rootID, CommandID: commandID, ExpectedSetRevision: current.ParticipantSetRevision, Participant: participant,
		})
		if err == nil || !errors.Is(err, collaborationrun.ErrConflict) || attempt > 0 {
			return joined, err
		}
	}
}

// autoEnrollDelegateTarget 在委派目标尚未加入根时，只从同一会话的托管角色会话中解析并加入。
func (a *roleAutoRuntime) autoEnrollDelegateTarget(ctx context.Context, principal identity.Principal, root collaborationrun.Root, sessionID string) error {
	if a == nil || a.roles == nil || sessionID == "" {
		return collaborationrun.ErrTargetNotInRoot
	}
	state, err := a.roles.List(ctx, principal, root.WorkspaceID, root.ConversationID)
	if err != nil {
		return err
	}
	for _, session := range state.Sessions {
		if session.ID == sessionID {
			return a.autoEnrollDirectSession(ctx, principal, root, session)
		}
	}
	return collaborationrun.ErrTargetNotInRoot
}

// webDelegateSession 只查本人在当前会话已加入的托管成员；模型只提供成员会话 ID。
func (a *roleAutoRuntime) webDelegateSession(ctx context.Context, principal identity.Principal, workspaceID, conversationID, sessionID string) (collaboration.Session, error) {
	if a == nil || a.roles == nil {
		return collaboration.Session{}, collaborationrun.ErrAuthorityDependency
	}
	state, err := a.roles.List(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return collaboration.Session{}, err
	}
	for _, session := range state.Sessions {
		if session.ID == sessionID && session.InManagedDelegationScope(principal.SubjectID, workspaceID, conversationID) {
			return session, nil
		}
	}
	return collaboration.Session{}, collaborationrun.ErrTargetNotInRoot
}

func (a *roleAutoRuntime) enrollWebDelegateTarget(ctx context.Context, principal identity.Principal, root collaborationrun.Root, sessionID string) error {
	session, err := a.webDelegateSession(ctx, principal, root.WorkspaceID, root.ConversationID, sessionID)
	if err != nil {
		return err
	}
	if session.Agent.IdentitySource != "employee" {
		return a.autoEnrollDirectSession(ctx, principal, root, session)
	}
	if err := a.canAutoEnrollDirect(root, session); err != nil {
		return err
	}
	profileDigest, err := a.webDelegateEmployeeProfile(ctx, principal, root, session)
	if err != nil {
		return err
	}
	commandID := "employee-join-" + roleAutoDigest([]string{root.ID, session.ID, session.Agent.ReleaseID, profileDigest})[:40]
	return a.enrollExistingSession(ctx, principal, root, session, profileDigest, commandID)
}

// webDelegateEmployeeProfile 保留员工当前配置、个人 Profile 和连接器授权，且复用原成员会话。
func (a *roleAutoRuntime) webDelegateEmployeeProfile(ctx context.Context, principal identity.Principal, root collaborationrun.Root, session collaboration.Session) (string, error) {
	scope := employeeRootScope(root)
	ref, err := a.webDelegateEmployeeRef(ctx, principal, scope, session.Agent)
	if err != nil {
		return "", err
	}
	profile, err := a.service.ResolveRoleProfile(ctx, principal, collaborationrun.ProfileQuery{EmployeeID: ref.AssetID,
		OwnerUserID: principal.SubjectID, WorkspaceID: root.WorkspaceID, ProjectID: scope.ProjectID, AgentID: ref.AssetID})
	if err != nil {
		return "", err
	}
	if profile.Status != "ready" || profile.Profile.ReleaseID != ref.ReleaseID || profile.Profile.CapabilityDigest == "" {
		return "", employee.ErrNotReady
	}
	reason, err := a.connectorBlockReason(ctx, principal, root.WorkspaceID, profile)
	if err != nil {
		return "", err
	}
	if reason != "" {
		return "", employee.ErrNotReady
	}
	return collaborationrun.ProfileSnapshotDigest(profile.Profile), nil
}

func (a *roleAutoRuntime) webDelegateEmployeeRef(ctx context.Context, principal identity.Principal, scope employee.ExecutionScope, lock collaboration.AgentLock) (employee.ExecutionReference, error) {
	if a.employees == nil {
		return employee.ExecutionReference{}, collaborationrun.ErrAuthorityDependency
	}
	value, err := a.employees.Get(ctx, principal, lock.AssetID, scope)
	if err != nil {
		return employee.ExecutionReference{}, err
	}
	if _, err := matchWebDelegateEmployee(value, principal.SubjectID, lock); err != nil {
		return employee.ExecutionReference{}, err
	}
	if value.Readiness.State != employee.Ready {
		value, err = a.employees.PrepareExecution(ctx, principal, lock.AssetID, scope)
		if err != nil {
			return employee.ExecutionReference{}, err
		}
	}
	if value.Readiness.State != employee.Ready {
		return employee.ExecutionReference{}, employee.ErrNotReady
	}
	return matchWebDelegateEmployee(value, principal.SubjectID, lock)
}

func matchWebDelegateEmployee(value employee.View, ownerID string, lock collaboration.AgentLock) (employee.ExecutionReference, error) {
	if value.EmployeeID != lock.AssetID || value.OwnerUserID != ownerID || value.Kind != employee.Professional || value.Lifecycle != employee.Active {
		return employee.ExecutionReference{}, collaborationrun.ErrForbidden
	}
	if value.Configuration == nil {
		return employee.ExecutionReference{}, employee.ErrNotReady
	}
	ref := value.ExecutionReference()
	if ref.ReleaseID != lock.ReleaseID || ref.Digest != lock.ReleaseDigest {
		return employee.ExecutionReference{}, collaborationrun.ErrTargetMismatch
	}
	return ref, nil
}
