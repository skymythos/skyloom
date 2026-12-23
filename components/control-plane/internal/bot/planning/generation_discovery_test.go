package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func TestDiscoverGenerationAssetsReturnsCompleteEmptyCatalogs(t *testing.T) {
	session := newGenerationDiscoveryTestSession(func(call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if call.WorkspaceID != "workspace-a" {
			t.Fatalf("workspace = %q", call.WorkspaceID)
		}
		var input map[string]any
		if err := json.Unmarshal(call.Arguments, &input); err != nil {
			t.Fatal(err)
		}
		if input["query"] != "" || input["limit"] != float64(100) {
			t.Fatalf("input = %#v", input)
		}
		return json.RawMessage(`[]`), nil
	})

	discovery, err := discoverGenerationAssets(t.Context(), Request{TaskID: "task-a", WorkspaceID: "workspace-a", Revision: 1}, session)
	if err != nil {
		t.Fatal(err)
	}
	for _, catalog := range []GenerationDiscoveryCatalog{discovery.WorkNodes, discovery.Skills, discovery.MCP} {
		if !catalog.Complete || len(catalog.Candidates) != 0 {
			t.Fatalf("catalog = %#v", catalog)
		}
	}
	if len(session.calls) != 3 {
		t.Fatalf("calls = %v", session.calls)
	}
}

func TestDiscoverGenerationAssetsMarksFullCatalogIncomplete(t *testing.T) {
	full := make([]json.RawMessage, 100)
	for index := range full {
		full[index] = json.RawMessage(`{"reference":{"name":"asset"}}`)
	}
	encoded, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	session := newGenerationDiscoveryTestSession(func(agentruntime.RuntimeToolCall) (json.RawMessage, error) { return encoded, nil })

	discovery, err := discoverGenerationAssets(t.Context(), Request{TaskID: "task-a", WorkspaceID: "workspace-a", Revision: 1}, session)
	if err != nil {
		t.Fatal(err)
	}
	for _, catalog := range []GenerationDiscoveryCatalog{discovery.WorkNodes, discovery.Skills, discovery.MCP} {
		if catalog.Complete || len(catalog.Candidates) != 100 {
			t.Fatalf("catalog = %#v", catalog)
		}
	}
}

func TestDiscoverGenerationAssetsRejectsInvalidOrFailedCatalog(t *testing.T) {
	for name, execute := range map[string]func(agentruntime.RuntimeToolCall) (json.RawMessage, error){
		"null":      func(agentruntime.RuntimeToolCall) (json.RawMessage, error) { return json.RawMessage(`null`), nil },
		"non-array": func(agentruntime.RuntimeToolCall) (json.RawMessage, error) { return json.RawMessage(`{}`), nil },
		"failure": func(agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			return nil, errors.New("catalog unavailable")
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := discoverGenerationAssets(t.Context(), Request{TaskID: "task-a", WorkspaceID: "workspace-a", Revision: 1}, newGenerationDiscoveryTestSession(execute))
			if err == nil {
				t.Fatal("expected discovery failure")
			}
		})
	}
}

func TestDiscoverGenerationAssetsHonorsBudgetAndWorkspaceBinding(t *testing.T) {
	inner := newGenerationDiscoveryTestSession(func(agentruntime.RuntimeToolCall) (json.RawMessage, error) { return json.RawMessage(`[]`), nil })
	budgeted := newPlanningBudgetSession(inner, "workspace-a", 2)
	_, err := discoverGenerationAssets(t.Context(), Request{TaskID: "task-a", WorkspaceID: "workspace-a", Revision: 1}, budgeted)
	if err == nil || len(inner.calls) != 2 || !budgeted.failed() {
		t.Fatalf("budget error = %v calls = %v failed = %v", err, inner.calls, budgeted.failed())
	}

	inner = newGenerationDiscoveryTestSession(func(agentruntime.RuntimeToolCall) (json.RawMessage, error) { return json.RawMessage(`[]`), nil })
	budgeted = newPlanningBudgetSession(inner, "workspace-a", 0)
	_, err = discoverGenerationAssets(t.Context(), Request{TaskID: "task-a", WorkspaceID: "workspace-b", Revision: 1}, budgeted)
	if err == nil || len(inner.calls) != 0 || !budgeted.failed() {
		t.Fatalf("binding error = %v calls = %v failed = %v", err, inner.calls, budgeted.failed())
	}
}

type generationDiscoveryTestSession struct {
	execute func(agentruntime.RuntimeToolCall) (json.RawMessage, error)
	calls   []string
}

func newGenerationDiscoveryTestSession(execute func(agentruntime.RuntimeToolCall) (json.RawMessage, error)) *generationDiscoveryTestSession {
	return &generationDiscoveryTestSession{execute: execute}
}

func (session *generationDiscoveryTestSession) ToolDefinitions() []agentruntime.RuntimeToolDefinition {
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, 6)
	for _, name := range []string{PlanningToolWorkNodeSearch, PlanningToolWorkNodeGet, PlanningToolSkillSearch, PlanningToolSkillGet, PlanningToolMCPSearch, PlanningToolMCPGet} {
		outputSchema := json.RawMessage(`{"type":"object"}`)
		if len(name) > len("_search") && name[len(name)-len("_search"):] == "_search" {
			outputSchema = json.RawMessage(`{"type":"array","items":{"type":"object"}}`)
		}
		definitions = append(definitions, agentruntime.RuntimeToolDefinition{
			Kind: agentruntime.RuntimeToolQuery, Name: name, Version: PlanningToolVersion,
			Description:  "Search authorized planning assets.",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":100}},"additionalProperties":false}`),
			OutputSchema: outputSchema, Timeout: time.Second, MaxOutputBytes: 64 << 10,
		})
	}
	return definitions
}

func (session *generationDiscoveryTestSession) ExecuteRuntimeTool(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	session.calls = append(session.calls, call.Name)
	return session.execute(call)
}

func (*generationDiscoveryTestSession) QueriedAssets() []PlanningAssetReference { return nil }

func TestGenerationSessionClosesOnlyCompleteCatalogSearches(t *testing.T) {
	inner := newPlanningBudgetSession(newGenerationDiscoveryTestSession(func(agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`[]`), nil
	}), "workspace-a", 0)
	discovery := GenerationDiscovery{
		WorkNodes: GenerationDiscoveryCatalog{Candidates: []json.RawMessage{json.RawMessage(`{}`)}, Complete: true},
		Skills:    GenerationDiscoveryCatalog{Candidates: []json.RawMessage{}, Complete: true},
		MCP:       GenerationDiscoveryCatalog{Complete: false},
	}
	session := newGenerationSession(inner, discovery)
	names := make(map[string]bool)
	for _, definition := range session.ToolDefinitions() {
		names[definition.Name] = true
	}
	for _, name := range []string{PlanningToolWorkNodeGet, PlanningToolMCPSearch, PlanningToolMCPGet} {
		if !names[name] {
			t.Fatalf("missing allowed tool %q: %v", name, names)
		}
	}
	for _, name := range []string{PlanningToolWorkNodeSearch, PlanningToolSkillSearch, PlanningToolSkillGet} {
		if names[name] {
			t.Fatalf("unexpected complete-catalog tool %q: %v", name, names)
		}
	}
	if _, err := session.ExecuteRuntimeTool(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: "workspace-a", Name: PlanningToolSkillSearch + "__" + PlanningToolVersion}); err == nil {
		t.Fatal("complete empty Skill catalog exposed search")
	}
}
