package agentsservice

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

const fixedMCPHeader = "env.FIXED {{env.MARK}}"

func typedMaterializationService(t *testing.T) (*Service, *environmentconfig.Service, automation.Revision) {
	t.Helper()
	cipher, err := gateway.NewAESKeyProvider("test", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	repository := sandboxprofiletest.NewMemoryRepository()
	environments, err := environmentconfig.New(repository, cipher, namespaceAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	environments.SetMCPAssetPolicyReader(enabledMCPAssetPolicies{})
	p := principal(iam.WorkspaceMember)
	ref, _ := automation.ParseCapabilityRef(testMCP)
	content := json.RawMessage(`{"mcpServers":{"tickets":{"url":"https://mcp.example.test/mcp","parameterBindings":{"headers":{"X-Fixed":{"kind":"literal","value":"env.FIXED {{env.MARK}}"},"X-Selected":{"kind":"envRef","key":"MARK"}}}}}}`)
	_, err = environments.SaveTemplate(t.Context(), p, environmentconfig.SaveTemplateRequest{ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: ref.AssetID, ArtifactVersion: ref.Version, Content: content})
	if err != nil {
		t.Fatal(err)
	}
	_, err = environments.Publish(t.Context(), p, environmentconfig.PublishRequest{ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: ref.AssetID, ArtifactVersion: ref.Version, Version: ref.Version, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"env-a", "env-b", "env-empty"} {
		// 用稳定 ID 灌入环境行；值写入、模板发布和运行解析均经过真实服务。
		_, err = repository.SaveEnvironment(t.Context(), environmentconfig.Environment{ID: id, Name: id, WorkspaceID: "w", Revision: 1}, 0)
		if err != nil {
			t.Fatal(err)
		}
	}
	service, store := environmentService(t, twoNodeDefinition("env-a", "env-b"), nil, &fakeWorker{})
	service.Environments = environments
	return service, environments, store.revision
}

type enabledMCPAssetPolicies struct{}

func (enabledMCPAssetPolicies) EffectiveMCPAssetPolicy(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
	return assetlibrary.MCPAssetPolicy{Enabled: true}, nil
}

func saveMaterializationValue(t *testing.T, environments *environmentconfig.Service, environment, key, value string) {
	t.Helper()
	_, err := environments.SaveVariable(t.Context(), principal(iam.WorkspaceMember), environmentconfig.SaveVariableRequest{
		EnvironmentID: environment, Key: key, Binding: binding.Value{Kind: "literal", Value: &value}, Secret: true,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAutomationTypedMCPMaterializationPreservesActualValuesInEachEnvironment(t *testing.T) {
	service, environments, revision := typedMaterializationService(t)
	want := map[string]string{"env-a": "env.OTHER {{env.SECRET}}", "env-b": "beta {{artifact.OTHER}}"}
	for id, value := range want {
		saveMaterializationValue(t, environments, id, "MARK", value)
		saveMaterializationValue(t, environments, id, "FIXED", "must-not-override-"+id)
	}
	selected, snapshots, err := service.admitEnvironments(t.Context(), principal(iam.WorkspaceMember), revision.Definition)
	if err != nil {
		t.Fatal(err)
	}
	run := automation.Run{ID: "typed-values", WorkspaceID: "w", RunAs: "member", Environment: selected, Environments: snapshots}
	nodes, err := service.Materialize(t.Context(), run, revision)
	if err != nil {
		t.Fatal(err)
	}
	for nodeID, environmentID := range map[string]string{"a": "env-a", "b": "env-b"} {
		node := nodeByID(t, nodes, nodeID)
		if node.Values["MARK_X"] != want[environmentID] || len(node.MCPEndpoints) != 1 {
			t.Fatalf("node %s lost its selected environment value", nodeID)
		}
		headers := map[string]string{}
		for _, header := range node.MCPEndpoints[0].Headers {
			headers[header.Name] = header.Value
		}
		if headers["X-Fixed"] != fixedMCPHeader || headers["X-Selected"] != want[environmentID] {
			t.Fatalf("node %s reinterpreted or overrode resolved headers", nodeID)
		}
	}
}

func TestAutomationTypedMCPReferencesResolveWithoutStepEnvironmentMappings(t *testing.T) {
	service, environments, revision := typedMaterializationService(t)
	want := map[string]string{"env-a": "alpha", "env-b": "beta"}
	for id, value := range want {
		saveMaterializationValue(t, environments, id, "MARK", value)
	}
	for i := range revision.Definition.Graph.WorkNodes {
		revision.Definition.Graph.WorkNodes[i].Environment = nil
	}
	selected, snapshots, err := service.admitEnvironments(t.Context(), principal(iam.WorkspaceMember), revision.Definition)
	if err != nil {
		t.Fatal(err)
	}
	run := automation.Run{ID: "mcp-without-mappings", WorkspaceID: "w", RunAs: "member", Environment: selected, Environments: snapshots}
	nodes, err := service.Materialize(t.Context(), run, revision)
	if err != nil {
		t.Fatal(err)
	}
	for nodeID, environmentID := range map[string]string{"a": "env-a", "b": "env-b"} {
		node := nodeByID(t, nodes, nodeID)
		if _, exists := node.Values["MARK_X"]; exists {
			t.Fatalf("node %s unexpectedly injected an undeclared process variable", nodeID)
		}
		if len(node.MCPEndpoints) != 1 {
			t.Fatalf("node %s did not materialize its MCP without step mappings", nodeID)
		}
		headers := map[string]string{}
		for _, header := range node.MCPEndpoints[0].Headers {
			headers[header.Name] = header.Value
		}
		if headers["X-Fixed"] != fixedMCPHeader || headers["X-Selected"] != want[environmentID] {
			t.Fatalf("node %s did not resolve MCP values from its selected environment", nodeID)
		}
	}
}

func TestAutomationTypedMCPMissingReferenceDoesNotUseOtherEnvironments(t *testing.T) {
	service, environments, revision := typedMaterializationService(t)
	saveMaterializationValue(t, environments, "env-a", "MARK", "available-elsewhere")
	personal, err := environments.PersonalEnvironment(t.Context(), principal(iam.WorkspaceMember))
	if err != nil {
		t.Fatal(err)
	}
	saveMaterializationValue(t, environments, personal.ID, "MARK", "must-not-use-personal-value")
	def := revision.Definition
	def.EnvironmentID = "env-empty"
	def.Graph.WorkNodes = def.Graph.WorkNodes[:1]
	def.Graph.WorkNodes[0].EnvironmentID = "env-empty"
	def.Graph.WorkNodes[0].Environment = nil
	if _, _, err := service.admitEnvironments(t.Context(), principal(iam.WorkspaceMember), def); refusalCode(err) != CodeEnvironmentMCPValues {
		t.Fatalf("missing selected value did not refuse admission: %v", err)
	}
	run := automation.Run{ID: "missing-value", WorkspaceID: "w", RunAs: "member", Environments: map[string]automation.RunEnvironment{"env-empty": {EnvironmentID: "env-empty", Revision: 1}}}
	revision.Definition = def
	if _, err := service.Materialize(t.Context(), run, revision); refusalCode(err) != CodeEnvironmentMCPValues {
		t.Fatalf("missing selected value did not refuse dispatch: %v", err)
	}
}

func TestRenderedMCPHeaderValidatesTransportWithoutReinterpretingValues(t *testing.T) {
	for _, scenario := range []struct {
		name, value string
		valid       bool
	}{
		{"X-Key", "env.VALUE {{env.VALUE}}", true},
		{" ", "value", false},
		{"X-Key", "bad\rvalue", false},
		{"X-Key", "bad\nvalue", false},
		{"X-Key", "bad\x00value", false},
	} {
		content, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"tickets": map[string]any{
			"url": "https://mcp.example.test/mcp", "headers": map[string]string{scenario.name: scenario.value},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		_, valid := renderedMCPEndpoint(mcpendpoint.Policy{}, automation.EnvironmentCapability{Name: "tickets"}, content)
		if valid != scenario.valid {
			t.Fatalf("header transport validation changed for %q", scenario.name)
		}
	}
}
