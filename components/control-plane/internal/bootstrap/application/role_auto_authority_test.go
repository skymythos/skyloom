package application

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type autoPrincipals struct {
	principal identity.Principal
	err       error
}

type autoMemberAuthority struct {
	session collaboration.Session
	target  collaboration.ExecutionTarget
	err     error
}

func (f *autoMemberAuthority) AutomaticTarget(context.Context, identity.Principal, string, string, string) (collaboration.Session, collaboration.ExecutionTarget, error) {
	return f.session, f.target, f.err
}

type autoScope struct {
	scope collaboration.ConversationScope
}

func (s autoScope) ResolveConversationScope(context.Context, identity.Principal, string, string) (collaboration.ConversationScope, error) {
	return s.scope, nil
}

func TestAutoParticipantAuthorityDistinguishesRevocationAndDependency(t *testing.T) {
	t.Parallel()
	a, p, _, _, _ := autoAuthorityFixture()
	roles := &autoMemberAuthority{session: collaboration.Session{ID: "member", Agent: collaboration.AgentLock{AssetID: "agent", ReleaseID: "release", ReleaseVersion: "1", ReleaseDigest: "digest"}}, target: collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetMachine, MachineID: "machine", OwnerID: "owner", Generation: 2}}
	a.roles = roles
	a.scopes = autoScope{collaboration.ConversationScope{OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "conv", Audience: collaboration.ConversationAudienceOwnerPrivate}}
	root := collaborationrun.Root{ID: "root", OwnerUserID: "owner", OrganizationID: "org", WorkspaceID: "ws", ConversationID: "conv", SourceTurnID: "turn", Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceDirect, ID: "owner"}}
	frozen, err := a.CurrentTarget(t.Context(), p.principal, collaborationrun.TargetScope{OwnerUserID: root.OwnerUserID, OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, Audience: root.Audience}, "member")
	if err != nil {
		t.Fatal(err)
	}
	a.participants = func(context.Context, string) ([]collaborationrun.Participant, error) {
		return []collaborationrun.Participant{frozen}, nil
	}
	if v, e := a.CheckAuthority(t.Context(), root); e != nil || !v.Valid {
		t.Fatalf("valid member: %+v %v", v, e)
	}
	roles.err = collaboration.ErrAgentUnavailable
	if v, e := a.CheckAuthority(t.Context(), root); e == nil || v.Revoked || v.Valid {
		t.Fatalf("dependency became revocation: %+v %v", v, e)
	}
	roles.err = collaboration.ErrForbidden
	if v, e := a.CheckAuthority(t.Context(), root); e != nil || !v.Revoked {
		t.Fatalf("revocation lost: %+v %v", v, e)
	}
	roles.err = nil
	roles.target.Generation++
	if v, e := a.CheckAuthority(t.Context(), root); e != nil || !v.Revoked || v.Evidence != "participant_binding_changed" {
		t.Fatalf("generation changed: %+v %v", v, e)
	}
	roles.target.Generation--
	roles.err = collaboration.ErrForbidden
	retired := frozen
	retired.SessionID = "retired-member"
	retired.MembershipState = collaborationrun.MembershipRetired
	a.participants = func(context.Context, string) ([]collaborationrun.Participant, error) {
		return []collaborationrun.Participant{retired}, nil
	}
	if v, e := a.CheckAuthority(t.Context(), root); e != nil || !v.Valid || v.Revoked {
		t.Fatalf("retired history revoked the root: %+v %v", v, e)
	}
}

func TestHistoricalShareRootChecksStoredScopeWithoutAdmittingNewShare(t *testing.T) {
	t.Parallel()
	a, p, _, _, _ := autoAuthorityFixture()
	root := collaborationrun.Root{
		ID: "old-root", Source: collaborationrun.SourceShareContinuation, SourceTurnID: "old-share",
		OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "conv",
		Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceDirect, ID: "owner"},
	}
	calls := 0
	a.historicalShareAuthorized = func(_ context.Context, got collaborationrun.Root) (bool, error) {
		calls++
		return got.ID == root.ID && got.SourceTurnID == root.SourceTurnID && got.OwnerUserID == root.OwnerUserID && got.Audience.ID == root.Audience.ID, nil
	}
	if verdict, err := a.CheckAuthority(t.Context(), root); err != nil || !verdict.Valid || calls != 1 {
		t.Fatalf("old authorized root = %+v %v, reads=%d", verdict, err, calls)
	}
	changed := root
	changed.SourceTurnID = "another-share"
	if verdict, err := a.CheckAuthority(t.Context(), changed); err != nil || !verdict.Revoked || verdict.Evidence != "share_scope_changed" {
		t.Fatalf("changed historical scope = %+v %v", verdict, err)
	}
	a.historicalShareAuthorized = nil
	if verdict, err := a.CheckAuthority(t.Context(), root); !errors.Is(err, collaborationrun.ErrAuthorityDependency) || verdict.Revoked {
		t.Fatalf("missing history reader was accepted: %+v %v", verdict, err)
	}
	a.historicalShareAuthorized = func(context.Context, collaborationrun.Root) (bool, error) {
		return false, errors.New("database unavailable")
	}
	if verdict, err := a.CheckAuthority(t.Context(), root); err == nil || verdict.Revoked {
		t.Fatalf("history read failure became revocation: %+v %v", verdict, err)
	}
	if _, err := a.ProveRoot(t.Context(), p.principal, collaborationrun.RootProofRequest{Source: collaborationrun.SourceShareContinuation, WorkspaceID: "ws", ConversationID: "conv", TurnID: root.SourceTurnID}); !errors.Is(err, collaborationrun.ErrRootAuthorityRejected) {
		t.Fatalf("retired share source was admitted: %v", err)
	}
}

func (p *autoPrincipals) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return p.principal, p.err
}
func (p *autoPrincipals) WorkspaceOrganization(context.Context, string) (string, error) {
	return "org", nil
}

type autoUsers struct {
	user identity.User
	err  error
}

func (p *autoUsers) FindUserByID(context.Context, string) (identity.User, error) {
	return p.user, p.err
}

type autoChat struct {
	detail workspaceagent.ConversationDetail
	err    error
}

func (c *autoChat) GetConversation(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error) {
	return c.detail, c.err
}

func (c *autoChat) ListConversations(context.Context, identity.Principal, string, workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	return nil, nil
}

func autoAuthorityFixture() (roleAutoAuthority, *autoPrincipals, *autoUsers, *autoChat, collaborationrun.RootProofRequest) {
	p := &autoPrincipals{principal: identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}}
	u := &autoUsers{user: identity.User{Status: identity.UserActive}}
	c := &autoChat{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "conv", UserID: "owner", WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAgentSession}, Turns: []workspaceagent.Turn{{ID: "turn", UserID: "owner", WorkspaceID: "ws", ConversationID: "conv", MessageID: "message", Status: workspaceagent.TurnRunning}}, Messages: []workspaceagent.Message{{ID: "message", TurnID: "turn", ConversationID: "conv", Role: "user", Text: "检查实现"}}}}
	a := roleAutoAuthority{principals: p, users: u, chat: c, now: func(context.Context) (time.Time, error) { return time.Now().UTC(), nil }}
	q := collaborationrun.RootProofRequest{Source: collaborationrun.SourceWebTurn, WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn"}
	return a, p, u, c, q
}

func TestAutoRootRequiresStoredCurrentHumanMessage(t *testing.T) {
	t.Parallel()
	a, p, _, c, q := autoAuthorityFixture()
	proof, err := a.ProveRoot(t.Context(), p.principal, q)
	if err != nil || !proof.HumanRequest || proof.MessageID != "message" || proof.CoordinatorID != "main:conv" || proof.Project.Authority != collaborationrun.ProjectConversationWorkspace {
		t.Fatalf("proof=%+v err=%v", proof, err)
	}
	c.detail.Messages[0].Role = "system"
	c.detail.Messages[0].Action = "collaboration_receipt"
	if _, err = a.ProveRoot(t.Context(), p.principal, q); !errors.Is(err, collaborationrun.ErrRootFromContinuation) {
		t.Fatalf("receipt became root: %v", err)
	}
	c.detail.Messages[0].Role = "user"
	c.detail.Messages[0].Action = ""
	c.detail.Turns = append(c.detail.Turns, workspaceagent.Turn{ID: "new-turn"})
	if _, err = a.ProveRoot(t.Context(), p.principal, q); !errors.Is(err, collaborationrun.ErrRootAuthorityRejected) {
		t.Fatalf("old request became current root: %v", err)
	}
}

func TestProveRootAttestsOnlyTheFixedFusionBot(t *testing.T) {
	t.Parallel()
	if workspaceagent.FusionBotAgentID != collaborationrun.FusionBotAgentID {
		t.Fatalf("main identity drifted: %s %s", workspaceagent.FusionBotAgentID, collaborationrun.FusionBotAgentID)
	}
	a, p, _, c, q := autoAuthorityFixture()
	proof, err := a.ProveRoot(t.Context(), p.principal, q)
	if err != nil || proof.CoordinatorID != "main:conv" || proof.FusionBotID != "" || proof.MainSessionID != "" {
		t.Fatalf("unmarked session became the fusion bot: %+v %v", proof, err)
	}
	c.detail.Conversation.AgentBotID = "role-developer"
	proof, err = a.ProveRoot(t.Context(), p.principal, q)
	if err != nil || proof.CoordinatorID != "main:conv" || proof.FusionBotID != "" || proof.MainSessionID != "" {
		t.Fatalf("professional role became the fusion bot: %+v %v", proof, err)
	}
	c.detail.Conversation.AgentBotID = workspaceagent.FusionBotAgentID
	proof, err = a.ProveRoot(t.Context(), p.principal, q)
	if err != nil || proof.CoordinatorID != "main:conv" || proof.FusionBotID != collaborationrun.FusionBotAgentID || proof.MainSessionID != "conv" {
		t.Fatalf("fixed fusion bot was not attested: %+v %v", proof, err)
	}
}

func TestAutoRootRecheckDistinguishesRevocationFromDependencyFailure(t *testing.T) {
	t.Parallel()
	a, p, u, c, _ := autoAuthorityFixture()
	root := collaborationrun.Root{OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "conv", SourceTurnID: "turn"}
	p.err = identity.ErrAuthenticationFailed
	u.err = errors.New("IAM offline")
	if v, err := a.CheckAuthority(t.Context(), root); err == nil || v.Revoked {
		t.Fatalf("dependency failure revoked root: %+v %v", v, err)
	}
	u.err = identity.ErrNotFound
	if v, err := a.CheckAuthority(t.Context(), root); err != nil || !v.Revoked || v.Evidence == "" {
		t.Fatalf("missing user kept access: %+v %v", v, err)
	}
	p.err = nil
	c.detail.Turns[0].Status = workspaceagent.TurnCanceled
	if v, err := a.CheckAuthority(t.Context(), root); err != nil || !v.Revoked || v.Evidence != "source_turn_stopped" {
		t.Fatalf("stopped source allowed: %+v %v", v, err)
	}
}
