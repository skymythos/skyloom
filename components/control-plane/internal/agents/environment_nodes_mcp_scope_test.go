package agentsservice

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type capturedScopedMCPUse struct {
	useID        string
	allowedTools []string
	policies     map[string]string
	enforce      bool
}

type scopedEnvironmentsRecorder struct {
	*environmentSet
	calls []capturedScopedMCPUse
}

func (r *scopedEnvironmentsRecorder) ResolveRuntime(ctx context.Context, p iam.Principal, workspace, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	var allowed []string
	if selection != nil && len(selection.Artifacts) > 0 && selection.Artifacts[0].AllowedTools != nil {
		allowed = make([]string, len(selection.Artifacts[0].AllowedTools))
		copy(allowed, selection.Artifacts[0].AllowedTools)
	}
	r.calls = append(r.calls, capturedScopedMCPUse{
		useID:        useID,
		allowedTools: allowed,
		policies:     selection.Artifacts[0].MCPToolPolicies,
		enforce:      selection.Artifacts[0].EnforceMCPToolPolicies,
	})
	rendered := `{"mcpServers":{"internal":{"url":"https://` + selection.EnvironmentID + `.example.com/mcp"}}}`
	return artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: selection.Artifacts[0], Content: json.RawMessage(rendered)}}}, nil
}

func TestMaterializeIsolatesSameMCPWithDifferentNodeAllowedTools(t *testing.T) {
	def := twoNodeDefinition("env-a", "env-a")
	base := def.Graph.WorkNodes[0]
	nodeA := base
	nodeA.ID, nodeA.Name, nodeA.Capabilities, nodeA.MCPAllowedTools = "a", "A", []string{testMCP}, map[string][]string{testMCP: {"get_issue"}}
	nodeB := base
	nodeB.ID, nodeB.Name, nodeB.Capabilities, nodeB.MCPAllowedTools = "b", "B", []string{testMCP}, map[string][]string{testMCP: {}}
	nodeC := base
	nodeC.ID, nodeC.Name, nodeC.Capabilities, nodeC.MCPAllowedTools = "c", "C", []string{testMCP}, nil
	nodeD := base
	nodeD.ID, nodeD.Name, nodeD.Capabilities, nodeD.MCPAllowedTools = "d", "D", []string{testMCP}, map[string][]string{testMCP: {"get_issue"}}
	nodeE := nodeA
	nodeE.ID, nodeE.Name = "e", "E"
	nodeE.AgentRef = &automation.AgentReference{EmployeeID: "employee", EmployeeRevision: 1}
	nodeE.MCPToolPolicies = map[string]map[string]string{testMCP: {"get_issue": "ask"}}
	def.Graph.WorkNodes = []automation.Node{nodeA, nodeB, nodeC, nodeD, nodeE}
	recorder := &scopedEnvironmentsRecorder{environmentSet: twoEnvironments()}
	service, _ := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = recorder

	run := automation.Run{
		ID:          "run-scope",
		WorkspaceID: "w",
		CreatedBy:   "member",
		RunAs:       "member",
		Environment: &automation.RunEnvironment{EnvironmentID: "env-a"},
		Environments: map[string]automation.RunEnvironment{
			"env-a": {EnvironmentID: "env-a"},
		},
	}
	rev := automation.Revision{
		Definition: def,
		Capabilities: []automation.Capability{{
			Kind:   automation.CapabilityMCP,
			Ref:    testMCP,
			SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Name:   "internal",
		}},
	}

	nodes, err := service.Materialize(t.Context(), run, rev)
	if err != nil {
		t.Fatalf("Materialize failed: %v", err)
	}
	if len(nodes) != 5 {
		t.Fatalf("expected 5 materialized nodes, got %d", len(nodes))
	}
	if len(recorder.calls) != 4 {
		t.Fatalf("expected 4 ResolveRuntime calls for distinct scopes, got %d (%+v)", len(recorder.calls), recorder.calls)
	}
	if !slices.Equal(recorder.calls[0].allowedTools, []string{"get_issue"}) {
		t.Fatalf("expected call 0 allowedTools=[get_issue], got %#v", recorder.calls[0].allowedTools)
	}
	if recorder.calls[1].allowedTools == nil || len(recorder.calls[1].allowedTools) != 0 {
		t.Fatalf("expected call 1 allowedTools=[] (non-nil empty), got %#v", recorder.calls[1].allowedTools)
	}
	if recorder.calls[2].allowedTools != nil {
		t.Fatalf("expected call 2 allowedTools=nil (unrestricted), got %#v", recorder.calls[2].allowedTools)
	}
	if recorder.calls[0].useID == recorder.calls[1].useID || recorder.calls[1].useID == recorder.calls[2].useID || recorder.calls[0].useID == recorder.calls[2].useID {
		t.Fatalf("expected distinct useID per scope: %+v", recorder.calls)
	}
	wantUnscopedUseID := mcpUseID(run, "env-a", testMCP)
	if recorder.calls[2].useID != wantUnscopedUseID {
		t.Fatalf("expected unrestricted node to keep legacy useID %q, got %q", wantUnscopedUseID, recorder.calls[2].useID)
	}
	if !recorder.calls[0].enforce || !recorder.calls[3].enforce || recorder.calls[0].policies != nil || recorder.calls[3].policies["get_issue"] != "ask" {
		t.Fatalf("employee scope must not reuse unrestricted node lease: %+v", recorder.calls)
	}
	_ = environmentconfig.Environment{}
}
