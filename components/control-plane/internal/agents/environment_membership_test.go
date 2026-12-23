package agentsservice

import (
	"context"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestEnvironmentMembershipChecksOnlyActualEmployeeCapabilities(t *testing.T) {
	for _, scenario := range []struct {
		name         string
		configured   bool
		capabilities []environmentconfig.Capability
		selected     []string
		refused      bool
	}{
		{"explicit empty refuses", true, nil, []string{testSkill}, true},
		{"legacy empty remains compatible", false, nil, []string{testSkill}, false},
		{"other version refuses", true, []environmentconfig.Capability{{Ref: strings.Replace(testSkill, "1.0.0", "2.0.0", 1)}}, []string{testSkill}, true},
		{"different capability refuses", false, []environmentconfig.Capability{{Ref: testMCP}}, []string{testSkill}, true},
		{"only actual selection", true, environment().Capabilities, []string{testSkill}, false},
		{"empty selection enables nothing", true, nil, nil, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			def := capabilityDefinition(scenario.selected...)
			env := environment()
			env.CapabilitiesConfigured, env.Capabilities = scenario.configured, scenario.capabilities
			fake := &fakeEnvironments{environment: env}
			service, _ := environmentService(t, def, fake, &fakeWorker{})
			service.Capabilities = fixtureCatalog(environment().Capabilities)
			_, err := service.Check(t.Context(), principal(iam.WorkspaceMember), def)
			if (refusalCode(err) == CodeEnvironmentForbidden) != scenario.refused || !scenario.refused && err != nil {
				t.Fatalf("Check: %v", err)
			}
			snapshot, _, err := service.admitEnvironments(t.Context(), principal(iam.WorkspaceMember), def)
			if scenario.refused {
				if refusalCode(err) != CodeEnvironmentForbidden {
					t.Fatalf("admission: %v", err)
				}
				return
			}
			if err != nil || len(snapshot.Capabilities) != len(scenario.selected) {
				t.Fatalf("snapshot=%+v, err=%v", snapshot, err)
			}
			for _, request := range fake.previews {
				if len(scenario.selected) == 0 || request.ArtifactKind != environmentconfig.ArtifactSkill {
					t.Fatalf("unused capability previewed: %+v", request)
				}
			}
		})
	}
}

func TestSkillEnvRefPreflightAtCheckAndAdmission(t *testing.T) {
	def := capabilityDefinition(testSkill)
	fake := &fakeEnvironments{environment: environment(), missing: []string{"env.SKILL_NOTES_TOKEN"}}
	service, _ := environmentService(t, def, fake, &fakeWorker{})
	_, err := service.Check(t.Context(), principal(iam.WorkspaceMember), def)
	if refusalCode(err) != CodeEnvironmentValueMissing || !strings.Contains(err.Error(), "SKILL_NOTES_TOKEN") {
		t.Fatal(err)
	}
	if len(fake.previews) != 1 || fake.previews[0].ArtifactKind != environmentconfig.ArtifactSkill || fake.previews[0].ArtifactVersion != "1.0.0" {
		t.Fatal(fake.previews)
	}
	_, _, err = service.admitEnvironments(t.Context(), principal(iam.WorkspaceMember), def)
	if refusalCode(err) != CodeEnvironmentValueMissing {
		t.Fatal(err)
	}
	fake.missing = nil
	if _, err = service.Check(t.Context(), principal(iam.WorkspaceMember), def); err != nil {
		t.Fatal(err)
	}
}

func TestEnvironmentMembershipRejectsMalformedActualReference(t *testing.T) {
	err := checkEnvironmentMembership(environment(), []automation.Node{{ID: "actual", Capabilities: []string{"broken"}}})
	if refusalCode(err) != CodeCapabilityUnresolved {
		t.Fatal(err)
	}
}

type membershipCatalogStub struct {
	known map[string]ResolvedCapability
	err   error
}

func (m membershipCatalogStub) ResolveCapability(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (ResolvedCapability, error) {
	if m.err != nil {
		return ResolvedCapability{}, m.err
	}
	if resolved, ok := m.known[ref.String()]; ok {
		return resolved, nil
	}
	return ResolvedCapability{}, environmentconfig.ErrNotFound
}

type membershipAgentsStub struct {
	capabilities []automation.Capability
}

func (m membershipAgentsStub) Resolve(_ context.Context, _ iam.Principal, _ string, _ automation.AgentReference, _ string) (HubAgent, error) {
	return HubAgent{Instructions: "Fixture Hub Agent", Model: "model-1", RuntimeID: "codex", Capabilities: m.capabilities}, nil
}

func TestEnvironmentMembershipRefusesUnlistedRemotePresetMCP(t *testing.T) {
	remotePresetMCP := "mcp/3a9a5850-45e6-52f8-b2b0-b4fd837f0aa2@1.0.0"
	catalog := &membershipCatalogStub{known: map[string]ResolvedCapability{
		remotePresetMCP: {Name: "context7", Digest: digestB},
		testSkill:       {Name: "notes", Digest: digestC},
	}}
	env := environment()
	env.CapabilitiesConfigured, env.Capabilities = true, nil

	remoteCaps := []automation.Capability{{Kind: "mcp", Ref: remotePresetMCP, SHA256: digestB, Name: "context7"}}
	remoteDef := capabilityDefinition(remotePresetMCP)
	remoteDef.Graph.WorkNodes[0].AgentCapabilities = remoteCaps
	service, _ := environmentService(t, capabilityDefinition(), &fakeEnvironments{environment: env}, &fakeWorker{})
	service.Capabilities = catalog
	service.Agents = membershipAgentsStub{capabilities: remoteCaps}
	if _, err := service.Check(t.Context(), principal(iam.WorkspaceMember), remoteDef); refusalCode(err) != CodeEnvironmentForbidden {
		t.Fatalf("Check did not refuse unlisted remote preset MCP: %v", err)
	}
	if _, _, err := service.admitEnvironments(t.Context(), principal(iam.WorkspaceMember), remoteDef); refusalCode(err) != CodeEnvironmentForbidden {
		t.Fatalf("admitEnvironments did not refuse unlisted remote preset MCP: %v", err)
	}
}
