package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type wakingPermissionCoordinator struct {
	mu          sync.Mutex
	ready       bool
	ensureCalls int
}

func (c *wakingPermissionCoordinator) PersonalSandboxState(context.Context, identity.Principal) (workspaceagent.PersonalSandboxSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ready {
		return workspaceagent.PersonalSandboxSnapshot{Exists: true, Ready: true, Healthy: true, Generation: 2}, nil
	}
	return workspaceagent.PersonalSandboxSnapshot{Exists: true, ColdOrWaking: true, Stopped: true, Generation: 1}, nil
}

func (c *wakingPermissionCoordinator) EnsurePersonalSandbox(context.Context, identity.Principal, string) (workspaceagent.PersonalSandboxSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureCalls++
	c.ready = true
	return workspaceagent.PersonalSandboxSnapshot{Exists: true, Ready: true, Healthy: true, Generation: 2}, nil
}

func TestRespondPermissionWakesColdSandboxAndDispatchesContinuationGrant(t *testing.T) {
	t.Parallel()
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})

	coord := &wakingPermissionCoordinator{}
	wakeStore := newMemoryWakeStore()
	(*app.SandboxCoordinatorPtrForTest()) = coord
	(*app.WakeStorePtrForTest()) = wakeStore
	(*app.WakeTriggerPtrForTest()) = func() {}

	var acceptedNatives []agentbotv1.RunRequest
	permissionRPCs := 0
	permID := "turn-interrupted-permission-1"
	inputHash := agentbotv1.CanonicalPermissionInputSHA256(`{"command":"go test ./..."}`)
	grant := &agentbotv1.ApprovedToolGrant{
		RequestID:      permID,
		ConversationID: "chat-cold",
		ToolName:       "bash",
		InputSHA256:    inputHash,
		OptionID:       "allow-once",
	}

	localRepo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		PostgresRepository: &workspaceagent.PostgresRepository{},
		Transport: localTransportFunc(func(_ context.Context, owner string, q agentconversationv1.Request) (agentconversationv1.Response, error) {
			if q.Operation == "permission" {
				permissionRPCs++
				raw, _ := json.Marshal(agentconversationv1.PermissionResolution{
					Accepted:           true,
					State:              "approved",
					WaitState:          "interrupted",
					ContinuationNeeded: true,
					Grant:              grant,
				})
				return agentconversationv1.Response{Data: raw}, nil
			}
			return agentconversationv1.Response{}, errors.New("unexpected transport op: " + q.Operation)
		}),
	})
	if err := app.SetLocalPermissionResponder(localRepo); err != nil {
		t.Fatal(err)
	}

	// 启动并中断一轮等待工具授权的会话。
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID: "pi", Text: "run tests", IdempotencyKey: "turn-1-key",
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	grant.ConversationID = accepted.Conversation.ID
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-1", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	permData, _ := json.Marshal(agentbotv1.Event{
		Sequence: 1,
		Kind:     "permission",
		Permission: &agentbotv1.Permission{
			ID:          permID,
			Title:       "bash",
			ToolName:    "bash",
			InputSHA256: inputHash,
			Options: []agentbotv1.PermissionOption{
				{ID: "allow-once", Name: "允许一次", Kind: "allow_once"},
				{ID: "reject-once", Name: "拒绝", Kind: "reject_once"},
			},
		},
	})
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventAgentACP, Data: permData}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{
		Disposition:      workspaceagent.Fail,
		ExpectedRevision: lease.Turn.Revision,
		FailureCode:      "permission_interrupted",
		FailureMessage:   "sandbox slept",
		Event:            workspaceagent.Event{Type: workspaceagent.EventTurnFailed, Data: json.RawMessage(`{}`)},
	})
	if err != nil {
		t.Fatal(err)
	}

	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	reply := agentbotv1.PermissionResponse{
		WorkspaceID:    "workspace-a",
		ConversationID: accepted.Conversation.ID,
		TurnID:         accepted.Turn.ID,
		RequestID:      permID,
		OptionID:       "allow-once",
	}
	if err := app.RespondAgentSessionPermission(t.Context(), owner, reply); err != nil {
		t.Fatalf("first RespondAgentSessionPermission failed: %v", err)
	}
	if coord.ensureCalls != 1 {
		t.Fatalf("expected EnsurePersonalSandbox called once, got %d", coord.ensureCalls)
	}
	if permissionRPCs != 1 {
		t.Fatalf("expected 1 permission RPC, got %d", permissionRPCs)
	}

	// 验证续跑 Turn 已受理并携带唯一确定性幂等键与 ApprovedToolGrant。
	detail, err := app.GetConversation(t.Context(), owner, "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 2 {
		t.Fatalf("expected 2 turns (interrupted + continuation), got %d", len(detail.Turns))
	}
	contTurn := detail.Turns[1]
	found, err := service.FindAcceptance(t.Context(), "user-a", "workspace-a", "permission-continuation:"+permID, workspaceagent.ConversationTypeAgentSession)
	if err != nil || found.Turn.ID != contTurn.ID {
		t.Fatalf("continuation turn idempotency mismatch: found=%+v err=%v", found, err)
	}

	// 验证 LocalRequestPreparer.Prepare 把 grant 注入 native.RunRequest 并绑定 continuationTurnId。
	preparer, err := workspaceagent.NewLocalRequestPreparer(workspaceagent.LocalRequestPreparerConfig{
		Principals: stubPrincipals{p: owner},
		Models: workerModelResolver{model: modelconfig.FrozenModel{
			Protocol: modelconfig.ModelProtocolOpenAIResponses,
			BaseURL:  "https://gateway.invalid/v1",
			APIKey:   "sk-test",
			Model:    "gpt-test",
		}},
		PersonalMemory: stubSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}},
		ActionModes:    fixedActionModes{mode: workspaceagent.ActionModeConfirmEach},
		Transport: localTransportFunc(func(_ context.Context, _ string, q agentconversationv1.Request) (agentconversationv1.Response, error) {
			raw, _ := json.Marshal(detail)
			return agentconversationv1.Response{Data: raw}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := preparer.Prepare(t.Context(), workspaceagent.AcceptRequest{
		Conversation:       detail.Conversation,
		Turn:               contTurn,
		Message:            detail.Messages[len(detail.Messages)-1],
		ApprovedToolGrants: []agentbotv1.ApprovedToolGrant{*grant},
	})
	if err != nil {
		t.Fatal(err)
	}
	acceptedNatives = append(acceptedNatives, prepared)
	if len(acceptedNatives[0].ApprovedToolGrants) != 1 || acceptedNatives[0].ApprovedToolGrants[0].ContinuationTurnID != contTurn.ID {
		t.Fatalf("prepared ApprovedToolGrants = %+v, want ContinuationTurnID=%s", acceptedNatives[0].ApprovedToolGrants, contTurn.ID)
	}

	// 重复点击同意必须幂等收敛到同一续跑 Turn。
	if err := app.RespondAgentSessionPermission(t.Context(), owner, reply); err != nil {
		t.Fatalf("duplicate RespondAgentSessionPermission failed: %v", err)
	}
	detail2, err := app.GetConversation(t.Context(), owner, "workspace-a", accepted.Conversation.ID)
	if err != nil || len(detail2.Turns) != 2 {
		t.Fatalf("duplicate approval created extra turns: len=%d err=%v", len(detail2.Turns), err)
	}
}

type stubSnapshotReader struct{ snapshot personalmemory.Snapshot }

func (s stubSnapshotReader) GetSnapshot(context.Context, identity.Principal, string) (personalmemory.Snapshot, error) {
	return s.snapshot, nil
}

type stubPrincipals struct{ p identity.Principal }

func (s stubPrincipals) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return s.p, nil
}

type fixedActionModes struct{ mode workspaceagent.ActionMode }

func (f fixedActionModes) Settings(context.Context, string, string, string) (workspaceagent.ActionModeSettings, error) {
	return workspaceagent.ActionModeSettings{WorkspaceMaximum: workspaceagent.VersionedActionMode{Mode: f.mode}}, nil
}
