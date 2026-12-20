package workspaceagent_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type groupModelLockFixture struct {
	workerModelResolver
	lock workspaceagent.ModelLock
}

func (f *groupModelLockFixture) LockDefaultForRuntime(context.Context, string) (workspaceagent.ModelLock, error) {
	return f.lock, nil
}

func groupModelAdmission(t *testing.T) (*workspaceagent.Application, context.Context, iam.Principal, workspaceagent.SubmitTurnRequest, *groupModelLockFixture, *chattest.MemoryRepository) {
	t.Helper()
	ctx, group := sharedFixture(t)
	p := iam.Principal{SubjectID: group.OwnerID, WorkspaceIDs: []string{group.WorkspaceID}}
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	models := &groupModelLockFixture{lock: testModelLock}
	models.lock.CredentialUserID = p.SubjectID
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{})
	app, _ := workspaceagent.NewApplication(service, contexts, models)
	(*app.InstructionsPtrForTest()) = sharedInstructionFixture{}
	_ = app.SetConversationWorkspace(&fakeConversationWorkspace{})
	_, err := repo.PrepareConversation(ctx, workspaceagent.Conversation{ID: group.ConversationID, UserID: p.SubjectID,
		WorkspaceID: group.WorkspaceID, Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex",
		ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID,
		AgentBotRevision: 1, EnvironmentGeneration: 7})
	if err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.SubmitTurnRequest{WorkspaceID: group.WorkspaceID, ConversationID: group.ConversationID,
		RuntimeID: "codex", Text: "群内请求", IdempotencyKey: "group-request"}
	return app, ctx, p, q, models, repo
}

// 模型适配器即使返回合法的平台/他人锁，也必须在群请求持久受理之前被拒绝。
func TestGroupPersonalModelAdmissionRejectsWrongPayer(t *testing.T) {
	for _, owner := range []string{"", "other-user"} {
		t.Run("owner="+owner, func(t *testing.T) {
			app, ctx, p, q, models, repo := groupModelAdmission(t)
			models.lock.CredentialUserID = owner
			want := workspaceagent.ErrForbidden
			if owner == "" {
				want = workspaceagent.ErrPersonalCredentialUnavailable
			}
			if _, err := app.SubmitTurn(ctx, p, q); !errors.Is(err, want) {
				t.Fatalf("wrong payer was not rejected: %v", err)
			}
			detail, err := repo.GetConversation(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID)
			if err != nil || len(detail.Turns) != 0 {
				t.Fatalf("rejected request created a turn: %v", err)
			}
		})
	}
}

// 持久回执的错误归属不能靠重投修正或触发第二次执行；正确回执仍保持原锁版本。
func TestGroupPersonalModelReplayChecksFrozenPayer(t *testing.T) {
	app, ctx, p, q, _, repo := groupModelAdmission(t)
	first, err := app.SubmitTurn(ctx, p, q)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := app.SubmitTurn(ctx, p, q)
	if err != nil || replay.Turn.ID != first.Turn.ID || !replay.Turn.Model.Equal(first.Turn.Model) {
		t.Fatalf("replay changed the frozen payer: %v", err)
	}
	for _, owner := range []string{"", "other-user"} {
		for key, accepted := range repo.Acceptances {
			accepted.Turn.Model.CredentialUserID = owner
			repo.Acceptances[key] = accepted
		}
		if _, err = app.SubmitTurn(ctx, p, q); err == nil {
			t.Fatal("invalid historical payer was accepted")
		}
	}
	if len(repo.Turns) != 1 {
		t.Fatal("replay started another turn")
	}
}

func TestPersonalModelRejectsForeignPrincipalBeforeSecretLookup(t *testing.T) {
	gateway := &fakePlatformAgentModels{}
	models, _ := workspaceagent.NewPlatformModelResolver(gateway)
	lock := testModelLock
	lock.CredentialUserID = "user-a"
	for _, ctx := range []context.Context{t.Context(), iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "user-b"})} {
		if _, err := models.ResolvePersonal(ctx, lock); !errors.Is(err, llmgateway.ErrForbidden) {
			t.Fatalf("foreign resolution was not rejected: %v", err)
		}
	}
	if len(gateway.credentialRequests) != 0 {
		t.Fatal("foreign request reached credential storage")
	}
}

func TestGroupNativeInstructionsMatchAvailableDelegation(t *testing.T) {
	group := workspaceagent.Turn{Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "group_context"}}}}
	if prompt := workspaceagent.NativeTurnBaseInstructions(group); strings.Contains(prompt, "platform_assistant_delegate") || !strings.Contains(prompt, "请求发起人") {
		t.Fatal("group prompt advertises platform-paid delegation")
	}
	if workspaceagent.NativeTurnBaseInstructions(workspaceagent.Turn{}) != workspaceagent.NativeBaseInstructions() {
		t.Fatal("private conversation instructions changed")
	}
}

// 同一群的并发请求共享目录，不共享个人密钥或版本；通过真实加密 Registry 验证解析隔离。
func TestGroupPersonalCredentialsConcurrent(t *testing.T) {
	gateway, models, _, _ := credentialBoundaryModels(t)
	for _, user := range []string{"user-a", "user-b"} {
		ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: user})
		if _, err := gateway.SetCurrent(ctx, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "fixture-key-" + user}); err != nil {
			t.Fatal(err)
		}
	}
	for _, user := range []string{"user-a", "user-b"} {
		t.Run(user, func(t *testing.T) {
			t.Parallel()
			_, group := sharedFixture(t)
			group.OwnerID, group.Binding.OwnerID = user, user
			group.ConversationID, group.Binding.ConsumerID = "conversation-"+user, "conversation-"+user
			ctx, err := workspaceagent.WithSharedGroupContext(iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: user}), group)
			if err != nil {
				t.Fatal(err)
			}
			for range 8 {
				lock, err := models.LockModel(ctx, workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}, "codex")
				if err != nil || lock.CredentialUserID != user {
					t.Fatalf("concurrent credential lock mismatch: %v", err)
				}
				resolved, err := models.ResolvePersonal(ctx, lock)
				if err != nil || resolved.APIKey != "fixture-key-"+user {
					t.Fatalf("concurrent credential resolution mismatch: %v", err)
				}
			}
		})
	}
}
