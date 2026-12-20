package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func sharedFixture(t *testing.T) (context.Context, workspaceagent.SharedGroupContext) {
	t.Helper()
	s := gc.Snapshot{GroupChatID: "group", TopicID: "topic", Generation: "log-generation", AudienceRevision: 3, ProjectionScope: "group:group:history:1", HistoryFrom: 1, CutoffSeq: 1, Messages: []gc.Event{{MessageID: "one", Seq: 1, Revision: 1, SenderID: "user", Text: "shared discussion"}}}
	s.Digest = gc.SnapshotDigest(s)
	s.SnapshotID = s.Digest
	v := workspaceagent.SharedGroupContext{OwnerID: "user-a", WorkspaceID: "workspace-a", ConversationID: "conversation-a", Binding: gc.Binding{OwnerID: "user-a", ConsumerID: "conversation-a", RuntimeGeneration: "7"}, Snapshot: s}
	ctx, err := workspaceagent.WithSharedGroupContext(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, v
}

func TestSharedGroupContextFreezesDigestAndDoesNotAliasCaller(t *testing.T) {
	ctx, v := sharedFixture(t)
	v.Snapshot.Messages[0].Text = "private injected afterwards"
	frozen, _ := workspaceagent.SharedGroupContextForTest(ctx)
	if frozen.Snapshot.Messages[0].Text != "shared discussion" {
		t.Fatal("caller changed frozen context")
	}
	if _, err := workspaceagent.WithSharedGroupContext(t.Context(), v); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invalid digest accepted: %v", err)
	}
	v = frozen
	v.Binding.OwnerID = "another-owner"
	if _, err := workspaceagent.WithSharedGroupContext(t.Context(), v); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("owner override accepted: %v", err)
	}
	if err := workspaceagent.ValidSharedGroupScope(ctx, iam.Principal{SubjectID: "another-owner"}, "workspace-a", "conversation-a"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal(err)
	}
	if err := workspaceagent.ValidSharedGroupScope(ctx, iam.Principal{SubjectID: "user-a"}, "another-workspace", "conversation-a"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal(err)
	}
}

type sharedInstructionFixture struct{}

func (sharedInstructionFixture) ResolveInstructions(context.Context, iam.Principal, string, workspaceagent.ConversationType) ([]workspaceagent.InstructionSource, error) {
	return []workspaceagent.InstructionSource{{Kind: "platform", ID: "policy", Enabled: true, Content: "platform"}, {Kind: "personal", ID: "me", Enabled: true, Content: "private identity"}, {Kind: "employee_identity", ID: "root", Enabled: true, Content: "Root"}, {Kind: "employee_experience", ID: "private", Enabled: true, Content: "private learned method"}, {Kind: "group_employee_experience", ID: "group-method", Enabled: true, Content: "authorized group method"}}, nil
}

func TestSharedGroupInstructionExcludesPrivateSourcesAndPreservesFixedReferences(t *testing.T) {
	ctx, v := sharedFixture(t)
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Instructions: sharedInstructionFixture{}})
	// 不配置项目读取端口：群执行即使定位到个人项目，也不应读取其私有指令。
	snapshot, err := a.FreezeInstructionsForTest(ctx, iam.Principal{SubjectID: "user-a"}, "workspace-a", "private-project", "", workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatal(err)
	}
	text := workspaceagent.InstructionPrompt(snapshot)
	if strings.Contains(text, "private identity") || strings.Contains(text, "private learned method") || !strings.Contains(text, "shared discussion") || !strings.Contains(text, "authorized group method") {
		t.Fatal(text)
	}
	if !workspaceagent.MatchesSharedGroupContext(ctx, snapshot) || workspaceagent.MatchesSharedGroupContext(t.Context(), snapshot) {
		t.Fatal("group/private replay was not separated")
	}
	if !workspaceagent.HasGroupInstruction(snapshot) {
		t.Fatal("missing group frozen identity")
	}
	for _, source := range snapshot.Sources {
		if source.Kind == "group_context_binding" && source.ID == v.Snapshot.GroupChatID && source.Version == v.Snapshot.TopicID {
			return
		}
	}
	t.Fatal("missing group/topic reference")
}

func TestSharedGroupNativePreparerDoesNotReadPrivateMemory(t *testing.T) {
	ctx, v := sharedFixture(t)
	memory := &forbiddenPrivateMemory{}
	p := newPreparerFixture(t, &preparerTransport{}, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
	(*p.MemoryPtrForTest()) = memory
	q := preparerAcceptRequest(true)
	q.Conversation.UserID, q.Conversation.WorkspaceID, q.Conversation.ID = v.OwnerID, v.WorkspaceID, v.ConversationID
	q.Turn.PersonalMemorySnapshotID, q.Turn.PersonalMemorySnapshotSHA256 = workspaceagent.SharedContextSnapshotID, workspaceagent.SharedContextDigest()
	if summary, err := p.ContextSummaryForTest(ctx, iam.Principal{SubjectID: v.OwnerID}, q); err != nil || summary != "" || memory.calls != 0 {
		t.Fatalf("summary=%q calls=%d %v", summary, memory.calls, err)
	}
	q.Turn.PersonalMemorySnapshotID = "private"
	if _, err := p.ContextSummaryForTest(ctx, iam.Principal{SubjectID: v.OwnerID}, q); !errors.Is(err, workspaceagent.ErrInvalid) || memory.calls != 0 {
		t.Fatalf("private marker allowed: %v", err)
	}
}

func TestApplyGroupContextUsesTrustedOwnerAndProjectionRPC(t *testing.T) {
	ctx, v := sharedFixture(t)
	calls := 0
	r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
		calls++
		if owner != v.OwnerID || q.Operation != "group-context.apply" || q.WorkspaceID != v.WorkspaceID || q.ConversationID != v.ConversationID || q.GroupContext == nil {
			t.Fatalf("invalid trusted request: %+v", q)
		}
		return api.Response{Data: func() json.RawMessage { b, _ := json.Marshal(gc.Acknowledge(v.Snapshot, v.Binding)); return b }()}, nil
	})})
	ack, err := r.ApplyGroupContext(ctx, v.OwnerID, v.WorkspaceID, v.ConversationID, v.Binding, v.Snapshot)
	if err != nil || ack != gc.Acknowledge(v.Snapshot, v.Binding) {
		t.Fatalf("ack=%+v %v", ack, err)
	}
	if _, err = r.ApplyGroupContext(ctx, "different-owner", v.WorkspaceID, v.ConversationID, v.Binding, v.Snapshot); !errors.Is(err, workspaceagent.ErrForbidden) || calls != 1 {
		t.Fatalf("foreign owner reached RPC: calls=%d %v", calls, err)
	}
}
