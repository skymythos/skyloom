package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
)

type roleSharedGroupFixture struct {
	group groupchat.Group
	err   error
	calls int
}

func (f *roleSharedGroupFixture) Get(_ context.Context, _ iam.Principal, id string) (groupchat.Group, error) {
	f.calls++
	if id != f.group.ID {
		return groupchat.Group{}, groupchat.ErrForbidden
	}
	return f.group, f.err
}

func (f *roleSharedGroupFixture) GetTopic(ctx context.Context, p iam.Principal, id, topic string) (groupchat.Group, error) {
	g, err := f.Get(ctx, p, id)
	g.TopicID = topic
	return g, err
}

func roleSharedGroupTurnFixture() (roleAutoAuthority, *autoPrincipals, *autoChat, collaborationrun.RootProofRequest, *roleSharedGroupFixture) {
	a, p, _, c, q := autoAuthorityFixture()
	c.detail.Conversation.AgentBotID = chat.FusionBotAgentID
	digest := strings.Repeat("a", 64)
	c.detail.Turns[0].Instructions = &chat.InstructionSnapshot{Sources: []chat.InstructionSource{
		{Kind: "group_context_binding", ID: "shared-group", Version: "topic", Content: digest, Digest: digest, Enabled: true},
		{Kind: "group_context", ID: digest, Version: "1", Digest: digest, Content: `{"messages":[{"seq":1}]}`, Enabled: true},
	}}
	g := &roleSharedGroupFixture{group: groupchat.Group{ID: "shared-group", Membership: groupchat.Member{UserID: p.principal.SubjectID, WorkspaceID: "ws", Read: true, Write: true, HistoryFrom: 1}}}
	a.groups = g
	return a, p, c, q, g
}

func TestSharedGroupRoleProofAndScopeKeepTheSameCurrentAudience(t *testing.T) {
	t.Parallel()
	a, p, c, q, g := roleSharedGroupTurnFixture()
	proof, err := a.ProveRoot(t.Context(), p.principal, q)
	if err != nil || proof.Audience.Kind != collaborationrun.AudienceGroup || proof.Audience.ID != g.group.ID || proof.IM != nil || proof.Group != nil || proof.SharedGroup == nil || proof.SharedGroup.CutoffSeq != 1 {
		t.Fatalf("group Root proof=%+v %v", proof, err)
	}
	scopes := roleConversationScopes{chat: c, groups: g}
	scope, err := scopes.ResolveConversationScope(t.Context(), p.principal, "ws", "conv")
	if err != nil || scope.Audience != collaboration.ConversationAudienceShared || scope.AudienceID != g.group.ID {
		t.Fatalf("scope=%+v %v", scope, err)
	}
	g.group.Membership.Write = false
	if _, err = a.ProveRoot(t.Context(), p.principal, q); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("read-only member opened work: %v", err)
	}
	g.group.Membership.Write = true
	g.group.Membership.HistoryFrom = 2
	if _, err = scopes.ResolveConversationScope(t.Context(), p.principal, "ws", "conv"); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("restricted history remained readable: %v", err)
	}
	if _, err = a.ProveRoot(t.Context(), p.principal, q); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("restricted history opened work: %v", err)
	}
}

func TestSharedGroupScopeRejectsMixedPrivateHistoryAndDependencyFallback(t *testing.T) {
	t.Parallel()
	a, p, c, q, g := roleSharedGroupTurnFixture()
	c.detail.Turns = append([]chat.Turn{{ID: "private", UserID: p.principal.SubjectID}}, c.detail.Turns...)
	if _, err := a.ProveRoot(t.Context(), p.principal, q); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("private history accepted: %v", err)
	}
	c.detail.Turns = c.detail.Turns[1:]
	g.err = errors.New("object store offline")
	if _, err := a.ProveRoot(t.Context(), p.principal, q); !errors.Is(err, collaborationrun.ErrAuthorityDependency) {
		t.Fatalf("dependency treated as a private audience: %v", err)
	}
	g.err = groupchat.ErrForbidden
	if _, err := a.ProveRoot(t.Context(), p.principal, q); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("revoked group accepted: %v", err)
	}
}

func TestGroupRoleMemoryDoesNotDowngradeNewGroupRevocationToLegacy(t *testing.T) {
	t.Parallel()
	_, p, _, _, g := roleSharedGroupTurnFixture()
	access := groupRoleMemoryAccess{groups: g}
	scope := rolememory.Scope{AgentID: "role", Audience: rolememory.Audience{Kind: rolememory.AudienceGroup, ID: g.group.ID}}
	if err := access.AuthorizeGroupRoleMemory(t.Context(), p.principal, rolememory.ActionRead, scope); err != nil {
		t.Fatal(err)
	}
	g.group.Membership.Write = false
	if err := access.AuthorizeGroupRoleMemory(t.Context(), p.principal, rolememory.ActionWrite, scope); !errors.Is(err, rolememory.ErrForbidden) {
		t.Fatalf("read-only group wrote memory: %v", err)
	}
	g.err = groupchat.ErrForbidden
	if err := access.AuthorizeGroupRoleMemory(t.Context(), p.principal, rolememory.ActionRead, scope); !errors.Is(err, rolememory.ErrForbidden) {
		t.Fatalf("revocation downgraded: %v", err)
	}
	before := g.calls
	scope.Audience.ID = "group-" + strings.Repeat("b", 64)
	_ = access.AuthorizeGroupRoleMemory(t.Context(), p.principal, rolememory.ActionRead, scope)
	if g.calls != before {
		t.Fatal("legacy IM group incorrectly resolved through new GroupChat")
	}
}

func TestSharedGroupAuthorityRechecksZeroMemberWork(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"valid", "read-revoked", "write-revoked", "history-revoked", "dependency", "binding-removed", "different-audience", "private-audience"} {
		t.Run(mode, func(t *testing.T) {
			a, p, c, _, g := roleSharedGroupTurnFixture()
			root := collaborationrun.Root{ID: "root", OwnerUserID: p.principal.SubjectID, WorkspaceID: "ws", ConversationID: "conv", SourceTurnID: "turn", Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceGroup, ID: g.group.ID}}
			switch mode {
			case "read-revoked":
				g.err = groupchat.ErrForbidden
			case "write-revoked":
				g.group.Membership.Write = false
			case "history-revoked":
				g.group.Membership.HistoryFrom = 2
			case "dependency":
				g.err = errors.New("database unavailable")
			case "binding-removed":
				c.detail.Turns[0].Instructions = nil
			case "different-audience":
				root.Audience.ID = "other-group"
			case "private-audience":
				root.Audience = collaborationrun.Audience{Kind: collaborationrun.AudienceDirect, ID: p.principal.SubjectID}
			}
			verdict, err := a.CheckAuthority(t.Context(), root)
			if mode == "valid" {
				if err != nil || !verdict.Valid || verdict.Revoked {
					t.Fatalf("valid group=%+v %v", verdict, err)
				}
			} else if mode == "dependency" {
				if !errors.Is(err, collaborationrun.ErrAuthorityDependency) || verdict.Valid || verdict.Revoked {
					t.Fatalf("dependency=%+v %v", verdict, err)
				}
			} else if err != nil || verdict.Valid || !verdict.Revoked {
				t.Fatalf("revocation=%+v %v", verdict, err)
			}
		})
	}
}

func TestSharedGroupScopeRejectsOrphanAndPrivateMessages(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"orphan", "without-turn", "private-share", "mixed-binding"} {
		t.Run(mode, func(t *testing.T) {
			a, p, c, q, g := roleSharedGroupTurnFixture()
			switch mode {
			case "orphan":
				c.detail.Messages = append(c.detail.Messages, chat.Message{TurnID: "missing"})
			case "without-turn":
				c.detail.Messages = append(c.detail.Messages, chat.Message{})
			case "private-share":
				c.detail.Messages = append(c.detail.Messages, chat.Message{TurnID: "turn", Action: "share_snapshot"})
			case "mixed-binding":
				c.detail.Turns[0].Instructions.Sources = append(c.detail.Turns[0].Instructions.Sources, chat.InstructionSource{Kind: "group_context_binding", ID: "other-group", Version: "topic", Enabled: true})
			}
			if _, err := a.ProveRoot(t.Context(), p.principal, q); !errors.Is(err, collaborationrun.ErrForbidden) {
				t.Fatalf("proof allowed private history: %v", err)
			}
			if _, err := (roleConversationScopes{chat: c, groups: g}).ResolveConversationScope(t.Context(), p.principal, "ws", "conv"); !errors.Is(err, collaboration.ErrForbidden) {
				t.Fatalf("memory allowed private history: %v", err)
			}
		})
	}
}

// 没有群受众时，Agent Session 的记忆受众是会话所有人自己；其他人看到的不是私有受众。
func TestPrivateAgentSessionScopeBelongsToItsOwner(t *testing.T) {
	t.Parallel()
	_, p, _, c, _ := autoAuthorityFixture()
	scopes := roleConversationScopes{chat: c, groups: &roleSharedGroupFixture{}}
	scope, err := scopes.ResolveConversationScope(t.Context(), p.principal, "ws", "conv")
	if err != nil || scope.Audience != collaboration.ConversationAudienceOwnerPrivate || scope.OwnerUserID != "owner" {
		t.Fatalf("scope=%+v %v", scope, err)
	}
	c.detail.Conversation.Type = chat.ConversationTypeAssistantChat
	if scope, err = scopes.ResolveConversationScope(t.Context(), p.principal, "ws", "conv"); err != nil || scope.Audience == collaboration.ConversationAudienceOwnerPrivate {
		t.Fatalf("assistant chat scope=%+v %v", scope, err)
	}
}
