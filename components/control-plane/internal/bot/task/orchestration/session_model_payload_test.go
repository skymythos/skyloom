package remotetask

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// runnerSessionModelWire 对齐 Runner dag.ModelSelection；跨组件 internal 边界不能直接导入。
// 独立列出允许字段，使用同样的 uint64 容量与严格解码，避免控制面类型自解码掩盖 schema 漂移。
type runnerSessionModelWire struct {
	Composer            *native.ComposerSelection            `json:"composer,omitempty"`
	Source              string                               `json:"source,omitempty"`
	LocalCLI            *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	GatewayID           string                               `json:"gatewayId"`
	GatewayRevision     uint64                               `json:"gatewayRevision"`
	CredentialRevision  uint64                               `json:"credentialRevision"`
	Profile             string                               `json:"profile"`
	ProviderID          string                               `json:"providerId"`
	ModelID             string                               `json:"modelId"`
	Protocol            string                               `json:"protocol"`
	ContextWindowTokens uint64                               `json:"contextWindowTokens,omitempty"`
	MaxOutputTokens     uint64                               `json:"maxOutputTokens,omitempty"`
	Pricing             llmcost.Snapshot                     `json:"pricing"`
}

func strictRunnerModelPayload(t *testing.T, raw []byte) runnerSessionModelWire {
	t.Helper()
	var model runnerSessionModelWire
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&model); err != nil {
		t.Fatalf("Runner rejects actual model payload: %v; payload=%s", err, raw)
	}
	if decoder.Decode(new(any)) != io.EOF {
		t.Fatalf("unexpected trailing model payload: %s", raw)
	}
	return model
}

// 三个真实出口都必须投影到 Runner 合同，保留模型身份/容量/价格/Composer，能力集合只留控制面。
func TestSessionModelOutboundsMatchStrictRunnerContract(t *testing.T) {
	for _, endpoint := range []string{"followup", "composer-message", "composer-configuration"} {
		t.Run(endpoint, func(t *testing.T) {
			manager, runner, principal, record := composerManagerFixture(t)
			resolved, err := manager.resolveModel(t.Context(), principal.SubjectID, record.Request.ModelRef)
			if err != nil {
				t.Fatal(err)
			}
			resolved.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses}
			resolved.ContextWindowTokens = 200000
			resolved.MaxOutputTokens = 16384
			resolved.Pricing = llmcost.Freeze("pricing-payload", llmcost.Prices{Input: 1, Output: 2})
			record.Model = modelSelection(resolved)
			manager.records[record.TaskID] = record
			manager.resolveModel = func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
				return resolved, nil
			}
			reference := taskcontract.ModelRef{GatewayID: record.Model.GatewayID, Model: record.Model.Profile}
			var raw []byte
			var composer *native.ComposerSelection
			switch endpoint {
			case "followup":
				err = manager.SendSessionMessageWithModel(t.Context(), record.WorkspaceID, record.TaskID, "code", principal.SubjectID, "native", "continue", reference, false)
				if err == nil {
					raw = runner.commands[0].Command.(runnerport.SessionModelMessageCommand).ModelSelectionJSON
				}
			case "composer-message":
				composer = &native.ComposerSelection{Thinking: &native.ThinkingSelection{ConfigID: "effort", Value: "high"}}
				manager.sessionComposer = &composerResolver{}
				_, err = manager.SendComposerMessage(t.Context(), principal, taskcontract.SessionComposerMessage{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", SessionID: "native", MessageID: "payload-test", Message: "continue", Composer: composer})
				if err == nil {
					raw = runner.commands[0].Command.(runnerport.SessionModelMessageCommand).ModelSelectionJSON
				}
			case "composer-configuration":
				_, err = manager.ReadSessionComposer(t.Context(), principal, taskcontract.SessionComposerQuery{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", SessionID: "native", Kind: "configuration"})
				if err == nil {
					raw = runner.reads[0].ModelSelectionJSON
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			actual := strictRunnerModelPayload(t, raw)
			expected := runnerSessionModelWire{Composer: composer, GatewayID: resolved.GatewayID, GatewayRevision: resolved.GatewayRevision, CredentialRevision: resolved.CredentialRevision, Profile: resolved.Model, ProviderID: resolved.ProviderID, ModelID: resolved.ModelID, Protocol: string(runnerv1.ModelProtocolOpenAIResponses), ContextWindowTokens: 200000, MaxOutputTokens: 16384, Pricing: resolved.Pricing}
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("model projection lost frozen fields: actual=%#v expected=%#v", actual, expected)
			}
			stored := manager.records[record.TaskID].Model
			if !reflect.DeepEqual(stored.SupportedProtocols, record.Model.SupportedProtocols) {
				t.Fatal("outbound projection changed persisted capability set")
			}
			persisted, err := json.Marshal(stored)
			if err != nil || !bytes.Contains(persisted, []byte(`"supportedProtocols"`)) {
				t.Fatalf("persisted model lost capabilities: %s %v", persisted, err)
			}
		})
	}
}
