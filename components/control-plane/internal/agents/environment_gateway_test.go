package agentsservice

import (
	"context"
	"encoding/json"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type gatewayEnvironments struct {
	fakeEnvironments
	workspace string
	useID     string
	selection *artifactruntime.Selection
	empty     bool
}

func (f *gatewayEnvironments) ResolveRuntime(_ context.Context, p iam.Principal, workspace, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	f.workspace, f.useID, f.selection = workspace, useID, selection
	if f.empty {
		return artifactruntime.Payload{}, nil
	}
	return artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{
		Binding: selection.Artifacts[0], MCPGateway: true,
		Content: json.RawMessage(`{"mcpServers":{"context7":{"url":"https://gateway.example/mcp/connection","headers":{"Authorization":"Bearer short-lease"}}}}`),
	}}}, nil
}

func TestEnvironmentMCPRejectsMissingRuntimeConfiguration(t *testing.T) {
	service := &Service{Environments: &gatewayEnvironments{empty: true}}
	_, err := service.renderMCP(t.Context(), iam.Principal{SubjectID: "member"}, automation.Run{ID: "run", WorkspaceID: "w"}, "env-a", automation.EnvironmentCapability{Ref: testMCP})
	if err == nil {
		t.Fatal("empty runtime payload accepted")
	}
}

func TestEnvironmentMCPUsesPreparedRuntime(t *testing.T) {
	environments := &gatewayEnvironments{fakeEnvironments: fakeEnvironments{rendered: json.RawMessage(`{"mcpServers":{"context7":{"url":"https://mcp.context7.com/mcp"}}}`)}}
	service := &Service{Environments: environments}
	run := automation.Run{ID: "run", WorkspaceID: "w"}
	capability := automation.EnvironmentCapability{Kind: "mcp", Name: "context7", Ref: testMCP, WorkspaceID: "w"}
	endpoint, err := service.renderMCP(t.Context(), iam.Principal{SubjectID: "member"}, run, "env-a", capability)
	if err != nil {
		t.Fatal(err)
	}
	if endpoint.URL != "https://gateway.example/mcp/connection" || len(endpoint.Headers) != 1 || endpoint.Headers[0].Value != "Bearer short-lease" {
		t.Fatalf("Agent bypassed Gateway: %+v", endpoint)
	}
	if environments.workspace != "w" || environments.useID != mcpUseID(run, "env-a", testMCP) || environments.selection.EnvironmentID != "env-a" || len(environments.selection.Artifacts) != 1 || environments.selection.Artifacts[0].Version != "0.4.1" {
		t.Fatalf("wrong runtime selection: %+v", environments)
	}
}
