package planningasset

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	eino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

type sessionDiscovery struct {
	reference Reference
}

func (discovery sessionDiscovery) Search(_ context.Context, _ identity.Principal, request SearchRequest) ([]Summary, error) {
	reference := discovery.reference
	reference.Kind = request.Kind
	return []Summary{{Reference: reference, Title: reference.Name}}, nil
}

func (discovery sessionDiscovery) Get(_ context.Context, _ identity.Principal, request GetRequest) (Detail, error) {
	return Detail{Summary: Summary{Reference: request.Reference, Title: request.Reference.Name}, KindLabel: "WorkNode", Content: json.RawMessage(`{}`)}, nil
}

func TestRuntimeSessionExposesEightReadOnlyToolsAndRecordsExactResults(t *testing.T) {
	reference := Reference{Name: "review", Version: "1.2.3", Digest: digest("a")}
	factory, err := NewRuntimeSessionFactory(sessionDiscovery{reference: reference})
	if err != nil {
		t.Fatal(err)
	}
	session, err := factory.NewPlanningToolSession(t.Context(), member("engineering"), "engineering")
	if err != nil {
		t.Fatal(err)
	}
	definitions := session.ToolDefinitions()
	if len(definitions) != 8 {
		t.Fatalf("ToolDefinitions() = %d, want 8", len(definitions))
	}
	for _, definition := range definitions {
		if definition.Kind != agentruntime.RuntimeToolQuery {
			t.Fatalf("tool %q kind = %q", definition.Name, definition.Kind)
		}
	}
	_, err = session.ExecuteRuntimeTool(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: "engineering", Name: flowplanner.PlanningToolSkillSearch + "__" + flowplanner.PlanningToolVersion, Arguments: json.RawMessage(`{"query":"review","workspaceId":"engineering"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	assets := session.QueriedAssets()
	if len(assets) != 1 || assets[0].Kind != flowplanner.PlanningAssetSkill || assets[0].Name != reference.Name || assets[0].Version != reference.Version || assets[0].Digest != reference.Digest {
		t.Fatalf("QueriedAssets() = %#v", assets)
	}
}

func TestRuntimeSessionCannotSwitchWorkspaceOrToolKind(t *testing.T) {
	factory, err := NewRuntimeSessionFactory(sessionDiscovery{reference: Reference{Name: "review", Version: "1.2.3", Digest: digest("b")}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := factory.NewPlanningToolSession(t.Context(), member("engineering"), "engineering")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []agentruntime.RuntimeToolCall{
		{WorkspaceID: "other", Name: flowplanner.PlanningToolSkillSearch + "__" + flowplanner.PlanningToolVersion, Arguments: json.RawMessage(`{}`)},
		{WorkspaceID: "engineering", Name: flowplanner.PlanningToolSkillSearch + "__" + flowplanner.PlanningToolVersion, Arguments: json.RawMessage(`{"workspaceId":"other"}`)},
		{WorkspaceID: "engineering", Name: "stage_search__v1", Arguments: json.RawMessage(`{}`)},
	} {
		if _, callErr := session.ExecuteRuntimeTool(t.Context(), call); !errors.Is(callErr, ErrInvalidToolCall) {
			t.Fatalf("ExecuteRuntimeTool(%#v) error = %v", call, callErr)
		}
	}
}

func TestRuntimeSessionSearchConsumesControlPlaneWorkspaceBindingThroughMCP(t *testing.T) {
	modelCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		modelCalls++
		if modelCalls == 1 {
			_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"flow_search__v1","arguments":"{\"query\":\"review\"}"}]}`)
			return
		}
		_, _ = io.WriteString(writer, `{"id":"resp_final","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"planned"}]}]}`)
	}))
	defer server.Close()

	reference := Reference{Name: "review", Version: "1.2.3", Digest: digest("c")}
	factory, err := NewRuntimeSessionFactory(sessionDiscovery{reference: reference})
	if err != nil {
		t.Fatal(err)
	}
	planningSession, err := factory.NewPlanningToolSession(t.Context(), member("engineering"), "engineering")
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := eino.NewOpenAIResponses()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
		Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "secret", Model: "planner-model",
		TurnID: "planning:task-1:r1", WorkspaceID: "engineering", UserMessage: "plan",
		ToolDefinitions: planningSession.ToolDefinitions(), ToolExecutor: planningSession,
		Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 2, MaxToolCalls: 1},
	})
	if err != nil || result.Text != "planned" || result.Usage.ToolCalls != 1 || modelCalls != 2 {
		t.Fatalf("Run() = %#v, %v; model calls = %d", result, err, modelCalls)
	}
	assets := planningSession.QueriedAssets()
	if len(assets) != 1 || assets[0].Kind != flowplanner.PlanningAssetFlow || assets[0].Name != reference.Name {
		t.Fatalf("QueriedAssets() = %#v", assets)
	}
}
