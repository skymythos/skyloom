package remote

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
)

func TestRemoteToolPreservesProviderSourceCallID(t *testing.T) {
	var recorded agentruntime.RuntimeToolCall
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolQuery, Name: "present", Version: "v1", Description: "read-only presentation", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}}, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		recorded = call
		return json.RawMessage(`{"ok":true}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	request := agentruntime.RuntimeRequest{TurnID: "turn", WorkspaceID: "workspace"}
	result := (&Client{}).executeTool(t.Context(), request, map[string]agentruntime.RuntimeTool{"present__v1": tools[0]}, &agentbotv1.ToolCall{CallId: "provider-call", Name: "present__v1", ArgumentsJson: []byte(`{}`)})
	if result.ErrorCode != "" || recorded.SourceCallID != "provider-call" || recorded.TurnID != "turn" || recorded.WorkspaceID != "workspace" {
		t.Fatalf("tool identity lost: code=%s call=%+v", result.ErrorCode, recorded)
	}
}

func TestRemoteEinoPresentationCarriesProviderIDAcrossBothMCPBridges(t *testing.T) {
	var modelCalls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if modelCalls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"id":"response-1","object":"response","output":[{"id":"fc-1","type":"function_call","status":"completed","call_id":"provider-call-id","name":"skymythos_ui_present__v1","arguments":"{\"spec\":{\"root\":\"result\"}}"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"response-2","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`)
	}))
	defer provider.Close()
	runtime, err := eino.New()
	if err != nil {
		t.Fatal(err)
	}
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, runtime)
	defer cleanup()
	var recorded agentruntime.RuntimeToolCall
	var artifacts []workspaceagent.UIArtifact
	request := agentruntime.RuntimeRequest{
		Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: provider.URL, APIKey: "secret", Model: "test", TurnID: "turn", WorkspaceID: "workspace", UserMessage: "present", MaxOutputTokens: 4096,
		ToolDefinitions: []agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolQuery, Name: "skymythos_ui_present", Version: "v1", Description: "present", InputSchema: json.RawMessage(`{"type":"object","properties":{"spec":{"type":"object"}},"required":["spec"],"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 4096}},
		ToolExecutor: agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			recorded = call
			if call.SourceCallID != "" {
				artifacts = append(artifacts, workspaceagent.UIArtifact{ToolCallID: call.SourceCallID, Candidate: call.Arguments})
			}
			return json.RawMessage(`{"ok":true}`), nil
		}),
		Budget: agentruntime.RuntimeBudget{Timeout: 5 * time.Second, MaxModelCalls: 2, MaxToolCalls: 1},
	}
	_, err = client.Run(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if modelCalls.Load() != 2 || recorded.SourceCallID != "provider-call-id" || recorded.TurnID != "turn" || recorded.WorkspaceID != "workspace" || len(artifacts) != 1 || artifacts[0].ToolCallID != "provider-call-id" || len(artifacts[0].Candidate) == 0 {
		t.Fatalf("calls=%d recorded=%+v artifacts=%+v", modelCalls.Load(), recorded, artifacts)
	}
}
