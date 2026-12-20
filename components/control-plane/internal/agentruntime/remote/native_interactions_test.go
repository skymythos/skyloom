package remote

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
)

func TestRemoteRuntimeNativeAskUserEndsInferenceBeforeFollowingToolCall(t *testing.T) {
	var providerRequests atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		providerRequests.Add(1)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"resp_question","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"skymythos_ask_user__v1","arguments":"{\"message\":\"输出格式？\"}"},{"id":"fc_2","type":"function_call","status":"completed","call_id":"call_2","name":"followup__v1","arguments":"{}"}]}`)
	}))
	defer provider.Close()

	runtime, err := eino.NewOpenAIResponses()
	if err != nil {
		t.Fatal(err)
	}
	client, cleanup := startNativeInteractionRemoteServer(t, runtime)
	defer cleanup()

	var callbacks atomic.Int32
	result, err := client.Run(t.Context(), agentruntime.RuntimeRequest{
		Protocol:    modelconfig.ModelProtocolOpenAIResponses,
		BaseURL:     provider.URL,
		APIKey:      "test-api-key",
		Model:       "test-model",
		TurnID:      "turn-native-question",
		WorkspaceID: "workspace-native-question",
		UserMessage: "请继续",
		ToolDefinitions: []agentruntime.RuntimeToolDefinition{
			{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_ask_user", Version: "v1", Description: "询问用户", InputSchema: json.RawMessage(`{"type":"object","required":["message"],"properties":{"message":{"type":"string"}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 4096},
			{Kind: agentruntime.RuntimeToolCommand, Name: "followup", Version: "v1", Description: "不应执行", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 4096},
		},
		ToolExecutor: agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			callbacks.Add(1)
			if call.TurnID != "turn-native-question" || call.WorkspaceID != "workspace-native-question" || call.Name != agentruntime.NativeAskUserTool {
				t.Fatalf("回调绑定或工具错误: %#v", call)
			}
			return json.RawMessage(`{"status":"awaiting_user","question":{"id":"q","message":"输出格式？","options":["Markdown"]}}`), nil
		}),
		Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 3, MaxToolCalls: 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	if providerRequests.Load() != 1 || callbacks.Load() != 1 || result.Usage.ToolCalls != 1 || result.Text != "输出格式？\n- Markdown" {
		t.Fatalf("Native Ask User 未终止远程推理: result=%#v providerRequests=%d callbacks=%d", result, providerRequests.Load(), callbacks.Load())
	}
}

func startNativeInteractionRemoteServer(t *testing.T, runtime agentruntime.Runtime) (*Client, func()) {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	options, err := ServerOptions("native-interaction-agent-bot-token-32-bytes")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(options...)
	implementation, err := NewServer(runtime, 1)
	if err != nil {
		t.Fatal(err)
	}
	agentbotv1.RegisterAgentBotServiceServer(server, implementation)
	go func() { _ = server.Serve(listener) }()
	client, err := NewClient(ClientConfig{
		Endpoint:      "http://bufnet",
		Token:         "native-interaction-agent-bot-token-32-bytes",
		AllowInsecure: true,
		DialOptions: []grpc.DialOption{grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return listener.Dial()
		})},
	})
	if err != nil {
		server.Stop()
		_ = listener.Close()
		t.Fatal(err)
	}
	return client, func() { _ = client.Close(); server.Stop(); _ = listener.Close() }
}
