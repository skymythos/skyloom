package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestAssistantPendingConfirmationPreservesRevocableReadProof(t *testing.T) {
	t.Parallel()
	backend, _, _, principal, workspace, runtime, readable := newCrossWorkspaceAssistant(t)
	runtime.run = func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		invokeAssistantTool(t, ctx, request, 1, `{"operationId":"workspaceSettingsGet"}`)
		invokeAssistantTool(t, ctx, request, 2, `{"operationId":"workspaceSettingsGet","query":{"workspaceId":"`+workspace+`"}}`)
		invokeAssistantTool(t, ctx, request, 1, `{"operationId":"personalInstructionsSave"}`)
		requestAssistantConfirmation(t, ctx, request, `{"operationId":"personalInstructionsSave","body":{"enabled":true,"text":"新指令","expectedRevision":0}}`)
		return agentruntime.RuntimeResult{Text: "不能投递的虚假成功"}, ctx.Err()
	}
	actor := botchannel.Actor{UserID: principal.SubjectID}
	pending, err := processLegacyAssistant(backend, t.Context(), actor, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "查询后准备修改", IdempotencyKey: "guarded-confirmation", ReplyID: "guarded-reply"})
	if err != nil || pending.Assistant == nil || pending.Assistant.State != "confirmation_required" || pending.Session.PlatformAuthority == nil || len(pending.Session.PlatformAuthority.Reads) != 1 {
		t.Fatalf("pending=%#v %v", pending, err)
	}
	if strings.Contains(pending.Text, "虚假成功") {
		t.Fatal("model continued after confirmation boundary")
	}
	*readable = false
	if err := backend.CanDeliver(t.Context(), actor, pending.Session); err == nil {
		t.Fatal("pending card lost source authorization")
	}
}

func TestAssistantUnknownOutcomeDiscardsSourceDependentDisplayAndHistory(t *testing.T) {
	t.Parallel()
	session := botchannel.Session{History: []botchannel.Message{{Role: "assistant", Text: "private source"}}, PlatformAuthority: &botchannel.PlatformAuthority{Fingerprint: "old"}, AssistantTurn: &botchannel.AssistantTurn{ID: "turn", Version: 3, ReplyID: "reply", State: "executing", Insights: &imgateway.AssistantInsights{ThinkingSummary: "private source"}}}
	result := assistantReceiptResult(session, botchannel.Execution{}, assistantPrincipalFixture{}.principal, json.RawMessage(`{"status":"unknown"}`))
	if result.Operation != nil || result.Assistant.State != "unknown" || len(result.Session.History) != 0 || result.Session.PlatformAuthority != nil || result.Assistant.Insights.ThinkingSummary != "" {
		t.Fatalf("result=%#v", result)
	}
}

func requestAssistantConfirmation(t *testing.T, ctx context.Context, request agentruntime.RuntimeRequest, arguments string) {
	t.Helper()
	tool := request.AdditionalTools[2]
	_, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: tool.Definition().ProviderName(), Arguments: json.RawMessage(arguments)})
	if err == nil || ctx.Err() == nil {
		t.Fatalf("proposal did not stop runtime: %v %v", err, ctx.Err())
	}
}

func completeAssistantConfirmation(t *testing.T, backend *larkPlatformBackend, actor botchannel.Actor, pending botchannel.Result) botchannel.Result {
	t.Helper()
	turn := pending.Session.AssistantTurn
	accepted, err := backend.ProcessControl(t.Context(), actor, pending.Session, botchannel.ControlInput{Action: "assistant_confirm", Value: turn.Pending.ID, ExpectedRevision: turn.Version, Card: &imgateway.ConversationView{Assistant: turn.View()}})
	if err != nil || accepted.Operation == nil || accepted.Session.AssistantTurn.State != "executing" {
		t.Fatalf("accepted=%#v %v", accepted, err)
	}
	written, err := backend.AdvanceOperation(t.Context(), actor, accepted.Session, *accepted.Operation)
	if err != nil || written.Operation == nil || written.Session.AssistantTurn.State != "reporting" {
		t.Fatalf("written=%#v %v", written, err)
	}
	result, err := backend.AdvanceOperation(t.Context(), actor, written.Session, *written.Operation)
	if err != nil || result.Assistant == nil || result.Assistant.State != "completed" {
		t.Fatalf("report=%#v %v", result, err)
	}
	return result
}
