package application

import (
	"context"
	"encoding/json"
	"errors"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5"
)

// 所有 Authority 副本共享该只在启动期安装的入口，预处理任务不是虚构的 Runner Turn。
type groupIntakeAuthority struct{ reports *workReports }

func (a roleAutoAuthority) proveGroupIntake(ctx context.Context, p iam.Principal, q collaborationrun.RootProofRequest, c chat.Conversation) (collaborationrun.RootProof, error) {
	if !a.intakeAuthorityReady() || c.AgentBotID != collaborationrun.FusionBotAgentID {
		return collaborationrun.RootProof{}, collaborationrun.ErrRootAuthorityRejected
	}
	r := a.intakes.reports
	s, err := r.proveIntakeScope(ctx, p, q)
	if err != nil {
		return collaborationrun.RootProof{}, err
	}
	org, err := a.principals.WorkspaceOrganization(ctx, q.WorkspaceID)
	if err != nil {
		return collaborationrun.RootProof{}, err
	}
	proof := intakeRootProof(p, q, c, s, org)
	j, err := r.intakeInvocation(ctx, q.TurnID)
	if err != nil {
		return proof, err
	}
	proof.MessageID = j.MessageID
	proof.ProofDigest = roleAutoDigest(proof)
	proof.FusionBotID = collaborationrun.FusionBotAgentID
	proof.MainSessionID = c.ID
	proof.ObservedAt, err = a.now(ctx)
	return proof, err
}
func (a roleAutoAuthority) intakeAuthorityReady() bool {
	return a.intakes != nil && a.intakes.reports != nil
}
func (r *workReports) proveIntakeScope(ctx context.Context, p iam.Principal, q collaborationrun.RootProofRequest) (nativereport.Scope, error) {
	s, err := r.readIntakeScope(ctx, q.TurnID, p.SubjectID, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return s, err
	}
	if err = r.authorizeSource(ctx, s); err != nil {
		return s, err
	}
	if err = r.intakeProjectionAllowed(ctx, p, s); err != nil {
		return s, err
	}
	return s, nil
}
func (r *workReports) intakeProjectionAllowed(ctx context.Context, p iam.Principal, s nativereport.Scope) error {
	g, err := r.groups.GetTopic(ctx, p, s.GroupID, s.TopicID)
	if err != nil {
		return err
	}
	if !g.Membership.Write || g.Membership.WorkspaceID != s.WorkspaceID {
		return collaborationrun.ErrForbidden
	}
	snap, err := r.groups.Context(ctx, p, groups.ReadRequest{GroupChatID: s.GroupID, TopicID: s.TopicID, CutoffSeq: &s.CutoffSeq})
	if err != nil {
		return err
	}
	if snap.SnapshotID != s.SnapshotID {
		return collaborationrun.ErrForbidden
	}
	return nil
}
func intakeRootProof(p iam.Principal, q collaborationrun.RootProofRequest, c chat.Conversation, s nativereport.Scope, org string) collaborationrun.RootProof {
	project := collaborationrun.ProjectRef{Authority: collaborationrun.ProjectConversationWorkspace, ID: q.ConversationID}
	if c.ProjectID != "" {
		project = collaborationrun.ProjectRef{Authority: collaborationrun.ProjectExecution, ID: c.ProjectID}
	}
	return collaborationrun.RootProof{Source: collaborationrun.SourceGroupInvocation, HumanRequest: true, OwnerUserID: p.SubjectID, OrganizationID: org, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, TurnID: q.TurnID, CoordinatorID: collaborationrun.FusionBotAgentID, Project: project, Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceGroup, ID: s.GroupID}, RootRequestKey: "group-intake:" + q.TurnID, SharedGroup: &collaborationrun.SharedGroupProof{Verified: true, MemberVerified: true, GroupChatID: s.GroupID, TopicID: s.TopicID, SnapshotID: s.SnapshotID, SnapshotDigest: s.SnapshotID, CutoffSeq: s.CutoffSeq}}
}

func (a roleAutoAuthority) checkGroupIntake(ctx context.Context, p iam.Principal, root collaborationrun.Root) (collaborationrun.AuthorityVerdict, error) {
	if a.intakes == nil || a.intakes.reports == nil {
		return collaborationrun.AuthorityVerdict{}, collaborationrun.ErrAuthorityDependency
	}
	r := a.intakes.reports
	s, err := r.readIntakeScope(ctx, root.SourceTurnID, p.SubjectID, root.WorkspaceID, root.ConversationID)
	if err != nil {
		return collaborationrun.AuthorityVerdict{}, err
	}
	if s.RootID != root.ID || s.GroupID != root.Audience.ID {
		return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "intake_scope_changed"}, nil
	}
	if err = a.checkLiveIntake(ctx, p, root, s); err != nil {
		if definiteIntakeRevocation(err) {
			return collaborationrun.AuthorityVerdict{Revoked: true, Evidence: "intake_access_revoked"}, nil
		}
		return collaborationrun.AuthorityVerdict{}, err
	}
	return a.checkParticipants(ctx, p, root)
}

func (r *workReports) readIntakeScope(ctx context.Context, invocation, owner, ws, conversation string) (nativereport.Scope, error) {
	var raw []byte
	var root string
	err := r.store.Pool.QueryRow(ctx, `SELECT scope,root_id FROM fusion_work_intakes WHERE invocation_id=$1 AND owner_id=$2 AND workspace_id=$3 AND conversation_id=$4`, invocation, owner, ws, conversation).Scan(&raw, &root)
	var s nativereport.Scope
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil {
		return s, nativereport.ErrInvalid
	}
	s.RootID = root
	return s, nil
}

func (r *workReports) intakeScope(ctx context.Context, p iam.Principal, root collaborationrun.Root) (nativereport.Scope, error) {
	s, err := r.readIntakeScope(ctx, root.SourceTurnID, p.SubjectID, root.WorkspaceID, root.ConversationID)
	if err != nil {
		return s, err
	}
	if s.RootID != root.ID || s.GroupID != root.Audience.ID {
		return s, nativereport.ErrForbidden
	}
	s.RequirementRevision = root.RequirementRevision
	err = r.scopeMaterials(ctx, &s)
	return s, err
}

func (r *workReports) intakeInvocation(ctx context.Context, id string) (groups.Invocation, error) {
	var j groups.Invocation
	var raw []byte
	err := r.store.Pool.QueryRow(ctx, `SELECT id,owner_id,workspace_id,group_id,topic_id,employee_id,message_id,seq,snapshot_id,source FROM fusion_group_invocations WHERE id=$1`, id).Scan(&j.ID, &j.OwnerID, &j.WorkspaceID, &j.GroupID, &j.TopicID, &j.EmployeeID, &j.MessageID, &j.Seq, &j.SnapshotID, &raw)
	if err == nil {
		err = json.Unmarshal(raw, &j.Source)
	}
	return j, err
}

func (a roleAutoAuthority) checkLiveIntake(ctx context.Context, p iam.Principal, root collaborationrun.Root, s nativereport.Scope) error {
	r := a.intakes.reports
	if err := r.authorizeSource(ctx, s); err != nil {
		return err
	}
	if err := r.intakeProjectionAllowed(ctx, p, s); err != nil {
		return err
	}
	return a.intakeConversationAllowed(ctx, p, root)
}

func (a roleAutoAuthority) intakeConversationAllowed(ctx context.Context, p iam.Principal, root collaborationrun.Root) error {
	detail, err := a.chat.GetConversation(ctx, p, root.WorkspaceID, root.ConversationID)
	if err != nil {
		return err
	}
	if !intakeConversationMatches(detail, root) {
		return collaborationrun.ErrForbidden
	}
	var turn string
	err = a.intakes.reports.store.Pool.QueryRow(ctx, `SELECT e.turn_id FROM fusion_group_executions e JOIN fusion_work_intakes i ON i.execution_id=e.id WHERE i.invocation_id=$1 AND e.state IN ('accepted','replied')`, root.SourceTurnID).Scan(&turn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return intakeTurnAllowed(detail, turn)
}
func intakeConversationMatches(d chat.ConversationDetail, r collaborationrun.Root) bool {
	return d.Conversation.UserID == r.OwnerUserID && d.Conversation.ID == r.ConversationID && d.Conversation.WorkspaceID == r.WorkspaceID
}
func intakeTurnAllowed(detail chat.ConversationDetail, turn string) error {
	for _, t := range detail.Turns {
		if t.ID != turn {
			continue
		}
		if t.Status == chat.TurnCanceled || (detail.Conversation.ContextStartAt != nil && t.CreatedAt.Before(*detail.Conversation.ContextStartAt)) {
			return collaborationrun.ErrForbidden
		}
		return nil
	}
	return collaborationrun.ErrAuthorityDependency
}

func definiteIntakeRevocation(err error) bool {
	return errors.Is(err, chat.ErrForbidden) || errors.Is(err, chat.ErrNotFound) || errors.Is(err, collaborationrun.ErrForbidden) || errors.Is(err, groups.ErrForbidden)
}
