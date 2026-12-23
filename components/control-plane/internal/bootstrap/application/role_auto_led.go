package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type ownerQuestionRuntime interface {
	ListUserQuestions(context.Context, identity.Principal, string, string) ([]userquestionv1.Question, error)
	RespondUserQuestion(context.Context, identity.Principal, string, string, userquestionv1.RespondRequest) (userquestionv1.Question, error)
	DeliverUserQuestion(context.Context, identity.Principal, workspaceagent.DeliverUserQuestionRequest) (userquestionv1.Question, error)
}

func (a *roleAutoRuntime) ListUserQuestions(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) ([]userquestionv1.Question, error) {
	if a == nil || a.questions == nil {
		return nil, collaborationrun.ErrInvalid
	}
	return a.questions.ListUserQuestions(ctx, principal, workspaceID, conversationID)
}

func (a *roleAutoRuntime) DeliverUserQuestion(ctx context.Context, principal identity.Principal, request workspaceagent.DeliverUserQuestionRequest) (userquestionv1.Question, error) {
	if a == nil || a.questions == nil {
		return userquestionv1.Question{}, collaborationrun.ErrInvalid
	}
	return a.questions.DeliverUserQuestion(ctx, principal, request)
}

func (a *roleAutoRuntime) RespondUserQuestion(ctx context.Context, principal identity.Principal, workspaceID, conversationID string, request userquestionv1.RespondRequest) (userquestionv1.Question, error) {
	if a == nil || a.questions == nil {
		return userquestionv1.Question{}, collaborationrun.ErrInvalid
	}
	return a.questions.RespondUserQuestion(ctx, principal, workspaceID, conversationID, request)
}

type hubManagedRoles struct{ roles *collaboration.Service }

func (h hubManagedRoles) IsFusionManagedRole(ctx context.Context, principal identity.Principal, workspaceID, agentID, releaseID string) (bool, error) {
	if h.roles == nil || workspaceID == "" || agentID == "" || releaseID == "" {
		return false, collaborationrun.ErrInvalid
	}
	lock, err := h.roles.PublishedManagedRelease(ctx, principal, workspaceID, agentID, releaseID)
	if err != nil {
		return false, err
	}
	return lock.ExecutionKind == assetlibrary.AgentExecutionManagedRole, nil
}

func (a *roleAutoRuntime) searchLedRoles(ctx context.Context, principal identity.Principal, root collaborationrun.Root, raw json.RawMessage) (json.RawMessage, error) {
	var input struct {
		EmployeeID string `json:"employeeId"`
		Query      string `json:"query"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &input) != nil {
		return nil, collaborationrun.ErrInvalid
	}
	hub, ok := a.roles.(*collaboration.Service)
	if !ok {
		return nil, collaborationrun.ErrInvalid
	}
	agents, err := hub.Discover(ctx, principal, root.WorkspaceID, input.Query)
	if err != nil {
		return nil, err
	}
	managed := make([]collaboration.AgentSummary, 0, len(agents))
	for _, agent := range agents {
		if agent.ExecutionKind == assetlibrary.AgentExecutionManagedRole {
			managed = append(managed, agent)
		}
	}
	employees := []employee.View{}
	if directory, ok := a.employees.(interface {
		Candidates(context.Context, identity.Principal, employee.ExecutionScope) ([]employee.View, error)
	}); ok {
		employees, err = directory.Candidates(ctx, principal, employeeRootScope(root))
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]any{"agents": managed, "employees": employees})
}

type ledRolePreparer interface {
	PublishedManagedRole(context.Context, identity.Principal, string, string, string) (collaboration.AgentLock, error)
	PublishedManagedRelease(context.Context, identity.Principal, string, string, string) (collaboration.AgentLock, error)
	PrepareDirectMember(context.Context, identity.Principal, collaboration.DirectDispatchRequest, *collaboration.ExecutionBinding) (collaboration.Session, error)
}

// connectorBlockReason 把缺连接或已撤权写成明确的 blocked。授权端口本身失败时返回错误，不把这次准备记成 ready。
func (a *roleAutoRuntime) connectorBlockReason(ctx context.Context, principal identity.Principal, workspaceID string, profile collaborationrun.ProfileResolution) (string, error) {
	publisher, ok := a.roles.(ledRolePreparer)
	if !ok {
		return "", collaborationrun.ErrAuthorityDependency
	}
	lock, err := publisher.PublishedManagedRelease(ctx, principal, workspaceID, profile.Profile.AgentID, profile.Profile.ReleaseID)
	if err != nil {
		return "", err
	}
	refs, err := managedProfileReferences(lock, profile.Profile.CapabilityRefs)
	if err != nil {
		return "", err
	}
	needsConnector, err := a.control.connectors.required(ctx, principal, workspaceID, refs)
	if err != nil {
		return "", err
	}
	if !needsConnector {
		return "", nil
	}
	if profile.Profile.ConnectionRef == "" || a.control.connectors == nil || a.control.connectors.allow == nil {
		return "connector_unauthorized", nil
	}
	allowed, err := a.control.connectors.allow(ctx, principal, workspaceID, profile.Profile.ConnectionRef)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "connector_unauthorized", nil
	}
	return "", nil
}

func (a *roleAutoRuntime) ensureLedMember(ctx context.Context, principal identity.Principal, root collaborationrun.Root, raw json.RawMessage) (json.RawMessage, error) {
	var input struct {
		EmployeeID          string `json:"employeeId"`
		ReplacementOf       string `json:"replaceSessionId"`
		ExpectedSetRevision int64  `json:"expectedSetRevision"`
		CommandID           string `json:"commandId"`
		AgentID             string `json:"agentId"`
		ReleaseID           string `json:"releaseId"`
		ReleaseVersion      string `json:"releaseVersion"`
		ReleaseDigest       string `json:"releaseDigest"`
		Assign              bool   `json:"assign"`
	}
	if json.Unmarshal(raw, &input) != nil || strings.TrimSpace(input.AgentID) == "" && strings.TrimSpace(input.EmployeeID) == "" {
		return nil, collaborationrun.ErrInvalid
	}
	if input.EmployeeID != "" {
		if input.AgentID != "" && input.AgentID != input.EmployeeID {
			return nil, collaborationrun.ErrInvalid
		}
		input.AgentID = input.EmployeeID
	}
	preparer, ok := a.roles.(ledRolePreparer)
	if !ok || a.service == nil || a.repo == nil {
		return nil, collaborationrun.ErrAuthorityDependency
	}
	commandID := strings.TrimSpace(input.CommandID)
	var enrollment collaborationrun.Enrollment
	reuseSessionID := ""
	var lock collaboration.AgentLock
	if commandID != "" {
		existing, lookupErr := a.repo.GetEnrollment(ctx, root.ID, commandID)
		if lookupErr == nil {
			enrollment = existing
		} else if !errors.Is(lookupErr, collaborationrun.ErrNotFound) {
			return nil, lookupErr
		}
	}
	if enrollment.CommandID != "" {
		if input.EmployeeID != "" {
			emp, err := a.repo.EmployeeForProfile(ctx, collaborationrun.ProfileQuery{OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID, ProjectID: employeeRootScope(root).ProjectID, AgentID: enrollment.AgentID, FrozenDigest: enrollment.ProfileDigest})
			if err != nil || emp != input.EmployeeID {
				return nil, collaborationrun.ErrIdempotencyConflict
			}
		}
		if enrollment.ReplacementOf != input.ReplacementOf && (input.EmployeeID == "" || input.ReplacementOf != "") {
			return nil, collaborationrun.ErrIdempotencyConflict
		}
		input.ReplacementOf = enrollment.ReplacementOf
		if enrollment.AgentID != input.AgentID || input.ReleaseID != "" && input.ReleaseID != enrollment.ReleaseID {
			return nil, collaborationrun.ErrIdempotencyConflict
		}
		frozen, lockErr := preparer.PublishedManagedRelease(ctx, principal, root.WorkspaceID, enrollment.AgentID, enrollment.ReleaseID)
		if lockErr != nil {
			return nil, lockErr
		}
		if frozen.ReleaseID != enrollment.ReleaseID || frozen.ReleaseDigest != enrollment.ReleaseDigest {
			return nil, collaborationrun.ErrConflict
		}
		lock = frozen
		if enrollment.State == collaborationrun.EnrollmentJoined || enrollment.State == collaborationrun.EnrollmentBlocked {
			return enrollmentJSON(enrollment)
		}
	} else {
		if input.EmployeeID != "" {
			if a.employees == nil {
				return nil, collaborationrun.ErrAuthorityDependency
			}
			v, err := a.employees.PrepareExecution(ctx, principal, input.EmployeeID, employeeRootScope(root))
			if err != nil {
				return nil, err
			}
			if v.Readiness.State != employee.Ready {
				return nil, employee.ErrNotReady
			}
			if v.Configuration == nil || v.Lifecycle != employee.Active || v.Kind != employee.Professional || input.AgentID != "" && v.EmployeeID != input.AgentID {
				return nil, collaborationrun.ErrForbidden
			}
			if input.ReleaseID != "" && input.ReleaseID != v.ExecutionReference().ReleaseID || input.ReleaseVersion != "" && input.ReleaseVersion != v.ExecutionReference().Version || input.ReleaseDigest != "" && input.ReleaseDigest != v.ExecutionReference().Digest {
				return nil, collaborationrun.ErrConflict
			}
			input.AgentID = v.EmployeeID
			input.ReleaseID, input.ReleaseVersion, input.ReleaseDigest = v.ExecutionReference().ReleaseID, v.ExecutionReference().Version, v.ExecutionReference().Digest
		}
		var err error
		lock, err = preparer.PublishedManagedRole(ctx, principal, root.WorkspaceID, input.AgentID, input.ReleaseVersion)
		if err != nil {
			return nil, err
		}
		if input.ReleaseID != "" && input.ReleaseID != lock.ReleaseID || input.ReleaseDigest != "" && input.ReleaseDigest != lock.ReleaseDigest {
			return nil, collaborationrun.ErrForbidden
		}
		resolve := a.resolveProfile
		if resolve == nil {
			resolve = a.service.ResolveRoleProfile
		}
		projectID := ""
		if root.Project.Authority == collaborationrun.ProjectExecution {
			projectID = root.Project.ID
		}
		profile, profileErr := resolve(ctx, principal, collaborationrun.ProfileQuery{EmployeeID: input.EmployeeID, OwnerUserID: principal.SubjectID, WorkspaceID: root.WorkspaceID, ProjectID: projectID, AgentID: lock.AssetID, ReleaseDefaultDigest: lock.ReleaseDigest})
		if profileErr != nil {
			return nil, profileErr
		}
		if profile.Source == "release-default" && lock.ManagedRole != nil {
			profile.Profile.ReleaseID = lock.ReleaseID
			profile.Profile.ProfileDigest = "release-default:" + lock.ReleaseDigest
			for _, ref := range lock.ManagedRole.CapabilityRefs {
				profile.Profile.CapabilityRefs = append(profile.Profile.CapabilityRefs, collaborationrun.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
			}
			if digest := collaborationrun.DigestCapabilityRefs(profile.Profile.CapabilityRefs); digest != "" {
				profile.Profile.CapabilityDigest = digest
			}
		}
		if commandID == "" {
			keyParts := []string{root.ID, lock.AssetID, lock.ReleaseID, input.EmployeeID}
			if input.ReplacementOf != "" {
				keyParts = append(keyParts, input.ReplacementOf)
			}
			commandID = "ensure-" + roleAutoDigest(keyParts)[:40]
		}
		if profile.Profile.ReleaseID != "" && profile.Profile.ReleaseID != lock.ReleaseID {
			profile.Status = "blocked"
		}
		if profile.Status == "blocked" || profile.Profile.CapabilityDigest == "" {
			blocked, blockErr := a.service.BeginEnrollment(ctx, principal, collaborationrun.EnrollmentInput{
				RootID: root.ID, CommandID: commandID, ReplacementOf: input.ReplacementOf, AgentID: lock.AssetID, ReleaseID: lock.ReleaseID,
				ReleaseDigest: lock.ReleaseDigest, ProfileDigest: collaborationrun.ProfileSnapshotDigest(profile.Profile), Blocked: true, Reason: "profile_blocked",
			})
			if blockErr != nil {
				return nil, blockErr
			}
			return enrollmentJSON(blocked)
		}
		reason, connectorErr := a.connectorBlockReason(ctx, principal, root.WorkspaceID, profile)
		if connectorErr != nil {
			return nil, connectorErr
		}
		if reason != "" {
			blocked, blockErr := a.service.BeginEnrollment(ctx, principal, collaborationrun.EnrollmentInput{
				RootID: root.ID, CommandID: commandID, ReplacementOf: input.ReplacementOf, AgentID: lock.AssetID, ReleaseID: lock.ReleaseID,
				ReleaseDigest: lock.ReleaseDigest, ProfileDigest: collaborationrun.ProfileSnapshotDigest(profile.Profile), Blocked: true, Reason: reason,
			})
			if blockErr != nil {
				return nil, blockErr
			}
			return enrollmentJSON(blocked)
		}
		members, err := a.repo.ListParticipants(ctx, root.ID)
		if err != nil {
			return nil, err
		}
		if input.ReplacementOf == "" {
			for _, member := range members {
				if member.AgentID != lock.AssetID || member.MembershipState == collaborationrun.MembershipRetired {
					continue
				}
				if member.ProfileDigest != "" && !strings.HasPrefix(member.ProfileDigest, "release-default:") {
					assigned, err := a.repo.EmployeeForProfile(ctx, collaborationrun.ProfileQuery{OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID, ProjectID: projectID, AgentID: member.AgentID, FrozenDigest: member.ProfileDigest})
					if err != nil && !errors.Is(err, collaborationrun.ErrNotFound) {
						return nil, err
					}
					if assigned != input.EmployeeID {
						continue
					}
				} else if input.EmployeeID != "" {
					continue
				}
				if member.AcceptsNewDelegation() && member.ReleaseID == lock.ReleaseID && member.ProfileDigest == collaborationrun.ProfileSnapshotDigest(profile.Profile) {
					reuseSessionID = member.SessionID
					break
				}
				if input.EmployeeID == "" || member.ReleaseID == lock.ReleaseID {
					return nil, collaborationrun.ErrConflict
				}
				if err := a.retireEditedEmployee(ctx, principal, root.ID, member); err != nil {
					return nil, err
				}
				input.ReplacementOf = member.SessionID
				break
			}
		} else {
			found := false
			for _, member := range members {
				if member.SessionID == input.ReplacementOf && member.AgentID == lock.AssetID && member.MembershipState == collaborationrun.MembershipRetiring {
					found = true
				}
			}
			if !found {
				return nil, collaborationrun.ErrTargetMismatch
			}
		}
		created, beginErr := a.service.BeginEnrollment(ctx, principal, collaborationrun.EnrollmentInput{
			RootID: root.ID, CommandID: commandID, ReplacementOf: input.ReplacementOf, AgentID: lock.AssetID, ReleaseID: lock.ReleaseID,
			ReleaseDigest: lock.ReleaseDigest, ProfileDigest: collaborationrun.ProfileSnapshotDigest(profile.Profile), Assign: input.Assign,
		})
		if beginErr != nil {
			return nil, beginErr
		}
		enrollment = created
	}
	if enrollment.State == collaborationrun.EnrollmentJoined || enrollment.State == collaborationrun.EnrollmentBlocked {
		return enrollmentJSON(enrollment)
	}
	sessionID := enrollment.SessionID
	if sessionID == "" && reuseSessionID != "" {
		prepared, err := a.service.PrepareEnrollment(ctx, principal, collaborationrun.PrepareEnrollmentInput{RootID: root.ID, CommandID: enrollment.CommandID, SessionID: reuseSessionID})
		if err != nil {
			return nil, err
		}
		enrollment = prepared
		sessionID = prepared.SessionID
	}
	if sessionID == "" {
		var binding *collaboration.ExecutionBinding
		if lock.ManagedRole == nil || lock.ManagedRole.DefaultModel == nil {
			resolved, bindErr := a.mainExecutionBinding(ctx, principal, root.WorkspaceID, root.ConversationID)
			if bindErr != nil {
				return nil, bindErr
			}
			binding = resolved
		}
		session, prepareErr := preparer.PrepareDirectMember(ctx, principal, collaboration.DirectDispatchRequest{
			WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, AgentAssetID: lock.AssetID, ReleaseVersion: lock.ReleaseVersion, FreshBinding: true, IdempotencyKey: "enroll-" + roleAutoDigest([]string{root.ID, enrollment.CommandID, enrollment.ProfileDigest})[:40],
		}, binding)
		if prepareErr != nil {
			if errors.Is(prepareErr, collaboration.ErrForbidden) {
				_ = a.repo.BlockEnrollment(ctx, root.ID, enrollment.CommandID, "member_revoked")
			}
			return nil, prepareErr
		}
		if session.Agent.AssetID != lock.AssetID || session.Agent.ReleaseID != lock.ReleaseID || session.Agent.ReleaseDigest != lock.ReleaseDigest {
			return nil, collaborationrun.ErrTargetMismatch
		}
		if binding != nil && (session.ExecutionBinding == nil || !session.ExecutionBinding.Equal(*binding)) {
			return nil, collaborationrun.ErrTargetMismatch
		}
		prepared, writeErr := a.service.PrepareEnrollment(ctx, principal, collaborationrun.PrepareEnrollmentInput{RootID: root.ID, CommandID: enrollment.CommandID, SessionID: session.ID})
		if writeErr != nil {
			return nil, writeErr
		}
		enrollment = prepared
		sessionID = session.ID
	}
	live, err := a.authority.CurrentTarget(ctx, principal, collaborationrun.TargetScope{OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, OwnerUserID: root.OwnerUserID, Audience: root.Audience}, sessionID)
	if err != nil {
		if errors.Is(err, collaborationrun.ErrForbidden) || errors.Is(err, collaboration.ErrForbidden) {
			_ = a.repo.BlockEnrollment(ctx, root.ID, enrollment.CommandID, "member_revoked")
		}
		return nil, err
	}
	if live.ReleaseDigest != enrollment.ReleaseDigest || live.ReleaseID != enrollment.ReleaseID {
		return nil, collaborationrun.ErrTargetMismatch
	}
	live.ProfileDigest = enrollment.ProfileDigest
	current, err := a.repo.GetRoot(ctx, root.ID)
	if err != nil {
		return nil, err
	}
	if input.ReplacementOf != "" {
		if input.ExpectedSetRevision > 0 && current.ParticipantSetRevision != input.ExpectedSetRevision {
			return nil, collaborationrun.ErrConflict
		}
		_, err := a.service.CompleteReplacement(ctx, principal, collaborationrun.ReplacementInput{RootID: root.ID, OldSessionID: input.ReplacementOf, ExpectedSetRevision: current.ParticipantSetRevision, EnrollmentCommandID: enrollment.CommandID, Replacement: live})
		if err != nil {
			return nil, err
		}
		saved, err := a.repo.GetEnrollment(ctx, root.ID, enrollment.CommandID)
		if err != nil {
			return nil, err
		}
		return enrollmentJSON(saved)
	}
	joined, err := a.service.JoinEnrollment(ctx, principal, collaborationrun.JoinEnrollmentInput{RootID: root.ID, CommandID: enrollment.CommandID, ExpectedSetRevision: current.ParticipantSetRevision, Participant: live})
	if err != nil {
		return nil, err
	}
	return enrollmentJSON(joined)
}

func (a *roleAutoRuntime) mainExecutionBinding(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (*collaboration.ExecutionBinding, error) {
	if a == nil || a.conversations == nil {
		return nil, collaborationrun.ErrAuthorityDependency
	}
	detail, err := a.conversations.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return nil, err
	}
	if detail.Conversation.ID != conversationID || detail.Conversation.UserID != principal.SubjectID || detail.Conversation.WorkspaceID != workspaceID {
		return nil, collaborationrun.ErrForbidden
	}
	var model workspaceagent.ModelLock
	found := false
	for index := len(detail.Turns) - 1; index >= 0; index-- {
		turn := detail.Turns[index]
		if turn.ConversationID == conversationID && turn.Model.GatewayID != "" && turn.Model.LogicalModel != "" {
			model = turn.Model
			found = true
			break
		}
	}
	binding := &collaboration.ExecutionBinding{RuntimeID: detail.Conversation.RuntimeID, GatewayID: model.GatewayID, Model: model.LogicalModel}
	if !found || !binding.Valid() {
		return nil, collaboration.ErrExecutionBindingRequired
	}
	return binding, nil
}
