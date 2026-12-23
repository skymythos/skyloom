package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"math"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type roleAutoAuthority struct {
	intakes      *groupIntakeAuthority
	participants func(context.Context, string) ([]collaborationrun.Participant, error)
	principals   interface {
		ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
		WorkspaceOrganization(context.Context, string) (string, error)
	}
	users interface {
		FindUserByID(context.Context, string) (identity.User, error)
	}
	chat interface {
		GetConversation(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error)
	}
	roles interface {
		AutomaticTarget(context.Context, identity.Principal, string, string, string) (collaboration.Session, collaboration.ExecutionTarget, error)
	}
	scopes                    collaboration.ConversationScopeResolver
	historicalShareAuthorized func(context.Context, collaborationrun.Root) (bool, error)
	now                       func(context.Context) (time.Time, error)
	groups                    sharedGroupReader
}

func roleAutoDigest(value any) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (a roleAutoAuthority) owner(ctx context.Context, owner, ws string) (identity.Principal, error) {
	p, err := a.principals.ResolveActivePrincipal(ctx, owner)
	if err != nil {
		if !errors.Is(err, identity.ErrAuthenticationFailed) || a.users == nil {
			return p, collaborationrun.ErrAuthorityDependency
		}
		u, readErr := a.users.FindUserByID(ctx, owner)
		if errors.Is(readErr, identity.ErrNotFound) || (readErr == nil && u.Status != identity.UserActive) {
			return p, collaborationrun.ErrForbidden
		}
		return p, collaborationrun.ErrAuthorityDependency
	}
	if p.SubjectID != owner || p.IsService() || !p.CanAccessWorkspace(ws) {
		return p, collaborationrun.ErrForbidden
	}
	return p, nil
}

func (a roleAutoAuthority) ProveRoot(ctx context.Context, caller identity.Principal, q collaborationrun.RootProofRequest) (collaborationrun.RootProof, error) {
	p, err := a.owner(ctx, caller.SubjectID, q.WorkspaceID)
	if err != nil {
		return collaborationrun.RootProof{}, err
	}
	ctx = identity.WithPrincipal(ctx, p)
	detail, err := a.chat.GetConversation(ctx, p, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return collaborationrun.RootProof{}, err
	}
	c := detail.Conversation
	if c.UserID != p.SubjectID || c.ID != q.ConversationID || c.WorkspaceID != q.WorkspaceID || c.Type != workspaceagent.ConversationTypeAgentSession {
		return collaborationrun.RootProof{}, collaborationrun.ErrRootAuthorityRejected
	}
	if q.Source == collaborationrun.SourceGroupInvocation {
		return a.proveGroupIntake(ctx, p, q, c)
	}
	var turn *workspaceagent.Turn
	for i := range detail.Turns {
		if detail.Turns[i].ID == q.TurnID {
			turn = &detail.Turns[i]
		}
	}
	if turn == nil || turn.UserID != p.SubjectID || turn.WorkspaceID != q.WorkspaceID || turn.ConversationID != q.ConversationID || turn.Status == workspaceagent.TurnCanceled {
		return collaborationrun.RootProof{}, collaborationrun.ErrRootAuthorityRejected
	}
	if len(detail.Turns) == 0 || detail.Turns[len(detail.Turns)-1].ID != q.TurnID {
		return collaborationrun.RootProof{}, collaborationrun.ErrRootAuthorityRejected
	}
	var message *workspaceagent.Message
	for i := range detail.Messages {
		if detail.Messages[i].ID == turn.MessageID {
			message = &detail.Messages[i]
		}
	}
	if message == nil || message.Role != "user" || message.Action == "collaboration_receipt" {
		return collaborationrun.RootProof{}, collaborationrun.ErrRootFromContinuation
	}
	org, err := a.principals.WorkspaceOrganization(ctx, q.WorkspaceID)
	if err != nil {
		return collaborationrun.RootProof{}, err
	}
	project := collaborationrun.ProjectRef{Authority: collaborationrun.ProjectConversationWorkspace, ID: c.ID}
	if c.ProjectID != "" {
		project = collaborationrun.ProjectRef{Authority: collaborationrun.ProjectExecution, ID: c.ProjectID}
	}
	proof := collaborationrun.RootProof{Source: q.Source, HumanRequest: true, OwnerUserID: p.SubjectID, OrganizationID: org, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, TurnID: q.TurnID, MessageID: message.ID, CoordinatorID: "main:" + c.ID, Project: project, Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceDirect, ID: p.SubjectID}}
	groupID, shared, groupErr := currentConversationGroup(ctx, p, a.groups, detail)
	if shared {
		if groupErr != nil {
			return collaborationrun.RootProof{}, mapGroupAuthorityError(groupErr)
		}
		if q.Source != collaborationrun.SourceWebTurn || message.Recipient != nil {
			return collaborationrun.RootProof{}, collaborationrun.ErrRootAuthorityRejected
		}
		group, readErr := a.groups.Get(ctx, p, groupID)
		if readErr != nil {
			return collaborationrun.RootProof{}, mapGroupAuthorityError(readErr)
		}
		if !group.Membership.Write {
			return collaborationrun.RootProof{}, collaborationrun.ErrForbidden
		}
		proof.Audience = collaborationrun.Audience{Kind: collaborationrun.AudienceGroup, ID: groupID}
		proof.SharedGroup, err = frozenSharedGroupProof(turn.Instructions, groupID)
		if err != nil {
			return collaborationrun.RootProof{}, err
		}
		proof.RootRequestKey = "group-web:" + roleAutoDigest([]string{org, p.SubjectID, groupID, q.WorkspaceID, q.ConversationID, q.TurnID})
	} else {
		switch q.Source {
		case collaborationrun.SourceWebTurn:
			if message.Recipient != nil {
				return collaborationrun.RootProof{}, collaborationrun.ErrRootAuthorityRejected
			}
			proof.RootRequestKey = "web:" + roleAutoDigest([]string{org, p.SubjectID, q.WorkspaceID, q.ConversationID, q.TurnID})
		default:
			return collaborationrun.RootProof{}, collaborationrun.ErrRootAuthorityRejected
		}
	}
	proof.ProofDigest = roleAutoDigest(proof)
	if c.AgentBotID == workspaceagent.FusionBotAgentID && c.UserID == p.SubjectID && c.ID == q.ConversationID {
		proof.FusionBotID = collaborationrun.FusionBotAgentID
		proof.MainSessionID = c.ID
	}
	proof.ObservedAt, err = a.now(ctx)
	return proof, err
}

func (a roleAutoAuthority) CurrentTarget(ctx context.Context, caller identity.Principal, q collaborationrun.TargetScope, sessionID string) (collaborationrun.Participant, error) {
	if caller.SubjectID != q.OwnerUserID {
		return collaborationrun.Participant{}, collaborationrun.ErrForbidden
	}
	p, err := a.owner(ctx, q.OwnerUserID, q.WorkspaceID)
	if err != nil {
		return collaborationrun.Participant{}, err
	}
	ctx = identity.WithPrincipal(ctx, p)
	org, err := a.principals.WorkspaceOrganization(ctx, q.WorkspaceID)
	if err != nil {
		return collaborationrun.Participant{}, err
	}
	if org != q.OrganizationID {
		return collaborationrun.Participant{}, collaborationrun.ErrTargetMismatch
	}
	scope, err := a.scopes.ResolveConversationScope(ctx, p, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return collaborationrun.Participant{}, err
	}
	audience := collaborationrun.Audience{Kind: collaborationrun.AudienceDirect, ID: p.SubjectID}
	if scope.Audience == collaboration.ConversationAudienceShared {
		audience = collaborationrun.Audience{Kind: collaborationrun.AudienceGroup, ID: scope.AudienceID}
	} else if scope.Audience != collaboration.ConversationAudienceOwnerPrivate {
		return collaborationrun.Participant{}, collaborationrun.ErrTargetMismatch
	}
	if scope.OwnerUserID != p.SubjectID || scope.WorkspaceID != q.WorkspaceID || scope.ConversationID != q.ConversationID || audience != q.Audience {
		return collaborationrun.Participant{}, collaborationrun.ErrTargetMismatch
	}
	session, target, err := a.roles.AutomaticTarget(ctx, p, q.WorkspaceID, q.ConversationID, sessionID)
	if err != nil {
		return collaborationrun.Participant{}, err
	}
	if target.OwnerID != p.SubjectID || target.Generation > math.MaxInt64 {
		return collaborationrun.Participant{}, collaborationrun.ErrTargetMismatch
	}
	project := collaborationrun.ProjectRef{Authority: collaborationrun.ProjectConversationWorkspace, ID: q.ConversationID}
	if scope.ProjectID != "" {
		project = collaborationrun.ProjectRef{Authority: collaborationrun.ProjectExecution, ID: scope.ProjectID}
	}
	id := target.EnvironmentID
	if target.Kind == collaboration.ExecutionTargetMachine {
		id = target.MachineID
	}
	return collaborationrun.Participant{SessionID: session.ID, AgentID: session.Agent.AssetID, ReleaseID: session.Agent.ReleaseID, ReleaseVersion: session.Agent.ReleaseVersion, ReleaseDigest: session.Agent.ReleaseDigest, OwnerUserID: p.SubjectID, OrganizationID: org, WorkspaceID: q.WorkspaceID, Project: project, AudienceDigest: collaborationrun.AudienceDigest(audience), Execution: collaborationrun.ExecutionTarget{Kind: collaborationrun.ExecutionTargetKind(target.Kind), ID: id, Generation: int64(target.Generation)}}, nil
}

func (a roleAutoAuthority) CheckAuthority(ctx context.Context, root collaborationrun.Root) (collaborationrun.AuthorityVerdict, error) {
	p, err := a.owner(ctx, root.OwnerUserID, root.WorkspaceID)
	if errors.Is(err, collaborationrun.ErrForbidden) {
		return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "owner_access_revoked"}, nil
	}
	if err != nil {
		return collaborationrun.AuthorityVerdict{}, err
	}
	ctx = identity.WithPrincipal(ctx, p)
	if root.Source == collaborationrun.SourceGroupInvocation {
		return a.checkGroupIntake(ctx, p, root)
	}
	detail, err := a.chat.GetConversation(ctx, p, root.WorkspaceID, root.ConversationID)
	if errors.Is(err, workspaceagent.ErrForbidden) || errors.Is(err, workspaceagent.ErrNotFound) {
		return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "conversation_access_revoked"}, nil
	}
	if err != nil {
		return collaborationrun.AuthorityVerdict{}, err
	}
	if detail.Conversation.UserID != root.OwnerUserID || detail.Conversation.WorkspaceID != root.WorkspaceID {
		return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "conversation_owner_changed"}, nil
	}
	groupID, shared, groupErr := currentConversationGroup(ctx, p, a.groups, detail)
	if shared {
		if groupErr != nil {
			mapped := mapGroupAuthorityError(groupErr)
			if errors.Is(mapped, collaborationrun.ErrForbidden) {
				return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "group_access_revoked"}, nil
			}
			return collaborationrun.AuthorityVerdict{}, mapped
		}
		if root.Audience.Kind != collaborationrun.AudienceGroup || root.Audience.ID != groupID {
			return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "group_scope_changed"}, nil
		}
		group, readErr := a.groups.Get(ctx, p, groupID)
		if readErr != nil {
			mapped := mapGroupAuthorityError(readErr)
			if errors.Is(mapped, collaborationrun.ErrForbidden) {
				return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "group_access_revoked"}, nil
			}
			return collaborationrun.AuthorityVerdict{}, mapped
		}
		if !group.Membership.Write {
			return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "group_write_revoked"}, nil
		}
	} else if root.Audience.Kind == collaborationrun.AudienceGroup {
		return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "group_context_missing"}, nil
	}
	if root.Source == collaborationrun.SourceShareContinuation {
		return a.checkHistoricalShareAuthority(ctx, p, root)
	}
	for _, turn := range detail.Turns {
		if turn.ID == root.SourceTurnID {
			if (turn.Status == workspaceagent.TurnCanceled && !chatbridge.MainInputStoppedTurn(turn)) || (detail.Conversation.ContextStartAt != nil && turn.CreatedAt.Before(*detail.Conversation.ContextStartAt)) {
				return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "source_turn_stopped"}, nil
			}
			return a.checkParticipants(ctx, p, root)
		}
	}
	return collaborationrun.AuthorityVerdict{}, fmt.Errorf("%w: source turn unavailable", collaborationrun.ErrAuthorityDependency)
}

// 旧分享续作只校验既有记录；新分享来源无法经 ProveRoot 准入。
func (a roleAutoAuthority) checkHistoricalShareAuthority(ctx context.Context, p identity.Principal, root collaborationrun.Root) (collaborationrun.AuthorityVerdict, error) {
	if a.historicalShareAuthorized == nil {
		return collaborationrun.AuthorityVerdict{}, collaborationrun.ErrAuthorityDependency
	}
	valid, err := a.historicalShareAuthorized(ctx, root)
	if err != nil {
		return collaborationrun.AuthorityVerdict{}, err
	}
	if !valid {
		return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "share_scope_changed"}, nil
	}
	return a.checkParticipants(ctx, p, root)
}

func (a roleAutoAuthority) checkParticipants(ctx context.Context, p identity.Principal, root collaborationrun.Root) (collaborationrun.AuthorityVerdict, error) {
	if a.participants == nil {
		return collaborationrun.AuthorityVerdict{Valid: true}, nil
	}
	participants, err := a.participants(ctx, root.ID)
	if err != nil {
		return collaborationrun.AuthorityVerdict{}, err
	}
	for _, frozen := range collaborationrun.CurrentAuthorityParticipants(participants) {
		live, err := a.CurrentTarget(ctx, p, collaborationrun.TargetScope{OwnerUserID: root.OwnerUserID, OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, Audience: root.Audience}, frozen.SessionID)
		if errors.Is(err, collaboration.ErrForbidden) || errors.Is(err, collaboration.ErrConflict) || errors.Is(err, collaboration.ErrNotFound) || errors.Is(err, collaborationrun.ErrForbidden) || errors.Is(err, collaborationrun.ErrTargetMismatch) || errors.Is(err, assetlibrary.ErrForbidden) || errors.Is(err, assetlibrary.ErrNotFound) {
			return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "participant_access_revoked"}, nil
		}
		if err != nil {
			return collaborationrun.AuthorityVerdict{}, err
		}
		if !live.SameTarget(frozen) {
			return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "participant_binding_changed"}, nil
		}
	}
	return collaborationrun.AuthorityVerdict{Valid: true}, nil
}

var _ collaborationrun.RootAuthority = roleAutoAuthority{}
var _ collaborationrun.TargetVerifier = roleAutoAuthority{}
var _ collaborationrun.AuthorityChecker = roleAutoAuthority{}

func (a roleAutoAuthority) turnSource(_ context.Context, _ identity.Principal, _, _, _ string) (collaborationrun.SourceKind, error) {
	return collaborationrun.SourceWebTurn, nil
}
