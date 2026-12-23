package agentsservice

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const namespaceOtherMCP = "mcp/00000000-0000-4000-8000-000000000099@1.0.0"

type namespaceEnvironmentFixture struct {
	*fakeEnvironments
	validator *environmentconfig.Service
}

func (f namespaceEnvironmentFixture) ValidateMCPNamespace(ctx context.Context, p iam.Principal, workspace string, refs []automation.CapabilityRef) error {
	return f.validator.ValidateMCPNamespace(ctx, p, workspace, refs)
}

type namespaceTemplateSource struct{}

func (namespaceTemplateSource) GetMCPTemplate(_ context.Context, _ iam.Principal, ref environmentconfig.ArtifactRef) (environmentconfig.Template, error) {
	name := "weather"
	if strings.Contains(namespaceOtherMCP, ref.ID) {
		name = "weather-api"
	}
	return environmentconfig.Template{Artifact: ref, Content: json.RawMessage(`{"mcpServers":{"` + name + `":{"url":"https://mcp.example.test","auth":{"type":"query"},"parameterBindings":{"query":{"key":{"kind":"envRef","key":"WEATHER_API_KEY"}}}}}}`)}, nil
}
func (s namespaceTemplateSource) GetMCPRelease(ctx context.Context, p iam.Principal, ref environmentconfig.ArtifactRef, version string) (environmentconfig.Release, error) {
	template, err := s.GetMCPTemplate(ctx, p, ref)
	return environmentconfig.Release{Artifact: ref, Version: version, Content: template.Content}, err
}
func (s namespaceTemplateSource) ListMCPReleases(ctx context.Context, p iam.Principal, ref environmentconfig.ArtifactRef) ([]environmentconfig.Release, error) {
	release, err := s.GetMCPRelease(ctx, p, ref, ref.Version)
	return []environmentconfig.Release{release}, err
}

type namespaceAuthorizer struct{}

func (namespaceAuthorizer) AuthorizeArtifact(context.Context, iam.Principal, environmentconfig.ArtifactRef, environmentconfig.Action) error {
	return nil
}

func namespaceService(t *testing.T, refs ...string) (*Service, automation.Definition) {
	t.Helper()
	def := capabilityDefinition(refs...)
	env := environment()
	env.Capabilities = append(env.Capabilities, environmentconfig.Capability{Kind: "mcp", Name: "weather-api", Ref: namespaceOtherMCP, Digest: digestA})
	fake := &fakeEnvironments{environment: env, values: map[string]string{"WEATHER_API_KEY": "already-configured"}}
	service, store := environmentService(t, capabilityDefinition(testMCP), fake, &fakeWorker{})
	store.definition = def
	cipher, err := gateway.NewAESKeyProvider("test", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	validator, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher, namespaceAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	if err = validator.SetMCPTemplateSource(namespaceTemplateSource{}); err != nil {
		t.Fatal(err)
	}
	service.Environments = namespaceEnvironmentFixture{fakeEnvironments: fake, validator: validator}
	return service, def
}

func TestAutomationMCPNamespaceCollisionRefusesSavePublishAndAdmissionEvenWithValues(t *testing.T) {
	service, def := namespaceService(t, testMCP, namespaceOtherMCP)
	p := principal(iam.WorkspaceMember)
	for name, check := range map[string]func() error{
		"check":        func() error { _, err := service.Check(t.Context(), p, def); return err },
		"save current": func() error { _, err := service.SaveCurrentFlow(t.Context(), p, def, 1); return err },
		"publish":      func() error { _, err := service.Publish(t.Context(), p, "w", def.ID, 1); return err },
		"admission":    func() error { _, _, err := service.admitEnvironments(t.Context(), p, def); return err },
	} {
		t.Run(name, func(t *testing.T) {
			err := check()
			if refusalCode(err) != CodeEnvironmentMCPNamespace || !strings.Contains(err.Error(), "WEATHER_API_KEY") {
				t.Fatal(err)
			}
		})
	}
}

func TestAutomationMCPNamespaceOnlyChecksActualMCPSelections(t *testing.T) {
	for name, refs := range map[string][]string{"one MCP": {testMCP}, "MCP and Skill": {testMCP, testSkill}} {
		t.Run(name, func(t *testing.T) {
			service, def := namespaceService(t, refs...)
			if _, err := service.Check(t.Context(), principal(iam.WorkspaceMember), def); err != nil {
				t.Fatal(err)
			}
			snapshot, _, err := service.admitEnvironments(t.Context(), principal(iam.WorkspaceMember), def)
			if err != nil || len(snapshot.Capabilities) != len(refs) {
				t.Fatalf("snapshot=%+v err=%v", snapshot, err)
			}
		})
	}
}

func TestAutomationMCPNamespaceAggregatesDifferentNodesOnTheSameEnvironment(t *testing.T) {
	service, def := namespaceService(t, testMCP)
	other := def.Graph.WorkNodes[0]
	other.ID, other.Capabilities = "other", []string{namespaceOtherMCP}
	def.Graph.WorkNodes = append(def.Graph.WorkNodes, other)
	def = fixtureHubDefinition(def)
	if _, err := service.Check(t.Context(), principal(iam.WorkspaceMember), def); refusalCode(err) != CodeEnvironmentMCPNamespace {
		t.Fatal(err)
	}
}

type failingNamespaceEnvironment struct {
	*fakeEnvironments
	err error
}

func (f failingNamespaceEnvironment) ValidateMCPNamespace(context.Context, iam.Principal, string, []automation.CapabilityRef) error {
	return f.err
}

func TestAutomationNamespaceDependencyFailuresRemainDistinctFromKeyConflicts(t *testing.T) {
	for _, scenario := range []struct {
		cause error
		code  string
	}{
		{environmentconfig.ErrForbidden, CodeEnvironmentForbidden},
		{environmentconfig.ErrNotFound, CodeEnvironmentNotFound},
	} {
		service := Service{Environments: failingNamespaceEnvironment{fakeEnvironments: &fakeEnvironments{}, err: scenario.cause}}
		err := service.checkEnvironmentNamespaces(t.Context(), principal(iam.WorkspaceMember), "w", "env-a", []automation.Node{{ID: "node", Capabilities: []string{testMCP}}})
		if refusalCode(err) != scenario.code {
			t.Fatal(err)
		}
	}
}

func TestAutomationNamespaceSelectionExcludesUnusedCLIsAndDeduplicatesReferences(t *testing.T) {
	selected, err := selectedEnvironmentCapabilities([]automation.Node{{ID: "first", Capabilities: []string{testMCP, testCLI}}, {ID: "second", Capabilities: []string{testMCP, testSkill}}})
	if err != nil || len(selected) != 2 || selected[0].String() != testMCP || selected[1].String() != testSkill {
		t.Fatal(selected, err)
	}
	if _, err = selectedEnvironmentCapabilities([]automation.Node{{ID: "invalid", Capabilities: []string{"broken"}}}); refusalCode(err) != CodeCapabilityUnresolved {
		t.Fatal(err)
	}
}
