package agentshttp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAuthoredNodesRejectInlineExecutionAndAcceptEmployeeReferences(t *testing.T) {
	for _, field := range []string{`"employee":{"id":"e"}`, `"inline":{}`, `"prompt":"override"`, `"rolePrompt":"override"`, `"agentRuntime":"cli"`, `"skills":[]`, `"mcps":[]`, `"inheritEnvironmentCapabilities":true`, `"agentCapabilities":[]`} {
		var input definitionInput
		raw := `{"id":"d","workspaceId":"w","name":"Flow","workGraph":{"workNodes":[{"id":"a","task":"Task",` + field + `}]}}`
		if err := json.Unmarshal([]byte(raw), &input); err == nil {
			t.Fatal("accepted", field)
		}
	}
	var direct definitionInput
	directRaw := `{"id":"d","workspaceId":"w","name":"Flow","workGraph":{"workNodes":[{"id":"a","task":"Task","model":"g::m","capabilities":["skill/s1@1.0.0","mcp/m1@1.0.0"],"mcpAllowedTools":{"mcp/m1@1.0.0":["list_issues"]},"runtimeOverride":"claude"}]}}`
	if err := json.Unmarshal([]byte(directRaw), &direct); err != nil {
		t.Fatal("direct node rejected:", err)
	}
	if node := direct.Graph.WorkNodes[0]; node.Model != "g::m" || len(node.Capabilities) != 2 || node.RuntimeOverride != "claude" || len(node.MCPAllowedTools["mcp/m1@1.0.0"]) != 1 || node.MCPAllowedTools["mcp/m1@1.0.0"][0] != "list_issues" {
		t.Fatalf("direct fields lost: %+v", node)
	}
	for _, mixed := range []string{
		`{"id":"d","workspaceId":"w","name":"Flow","workGraph":{"workNodes":[{"id":"a","agentRef":{"employeeId":"employee","employeeRevision":3},"task":"Task","model":"g::m"}]}}`,
		`{"id":"d","workspaceId":"w","name":"Flow","workGraph":{"workNodes":[{"id":"a","agentRef":{"employeeId":"employee","employeeRevision":3},"task":"Task","capabilities":["skill/s1@1.0.0"]}]}}`,
		`{"id":"d","workspaceId":"w","name":"Flow","workGraph":{"workNodes":[{"id":"a","agentRef":{"employeeId":"employee","employeeRevision":3},"task":"Task","mcpAllowedTools":{"mcp/m1@1.0.0":["list_issues"]}}]}}`,
	} {
		var mixedInput definitionInput
		if err := json.Unmarshal([]byte(mixed), &mixedInput); err == nil {
			t.Fatal("mixed employee and direct config accepted:", mixed)
		}
	}
	var input definitionInput
	raw := `{"id":"d","workspaceId":"w","name":"Flow","workGraph":{"workNodes":[{"id":"a","agentRef":{"assetId":"asset","releaseId":"release","version":"1.0.0","digest":"digest"},"task":"Task"}]}}`
	if err := json.Unmarshal([]byte(raw), &input); err != nil || input.Graph.WorkNodes[0].AgentRef.AssetID != "asset" {
		t.Fatal(input, err)
	}
	if err := json.Unmarshal([]byte(strings.Replace(raw, `"digest":"digest"`, `"digest":"digest","unknownReferenceField":"e"`, 1)), &input); err == nil {
		t.Fatal("unknown reference fields accepted")
	}
	raw = `{"id":"d","workspaceId":"w","name":"Flow","workGraph":{"workNodes":[{"id":"a","agentRef":{"employeeId":"employee","employeeRevision":3},"task":"Task"}]}}`
	if err := json.Unmarshal([]byte(raw), &input); err != nil || input.Graph.WorkNodes[0].AgentRef.EmployeeID != "employee" || input.Graph.WorkNodes[0].AgentRef.EmployeeRevision != 3 {
		t.Fatal("Employee reference lost", input, err)
	}
	if err := json.Unmarshal([]byte(strings.Replace(raw, `"employeeRevision":3`, `"employeeRevision":3,"unknownReferenceField":true`, 1)), &input); err == nil {
		t.Fatal("unknown Employee reference field accepted")
	}

}

func TestAuthoredNodesPreserveExplicitCLISelection(t *testing.T) {
	var input definitionInput
	raw := `{"id":"d","workspaceId":"w","name":"Flow","workGraph":{"workNodes":[{"id":"a","task":"Read","larkConnectionId":"selected"}]}}`
	if err := json.Unmarshal([]byte(raw), &input); err != nil || input.Graph.WorkNodes[0].LarkConnectionID != "selected" {
		t.Fatal("CLI selection lost at HTTP boundary", err)
	}
}

func TestProgressNotificationOptionPreservesAuthoredNode(t *testing.T) {
	var input definitionInput
	raw := `{"id":"d","workspaceId":"w","name":"Flow","notifyOnProgressOnly":true,"workGraph":{"workNodes":[{"id":"a","task":"Read","outputs":[]}]}}`
	if err := json.Unmarshal([]byte(raw), &input); err != nil || !input.NotifyOnProgressOnly || input.Graph.WorkNodes[0].Task != "Read" || len(input.Graph.WorkNodes[0].Outputs) != 0 {
		t.Fatal("flow notification option was dropped or changed authoring", input, err)
	}
	if err := json.Unmarshal([]byte(strings.Replace(raw, `"notifyOnProgressOnly":true`, `"notifyOnProgressOnly":"true"`, 1)), &input); err == nil {
		t.Fatal("non-boolean notification option accepted")
	}
}

func TestManagedAuthorRejectsLegacyFieldsEvenWhenEmpty(t *testing.T) {
	target := "/api/v1/cowork/definition-save"
	for _, field := range []string{
		`"model":""`, `"agentRef":null`, `"capabilities":[]`, `"mcpAllowedTools":{}`,
		`"rolePrompt":null`, `"executionDigest":""`, `"ManagedProtocol":"forged"`,
	} {
		body := `{"workspaceId":"w","expectedRevision":0,"definition":{"workspaceId":"w","authoringVersion":2,"workGraph":{"workNodes":[{"id":"review","managedAgentRef":{"agentId":"a","version":1},` + field + `}]}}}`
		result := serveRead(Handler{}, "POST", target, body, workspaceMember())
		if result.Code != 400 || !strings.Contains(result.Body.String(), "cowork.managed_agent_inline_fields") ||
			!strings.Contains(result.Body.String(), `"nodeId":"review"`) {
			t.Fatalf("field=%s status=%d body=%s", field, result.Code, result.Body.String())
		}
	}
}
