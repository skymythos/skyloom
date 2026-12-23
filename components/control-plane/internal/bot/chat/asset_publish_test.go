package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type assetOperationsProbe struct{ calls int }

func (probe *assetOperationsProbe) ResolveTurnTools(_ context.Context, principal identity.Principal, workspace, conversation, turn string) ([]agentruntime.RuntimeTool, string, error) {
	probe.calls++
	if principal.SubjectID != "owner" || workspace != "ws" || conversation != "chat" || turn != "turn" {
		return nil, "", workspaceagent.ErrForbidden
	}
	return []agentruntime.RuntimeTool{{}}, "asset publishing", nil
}

// 回归实际 Worker 能力装配：Console Assistant 不需要开发机即可获得发布工具。
func TestAssetPublishingToolsReachConsoleAssistantWorker(t *testing.T) {
	probe := &assetOperationsProbe{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{AssistantOperations: probe}})
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}})
	capabilities, err := worker.FallbackAssistantCapabilitiesForTest(ctx, workspaceagent.ConversationTypeAssistantChat, workspaceagent.Lease{Turn: workspaceagent.Turn{ID: "turn", UserID: "owner", WorkspaceID: "ws", ConversationID: "chat"}}, nil, nil)
	if err != nil || probe.calls != 1 || len(capabilities.ToolsForTest()) != 1 || capabilities.PromptForTest() != "asset publishing" {
		t.Fatalf("calls=%d tools=%v err=%v", probe.calls, capabilities.ToolsForTest(), err)
	}
	_, err = worker.FallbackAssistantCapabilitiesForTest(t.Context(), workspaceagent.ConversationTypeAssistantChat, workspaceagent.Lease{}, nil, nil)
	if !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("missing actor: %v", err)
	}
}

func TestAssetPublishPayloadRejectsUnsafeEnvelopes(t *testing.T) {
	valid := `{"operationId":"marketplaceAssetPublish","body":{},"contractDigest":"digest","expiresAt":"2099-01-01T00:00:00Z"}`
	cases := []string{
		`null`, `{`, valid + `{}`,
		strings.Replace(valid, `"body":{}`, `"body":[]`, 1),
		strings.Replace(valid, `"body":{}`, `"body":null`, 1),
		strings.Replace(valid, `"digest"`, `""`, 1),
		strings.Replace(valid, `2099-01-01T00:00:00Z`, `0001-01-01T00:00:00Z`, 1),
		strings.Replace(valid, `marketplaceAssetPublish`, `memoryDistillationSave`, 1),
		strings.Replace(valid, `"body":{}`, `"body":{},"headers":{}`, 1),
	}
	if !workspaceagent.ValidAssetPublishPayload(json.RawMessage(valid)) {
		t.Fatal("valid publication rejected")
	}
	for _, input := range cases {
		if workspaceagent.ValidAssetPublishPayload(json.RawMessage(input)) {
			t.Fatalf("unsafe envelope accepted: %s", input)
		}
	}
}

func TestAssetPublishProposalReplayDoesNotExtendExpiry(t *testing.T) {
	service, _ := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	input := workspaceagent.ProposeActionRequest{ConversationID: "chat", TurnID: "turn", WorkspaceID: "ws", UserID: "owner", Kind: workspaceagent.ActionAssetPublish, Summary: "发布员工", Payload: json.RawMessage(`{"operationId":"marketplaceAssetPublish","body":{},"contractDigest":"digest","expiresAt":"2099-01-01T00:00:00Z"}`)}
	first, err := service.Propose(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	input.Payload = json.RawMessage(strings.Replace(string(input.Payload), "2099-01-01", "2099-02-01", 1))
	repeated, err := service.Propose(t.Context(), input)
	if err != nil || repeated.ID != first.ID || string(repeated.Payload) != string(first.Payload) {
		t.Fatalf("confirmation changed: %+v err=%v", repeated, err)
	}
	input.TurnID = "another-turn"
	other, err := service.Propose(t.Context(), input)
	if err != nil || other.ID == first.ID {
		t.Fatalf("turn identity not isolated: %+v err=%v", other, err)
	}
	if !errors.Is(service.SetAssetPublishExecutor(nil), workspaceagent.ErrInvalid) {
		t.Fatal("nil executor accepted")
	}
	var absent *workspaceagent.ProposalService
	if !errors.Is(absent.SetAssetPublishExecutor(nil), workspaceagent.ErrInvalid) {
		t.Fatal("nil service accepted")
	}
	_, err = service.ProposeAssetPublishForTest(t.Context(), workspaceagent.ProposeActionRequest{Payload: json.RawMessage(`{`)})
	if !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("bad JSON accepted: %v", err)
	}
}

// 发布必须成为可确认的动作，不能再被只支持创建表单的校验器拒绝。
func TestAssetPublishProposalCanBePrepared(t *testing.T) {
	service, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Propose(t.Context(), workspaceagent.ProposeActionRequest{
		ConversationID: "chat", TurnID: "turn", WorkspaceID: "ws", UserID: "owner",
		Kind: workspaceagent.ActionKind("asset.publish"), Summary: "发布员工 1.0.0（仅个人可用）",
		Payload: json.RawMessage(`{"operationId":"marketplaceAssetPublish","body":{"assetId":"employee","scope":"workspace","version":"1.0.0","notes":"first","expectedRevision":1},"contractDigest":"digest","expiresAt":"2099-01-01T00:00:00Z"}`),
	})
	if err != nil {
		t.Fatalf("Assistant cannot prepare an asset publishing confirmation: %v", err)
	}
}
