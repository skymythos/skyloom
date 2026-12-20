package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

type reportingCLIResolver struct {
	nativeCLIResolver
	report func(context.Context, clibroker.AuthorizationRequired) error
}

func (r *reportingCLIResolver) OpenLarkCLI(ctx context.Context, principal iam.Principal, turn workspaceagent.Turn, authorize func(context.Context) error) ([]native.LarkCLIConnection, func(), error) {
	r.report = workspaceagent.LarkAuthorizationReporter(ctx)
	return r.nativeCLIResolver.OpenLarkCLI(ctx, principal, turn, authorize)
}

func missingLarkScope() clibroker.AuthorizationRequired {
	return clibroker.AuthorizationRequired{WorkspaceID: "workspace-a", Provider: "feishu", ConnectionID: "connection", Reason: "missing_scope", MissingScopes: []string{"docx:document:create"}}
}

func TestNativeLarkScopeFailurePersistsAuthorizationWithoutModelLink(t *testing.T) {
	for _, runtimeID := range []string{"codex", "claude", "pi", "deepseek"} {
		t.Run(runtimeID, func(t *testing.T) {
			testNativeLarkAuthorizationPersistence(t, runtimeID)
		})
	}
}

func testNativeLarkAuthorizationPersistence(t *testing.T, runtimeID string) {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	cli := &reportingCLIResolver{}
	runtime := &nativeSessionFixture{run: func(ctx context.Context, _ iam.Principal, _ native.RunRequest, emit func(native.Event) error) error {
		if cli.report == nil {
			t.Fatal("CLI lease has no authorization reporter")
		}
		if err := cli.report(ctx, missingLarkScope()); err != nil {
			return err
		}
		return emit(native.Event{Sequence: 1, Kind: "completed", Text: "缺少权限，请检查连接页面。"})
	}}
	worker := nativeCLIWorker(t, repository, runtime, cli)
	model := testModelLock
	if runtimeID == "claude" {
		model.Protocol = modelconfig.ModelProtocolAnthropicMessages
		worker.ConfigPtrForTest().Models = workerModelResolver{model: modelconfig.FrozenModel{Protocol: model.Protocol, APIKey: "model-secret"}}
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: runtimeID, WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "创建飞书文档", IdempotencyKey: "scope-recovery", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: model})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("processed=%t err=%v", processed, err)
	}
	detail, err := repository.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || detail.Turns[0].Status != workspaceagent.TurnSucceeded || cli.closes.Load() != 1 {
		t.Fatalf("authorization event broke turn completion or cleanup: detail=%+v err=%v", detail, err)
	}
	var count int
	for _, event := range detail.Events {
		if event.Type != workspaceagent.EventType(clibroker.AuthorizationRequiredEventType) {
			continue
		}
		var required clibroker.AuthorizationRequired
		if json.Unmarshal(event.Data, &required) != nil || !required.Valid() || len(required.MissingScopes) != 1 || required.MissingScopes[0] != "docx:document:create" {
			t.Fatalf("invalid persisted authorization event: %s", event.Data)
		}
		count++
	}
	if count != 1 {
		t.Fatalf("authorization events=%d", count)
	}
}

func TestLocalLarkAuthorizationReporterUsesBoundTurn(t *testing.T) {
	repository := &localEventRepository{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository}})
	report := worker.LocalLarkAuthorizationReporterForTest(workspaceagent.Turn{ID: "turn", UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: "conversation"})
	if err := report(t.Context(), missingLarkScope()); err != nil || len(repository.events) != 1 || repository.events[0].TurnID != "turn" {
		t.Fatalf("local event was not routed to bound turn: %v %+v", err, repository.events)
	}
	foreign := missingLarkScope()
	foreign.WorkspaceID = "other"
	if err := report(t.Context(), foreign); !errors.Is(err, workspaceagent.ErrInvalid) || len(repository.events) != 1 {
		t.Fatalf("foreign authorization event accepted: %v", err)
	}
}
