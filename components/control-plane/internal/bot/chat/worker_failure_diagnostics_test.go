package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type diagnosticFailureRuntime struct {
	presentation agentruntime.RuntimePresentation
	cause        error
}

func (r diagnosticFailureRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return agentruntime.RuntimeResult{Presentation: r.presentation}, r.cause
}

func TestWorkerFailureDiagnosticsSurviveDurableTurn(t *testing.T) {
	for _, tc := range []struct {
		name         string
		presentation agentruntime.RuntimePresentation
		cause        error
		want         string
	}{
		{"model rejection", agentruntime.RuntimePresentation{FailureStage: "model_response", FailureReason: "provider_rejected", FailureStatusCode: 400, FailureMessage: "模型网关返回 HTTP 400，拒绝本次请求。", TraceIDs: []string{"request-400"}}, errors.New("secret raw response"), "模型网关返回 HTTP 400，拒绝本次请求。"},
		{"tool timeout is not model timeout", agentruntime.RuntimePresentation{FailureStage: "tool_execution", FailureReason: "tool_timeout", FailureMessage: "工具执行超时，未完成本次工具调用。"}, context.DeadlineExceeded, "工具执行超时，未完成本次工具调用。"},
		{"tool argument metadata excludes argument body", agentruntime.RuntimePresentation{FailureStage: "tool_execution", FailureReason: "invalid_tool_arguments", FailureMessage: "工具参数格式无效，未执行工具调用。", ToolArgumentFailure: &agentruntime.ToolArgumentFailure{ToolName: "write_file", Issue: "invalid_json", ArgumentBytes: 91, JSONOffset: 48}}, errors.New(`tool arguments: {"path":"/private.txt","content":"do-not-persist"}`), "工具参数格式无效，未执行工具调用。"},
		{"remote unavailable", agentruntime.RuntimePresentation{FailureStage: "runtime_transport", FailureReason: "transport_failed", FailureTransportCode: "Unavailable", FailureMessage: "控制面与 AgentBot 的连接不可用。"}, errors.New("secret transport"), "控制面与 AgentBot 的连接不可用。"},
		{"unknown", agentruntime.RuntimePresentation{}, errors.New("secret unknown cause"), "当前记录未包含具体失败原因，请根据本轮标识排查。"},
		{"empty response", agentruntime.RuntimePresentation{}, nil, "模型未返回可用回复，请检查响应内容与协议兼容性。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := chattest.NewMemoryRepository()
			service, _ := workspaceagent.New(repo)
			worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repo, Runtime: diagnosticFailureRuntime{tc.presentation, tc.cause}, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "test"}}, WorkerID: "diagnostics", LeaseTTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "help", IdempotencyKey: "diagnostics", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = worker.ProcessOne(t.Context()); err != nil {
				t.Fatal(err)
			}
			detail, err := repo.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
			if err != nil {
				t.Fatal(err)
			}
			turn := detail.Turns[0]
			if turn.Status != workspaceagent.TurnFailed || turn.FailureMessage != tc.want {
				t.Fatalf("status=%s message=%q, want %q", turn.Status, turn.FailureMessage, tc.want)
			}
			var data struct {
				Presentation agentruntime.RuntimePresentation `json:"presentation"`
			}
			event := detail.Events[len(detail.Events)-1]
			if err = json.Unmarshal(event.Data, &data); err != nil {
				t.Fatal(err)
			}
			if data.Presentation.FailureStage != tc.presentation.FailureStage && tc.presentation.FailureStage != "" {
				t.Fatalf("lost stage: %+v", data.Presentation)
			}
			if data.Presentation.FailureStatusCode != tc.presentation.FailureStatusCode || data.Presentation.FailureTransportCode != tc.presentation.FailureTransportCode {
				t.Fatalf("lost status: %+v", data.Presentation)
			}
			if !reflect.DeepEqual(data.Presentation.ToolArgumentFailure, tc.presentation.ToolArgumentFailure) {
				t.Fatalf("tool argument failure=%+v want=%+v", data.Presentation.ToolArgumentFailure, tc.presentation.ToolArgumentFailure)
			}
			if strings.Contains(string(event.Data), "secret") || strings.Contains(turn.FailureMessage, "secret") || strings.Contains(string(event.Data), "do-not-persist") || strings.Contains(turn.FailureMessage, "do-not-persist") {
				t.Fatal("raw error leaked")
			}
		})
	}
}
