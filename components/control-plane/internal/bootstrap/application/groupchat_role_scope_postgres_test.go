package application

import (
	"errors"
	"testing"
	"time"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
)

func TestSharedGroupNativeWorkPersistsAudienceAndUsesTopicHistory(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	a, principals, c, q, _ := roleSharedGroupTurnFixture()
	principals.principal = f.p
	c.detail.Conversation.WorkspaceID = f.p.WorkspaceIDs[0]
	c.detail.Turns[0].WorkspaceID = f.p.WorkspaceIDs[0]
	q.WorkspaceID = f.p.WorkspaceIDs[0]
	// 默认话题历史限制不能覆盖新话题自己的水位。
	_, err := f.service.SetMember(t.Context(), f.p, groupchat.MemberRequest{GroupChatID: f.g.ID, ExpectedRevision: f.g.AudienceRevision, Member: groupchat.Member{UserID: f.p.SubjectID, WorkspaceID: q.WorkspaceID, Read: true, Write: true, HistoryFrom: 10}})
	if err != nil {
		t.Fatal(err)
	}
	topic, err := f.service.EnsureTopic(t.Context(), f.p, f.g.ID, "new-thread")
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.service.Send(t.Context(), f.p, groupchat.SendRequest{GroupChatID: f.g.ID, TopicID: topic.ID, Text: "thread task", IdempotencyKey: "thread-task"})
	if err != nil {
		t.Fatal(err)
	}
	c.detail.Turns[0].Instructions.Sources[0].ID = f.g.ID
	c.detail.Turns[0].Instructions.Sources[0].Version = topic.ID
	a.groups = f.service
	scopes := roleConversationScopes{chat: c, groups: f.service}
	a.scopes = scopes
	pool := f.x.receipts.(postgresGroupExecutions).pool
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.now = repo.Now
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: a, Targets: a, Checker: a, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "group-integration"})
	if err != nil {
		t.Fatal(err)
	}
	bridge := webLedBridge{auto: &roleAutoRuntime{repo: repo, service: service, authority: a}}
	root, err := bridge.fusionRoot(t.Context(), f.p, q.WorkspaceID, q.ConversationID, q.TurnID, true)
	if err != nil {
		t.Fatalf("native Web Group Work blocked: %v", err)
	}
	stored, err := repo.GetRoot(t.Context(), root.ID)
	if err != nil || stored.Audience.Kind != collaborationrun.AudienceGroup || stored.Audience.ID != f.g.ID || stored.ContractVersion != collaborationrun.ContractFusionBot || stored.Source != collaborationrun.SourceWebTurn || stored.CoordinatorID != chat.FusionBotAgentID {
		t.Fatalf("PG lost native group ownership: %+v %v", stored, err)
	}
	replayed, err := bridge.fusionRoot(t.Context(), f.p, q.WorkspaceID, q.ConversationID, q.TurnID, true)
	if err != nil || replayed.ID != root.ID {
		t.Fatalf("native replay=%+v %v", replayed, err)
	}
	selection, err := scopes.ResolveMemorySelection(t.Context(), f.p, rolememory.Selection{AgentID: "role", Kind: rolememory.KindBusiness, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if err != nil || selection.Audience.Kind != rolememory.AudienceGroup || selection.Audience.ID != stored.Audience.ID {
		t.Fatalf("memory scope drifted: %+v %v", selection, err)
	}
	c.detail.Turns[0].Status = chat.TurnSucceeded
	learning := employeeLearningSources{chat: c, groups: f.service}
	source := employeelearning.Source{WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, TurnID: q.TurnID, AudienceKind: "group", AudienceID: f.g.ID}
	if _, err = learning.Resolve(t.Context(), f.p, source); err != nil {
		t.Fatalf("topic learning used default history: %v", err)
	}
	g, err := f.service.Get(t.Context(), f.p, f.g.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.service.SetMember(t.Context(), f.p, groupchat.MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: groupchat.Member{UserID: f.p.SubjectID, WorkspaceID: q.WorkspaceID, Read: true, Write: true, HistoryFrom: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = scopes.ResolveConversationScope(t.Context(), f.p, q.WorkspaceID, q.ConversationID); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("topic history revoke ignored: %v", err)
	}
	if _, err = learning.Resolve(t.Context(), f.p, source); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("topic learning survived history revoke: %v", err)
	}
	verdict, err := a.CheckAuthority(t.Context(), stored)
	if err != nil || !verdict.Revoked || verdict.Valid {
		t.Fatalf("zero-member work survived topic revoke: %+v %v", verdict, err)
	}
}
