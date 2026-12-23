package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 装饰器仅公开 Repository 合同，不暴露具体本地仓储类型。
type decoratedConversationRepository struct{ workspaceagent.Repository }

func TestAcceptanceRouteRequiresExplicitConversationType(t *testing.T) {
	calls := 0
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
		calls++
		if owner != "user-a" || q.Operation != "find" || q.WorkspaceID != "workspace-a" || q.IdempotencyKey != "retry" {
			t.Fatalf("unexpected route: %s %+v", owner, q)
		}
		data, _ := json.Marshal(api.Acceptance{Conversation: api.Conversation{ID: "runner-conversation", Type: string(workspaceagent.ConversationTypeAgentSession)}})
		return api.Response{Data: data}, nil
	})})
	service, err := workspaceagent.New(decoratedConversationRepository{repo})
	if err != nil {
		t.Fatal(err)
	}
	// 没有 context 标记的正常调用仍命中 Runner；缺失类型在任何 I/O 前失败。
	accepted, err := service.FindAcceptance(t.Context(), "user-a", "workspace-a", "retry", workspaceagent.ConversationTypeAgentSession)
	if err != nil || accepted.Conversation.ID != "runner-conversation" {
		t.Fatalf("acceptance=%+v err=%v", accepted, err)
	}
	for _, kind := range []workspaceagent.ConversationType{"", "unknown"} {
		if _, err = service.FindAcceptance(t.Context(), "user-a", "workspace-a", "retry", kind); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("kind=%q err=%v", kind, err)
		}
	}
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestPermissionResponderDoesNotDependOnRepositoryConcreteType(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(decoratedConversationRepository{repository})
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})
	fallback := &nativeSessionFixture{}
	if err := app.SetConversationWorkspace(fallback); err != nil {
		t.Fatal(err)
	}
	calls := 0
	endpointError := errors.New("permission endpoint unavailable")
	responder := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
		calls++
		if owner != "user-a" || q.Operation != "permission" || q.Permission == nil || q.Permission.OptionID != "allow-once" {
			t.Fatalf("unexpected permission: %s %+v", owner, q)
		}
		return api.Response{}, endpointError
	})})
	if err := app.SetLocalPermissionResponder(responder); err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "edit", IdempotencyKey: "permission-route", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "permission", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(native.Event{Sequence: 1, Kind: "permission", Permission: &native.Permission{ID: "permission-1", Options: []native.PermissionOption{{ID: "allow-once", Kind: "allow_once"}}}})
	_, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventAgentACP, Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	input := native.PermissionResponse{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, RequestID: "permission-1", OptionID: "invented"}
	if err = app.RespondAgentSessionPermission(t.Context(), owner, input); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("invalid option reached endpoint")
	}
	input.OptionID = "allow-once"
	if err = app.RespondAgentSessionPermission(t.Context(), owner, input); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("endpoint failure=%v", err)
	}
	if calls != 1 || fallback.permissionCalls != 0 {
		t.Fatalf("local=%d fallback=%d", calls, fallback.permissionCalls)
	}
}

func TestLocalConversationRepositoryRequiresCompleteDependencies(t *testing.T) {
	transport := localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) { return api.Response{}, nil })
	prepare := func(context.Context, workspaceagent.AcceptRequest) (native.RunRequest, error) {
		return native.RunRequest{}, nil
	}
	config := workspaceagent.LocalConversationRepositoryConfig{Repository: &workspaceagent.PostgresRepository{}, Transport: transport, Prepare: prepare}
	for _, missing := range []string{"repository", "transport", "prepare"} {
		invalid := config
		switch missing {
		case "repository":
			invalid.Repository = nil
		case "transport":
			invalid.Transport = nil
		case "prepare":
			invalid.Prepare = nil
		}
		if _, err := workspaceagent.NewLocalConversationRepository(invalid); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("missing=%s err=%v", missing, err)
		}
	}
	if _, err := workspaceagent.NewLocalConversationRepository(config); err != nil {
		t.Fatal(err)
	}
}

// 重用幂等键不能绕过会话类型隔离。
func TestAcceptanceLookupRejectsDifferentConversationType(t *testing.T) {
	service, err := workspaceagent.New(chattest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "hello", IdempotencyKey: "same-key", ConversationType: workspaceagent.ConversationTypeAssistantChat, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []workspaceagent.ConversationType{workspaceagent.ConversationTypeAgentSession} {
		if _, err := service.FindAcceptance(t.Context(), "user-a", "workspace-a", "same-key", kind); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
			t.Fatalf("kind=%q err=%v", kind, err)
		}
	}
	replay, err := service.FindAcceptance(t.Context(), "user-a", "workspace-a", "same-key", workspaceagent.ConversationTypeAssistantChat)
	if err != nil || replay.Turn.ID != accepted.Turn.ID {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
}
