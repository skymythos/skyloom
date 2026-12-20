package flowplanner_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceeino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	workspaceremote "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/remote"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/state"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
)

func remoteCandidateRuntime(t *testing.T) agentruntime.Runtime {
	t.Helper()
	const token = "candidate-fixture-token-32-bytes-long"
	listener := bufconn.Listen(1 << 20)
	t.Cleanup(func() { _ = listener.Close() })
	serverOptions, err := workspaceremote.ServerOptions(token)
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer(serverOptions...)
	t.Cleanup(grpcServer.Stop)
	einoRuntime, err := workspaceeino.NewOpenAIResponses()
	if err != nil {
		t.Fatal(err)
	}
	implementation, err := workspaceremote.NewServer(einoRuntime, 2)
	if err != nil {
		t.Fatal(err)
	}
	agentbotv1.RegisterAgentBotServiceServer(grpcServer, implementation)
	go func() { _ = grpcServer.Serve(listener) }()
	client, err := workspaceremote.NewClient(workspaceremote.ClientConfig{Endpoint: "http://bufnet", Token: token, AllowInsecure: true, DialOptions: []grpc.DialOption{grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) })}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// candidateWireNode 符合真实工具的输入 schema：模型不能提交 model；CP 冻结所选 profile。
func candidateWireNode(id string, dependencies ...string) map[string]any {
	dependsOn := append([]string{}, dependencies...)
	inputs := []string{}
	if len(dependencies) > 0 {
		inputs = append(inputs, dependencies[0]+".report")
	}
	return map[string]any{
		"id": id, "title": strings.ToUpper(id), "kind": "generated", "template": nil,
		"prompt": "完成节点并保存可验证报告。", "dependsOn": dependsOn, "inputs": inputs,
		"outputs": []string{"report"}, "skills": []string{}, "mcp": []string{}, "promoteChanges": false,
	}
}

func candidateWireCommand(operationID string, revision int, nodes ...map[string]any) string {
	command := map[string]any{"operationId": operationID, "expectedRevision": revision, "upsert": nodes}
	if operationID == "initial" {
		command["metadata"] = map[string]any{"explanation": "诊断并修复重试流程", "confidence": 0.9, "risk": "low"}
	}
	data, _ := json.Marshal(command)
	return string(data)
}

func remoteCandidateService(t *testing.T, providerURL string, store flowplanner.PlanningStore) *flowplanner.Service {
	t.Helper()
	agent, err := flowplanner.NewRuntimeAgent(flowplanner.RuntimeAgentConfig{
		UseCandidateTools: true,
		Runtime:           remoteCandidateRuntime(t),
		Models: flowplanner.PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
			return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: providerURL, APIKey: "fixture-secret", Model: "fixture-model"}, nil
		}),
		ToolSessions: flowplanner.PlanningToolSessionFactoryFunc(func(_ context.Context, principal identity.Principal, workspaceID string) (flowplanner.PlanningToolSession, error) {
			if principal.SubjectID != "owner-one" || workspaceID != "payments" {
				t.Fatalf("asset session identity=%+v workspace=%q", principal, workspaceID)
			}
			return newEmptyCandidateSession(), nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := flowplanner.New(flowplanner.Config{Agent: agent, PlanningStore: store})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func responseText(text string) string {
	message := map[string]any{"id": "msg-analysis", "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": text}}}
	response := map[string]any{"id": "resp-analysis", "object": "response", "status": "completed", "output": []any{message}}
	return formatResponsesStream(
		"response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-analysis", "object": "response", "status": "in_progress", "output": []any{}}},
		"response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "msg-analysis", "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}},
		"response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": "msg-analysis", "output_index": 0, "content_index": 0, "delta": text},
		"response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": message},
		"response.completed", map[string]any{"type": "response.completed", "response": response},
	)
}

func responseTool(step int, name, arguments string) string {
	itemID := fmt.Sprintf("fc-%d", step)
	callID := fmt.Sprintf("call-%d", step)
	respID := fmt.Sprintf("resp-%d", step)
	call := map[string]any{"id": itemID, "type": "function_call", "status": "completed", "call_id": callID, "name": name, "arguments": arguments}
	response := map[string]any{"id": respID, "object": "response", "status": "completed", "output": []any{call}}
	return formatResponsesStream(
		"response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": respID, "object": "response", "status": "in_progress", "output": []any{}}},
		"response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": itemID, "type": "function_call", "status": "in_progress", "call_id": callID, "name": name, "arguments": ""}},
		"response.function_call_arguments.delta", map[string]any{"type": "response.function_call_arguments.delta", "item_id": itemID, "output_index": 0, "delta": arguments},
		"response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": call},
		"response.completed", map[string]any{"type": "response.completed", "response": response},
	)
}

func formatResponsesStream(pairs ...any) string {
	var out strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		event := pairs[i].(string)
		encoded, _ := json.Marshal(pairs[i+1])
		_, _ = fmt.Fprintf(&out, "event: %s\ndata: %s\n\n", event, encoded)
	}
	return out.String()
}

func runRemoteCandidateScenario(t *testing.T, unknown bool) {
	t.Helper()
	registry := planningstore.NewMemory()
	var store flowplanner.PlanningStore = registry
	if unknown {
		store = &finalizationStore{PlanningStore: registry, unknownBeforeCommit: true, loseGet: true}
	}
	var requests atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/responses" || request.Header.Get("Authorization") != "Bearer fixture-secret" {
			http.Error(writer, "unexpected provider request", http.StatusBadRequest)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		step := int(requests.Add(1))
		writer.Header().Set("Content-Type", "text/event-stream")
		switch step {
		case 1:
			if _, hasTools := body["tools"]; hasTools {
				t.Error("analysis exposed tools")
			}
			_, _ = writer.Write([]byte(responseText(`{"objective":"修复重试流程","constraints":[],"deliverables":["patch"],"acceptanceCriteria":["验证原触发条件"],"searchQuery":"retry"}`)))
		case 2:
			assertCandidateProviderTools(t, body)
			_, _ = writer.Write([]byte(responseTool(step, "flow_candidate_apply__v1", candidateWireCommand("initial", 0, candidateWireNode("analyze"), candidateWireNode("execute", "missing")))))
		case 3:
			outcome := providerCandidateOutcome(t, body)
			missingDependency := false
			for _, diagnostic := range outcome.Diagnostics {
				if diagnostic.RuleID == "graph.missing_dependency" && diagnostic.NodeKey == "execute" {
					missingDependency = true
				}
			}
			if outcome.Status != "diagnostic" || outcome.CandidateRevision != 1 || !missingDependency {
				t.Errorf("provider received wrong planning diagnostic: %+v", outcome)
			}
			_, _ = writer.Write([]byte(responseTool(step, "flow_candidate_apply__v1", candidateWireCommand("repair-execute", 1, candidateWireNode("execute", "analyze")))))
		case 4:
			outcome := providerCandidateOutcome(t, body)
			if outcome.Status != "applied" || outcome.CandidateRevision != 2 || len(outcome.Diagnostics) != 0 {
				t.Errorf("provider received wrong repair result: %+v", outcome)
			}
			_, _ = writer.Write([]byte(responseTool(step, "flow_candidate_finalize__v1", `{"operationId":"finalize","expectedRevision":2}`)))
		default:
			t.Errorf("provider received request after finalization: %d", step)
			http.Error(writer, "model called after finalization", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(provider.Close)
	service := remoteCandidateService(t, provider.URL, store)
	ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
	snapshot, err := service.Plan(ctx, input)
	state, stateErr := registry.GetPlanning(ctx, input.WorkspaceID, planningRequestID)
	if stateErr != nil {
		t.Fatal(stateErr)
	}
	if got := requests.Load(); got != 4 {
		t.Fatalf("provider requests=%d, plan err=%v, state=%+v", got, err, state)
	}
	if unknown {
		if !errors.Is(err, planningstate.ErrCommitUnknown) || state.State != "ready" || state.Receipt != nil {
			t.Fatalf("unknown commit: err=%v state=%+v", err, state)
		}
		if _, retryErr := service.Plan(ctx, input); !errors.Is(retryErr, planningstate.ErrFenced) || requests.Load() != 4 {
			t.Fatalf("uncertain request regenerated: err=%v calls=%d", retryErr, requests.Load())
		}
		return
	}
	if err != nil || state.State != "committed" || state.Receipt == nil || len(snapshot.WorkNodes) != 2 || snapshot.WorkNodes[0].ID != "analyze" || snapshot.WorkNodes[1].ID != "execute" || snapshot.WorkNodes[1].DependsOn[0] != "analyze" {
		t.Fatalf("remote plan err=%v state=%+v snapshot=%+v", err, state, snapshot)
	}
	if state.Receipt.SnapshotSHA256 != snapshot.SHA256 || snapshot.Planning == nil || snapshot.Planning.Decision.Mode != "generate" {
		t.Fatalf("receipt/planning mismatch: receipt=%+v snapshot=%+v", state.Receipt, snapshot)
	}
	if _, err := service.Plan(ctx, input); err != nil || requests.Load() != 4 {
		t.Fatalf("committed replay err=%v provider calls=%d", err, requests.Load())
	}
}

func providerCandidateOutcome(t *testing.T, body map[string]any) candidateToolOutcome {
	t.Helper()
	input, ok := body["input"].([]any)
	if !ok {
		t.Fatalf("provider input=%+v", body["input"])
	}
	for i := len(input) - 1; i >= 0; i-- {
		item, ok := input[i].(map[string]any)
		if !ok || item["type"] != "function_call_output" {
			continue
		}
		output, ok := item["output"].([]any)
		if !ok || len(output) != 1 {
			t.Fatalf("provider function output=%+v", item["output"])
		}
		content, ok := output[0].(map[string]any)
		if !ok {
			t.Fatalf("provider function content=%+v", output[0])
		}
		text, ok := content["text"].(string)
		if !ok {
			t.Fatalf("provider function text=%+v", content["text"])
		}
		var outcome candidateToolOutcome
		if err := json.Unmarshal([]byte(text), &outcome); err != nil {
			t.Fatalf("provider function result=%q: %v", text, err)
		}
		return outcome
	}
	t.Fatal("provider request has no candidate tool result")
	return candidateToolOutcome{}
}

func assertCandidateProviderTools(t *testing.T, body map[string]any) {
	t.Helper()
	tools, ok := body["tools"].([]any)
	if !ok || len(tools) != 4 {
		t.Fatalf("provider candidate tools=%+v", body["tools"])
	}
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		if tool["name"] != "flow_candidate_apply__v1" {
			continue
		}
		parameters, _ := tool["parameters"].(map[string]any)
		properties, _ := parameters["properties"].(map[string]any)
		upsert, _ := properties["upsert"].(map[string]any)
		items, _ := upsert["items"].(map[string]any)
		node, _ := items["properties"].(map[string]any)
		if _, model := node["model"]; model {
			t.Fatal("model field leaked into candidate tool schema")
		}
		return
	}
	t.Fatal("candidate apply tool was not projected")
}

func TestRemoteCandidateRepairAndCommitThroughEinoResponses(t *testing.T) {
	runRemoteCandidateScenario(t, false)
}
func TestRemoteCandidateCommitUnknownStaysReadyThroughEinoResponses(t *testing.T) {
	runRemoteCandidateScenario(t, true)
}
