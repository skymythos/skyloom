package agentsservice

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type directAgentsStub struct {
	fixtureHubAgents
	defaultModel string
	runtimeID    string
	err          error
}

func (d directAgentsStub) ResolveDirect(_ context.Context, _ string, modelRef, runtimeOverride string) (string, string, error) {
	if d.err != nil {
		return "", "", d.err
	}
	model := modelRef
	if model == "" {
		model = d.defaultModel
	}
	runtime := runtimeOverride
	if runtime == "" {
		runtime = d.runtimeID
	}
	return model, runtime, nil
}

func TestDirectNodeSupportsDefaultModelCapabilitiesAndMixedDAG(t *testing.T) {
	env := environment()
	fakeEnv := &fakeEnvironments{environment: env}
	def := automation.Definition{
		ID:             "direct-and-mixed",
		WorkspaceID:    "w",
		Name:           "Mixed Flow",
		ExecutionClass: "job",
		Activation:     "manual",
		EnvironmentID:  env.ID,
		Graph: automation.Graph{
			WorkNodes: []automation.Node{
				{
					ID:           "collect",
					Name:         "拉取告警",
					Task:         "查询过去 24 小时告警",
					Capabilities: []string{testSkill, testMCP},
					Outputs:      []automation.Field{{Name: "result", Type: "string", Required: true}},
					Timeout:      "5m",
					Retries:      "0",
				},
				{
					ID:       "analyze",
					Name:     "专家分析",
					AgentRef: func() *automation.AgentReference { ref := fixtureEmployeeReference(); return &ref }(),
					Task:     "分析 {{{input.collect_result}}}",
					Inputs:   []automation.Field{{Name: "collect_result", Type: "string", Required: true, Source: "worknode:collect:result"}},
					Outputs:  []automation.Field{{Name: "result", Type: "string", Required: true}},
					Timeout:  "5m",
					Retries:  "0",
				},
			},
			Edges: []automation.Edge{{Source: "collect", Target: "analyze"}},
		},
	}

	baseDef := definition()
	baseDef.Revision = 1
	service, store := environmentService(t, baseDef, fakeEnv, &fakeWorker{})
	store.definition = automation.Definition{}
	store.revision = automation.Revision{}
	service.Agents = directAgentsStub{defaultModel: "gateway::model", runtimeID: "codex"}
	service.Capabilities = fixtureCatalog(env.Capabilities)
	service.Credentials = newFakeCredentials()

	saved, err := service.Save(t.Context(), principal(iam.WorkspaceMember), def, 0)
	if err != nil {
		t.Fatalf("save direct+mixed flow: %v", err)
	}
	if len(saved.Graph.WorkNodes[0].Capabilities) != 2 || saved.Graph.WorkNodes[0].Prompt != "" {
		t.Fatalf("save direct node state mismatch: %+v", saved.Graph.WorkNodes[0])
	}

	revision, err := service.Publish(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, saved.Revision)
	if err != nil {
		t.Fatalf("publish direct+mixed flow: %v", err)
	}
	directFrozen := revision.Definition.Graph.WorkNodes[0]
	if directFrozen.ID != "collect" {
		directFrozen = revision.Definition.Graph.WorkNodes[1]
	}
	if directFrozen.RolePrompt != "" || directFrozen.Prompt != "查询过去 24 小时告警" || directFrozen.Model != "gateway::model" || directFrozen.RuntimeID != "codex" || len(directFrozen.AgentCapabilities) != 2 {
		t.Fatalf("frozen direct node mismatch: %+v", directFrozen)
	}
	if store.revision.Digest == "" || automation.Verify(revision) != nil {
		t.Fatalf("frozen revision verify failed: %+v", revision)
	}

	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, revision.Definition.Revision, nil, "direct-run-1", nil)
	if err != nil {
		t.Fatalf("invoke direct+mixed flow: %v", err)
	}
	if run.Environment == nil || len(run.Environment.Capabilities) != 2 {
		t.Fatalf("admitted environment missing direct capabilities: %+v", run.Environment)
	}
	if len(run.Models) != 1 || run.Models[0].Ref != "gateway::model" {
		t.Fatalf("admitted models mismatch: %+v", run.Models)
	}
}

func TestDirectNodeStripsAuthorOverridesOnEmployeeAndBlocksDisallowedEnvironmentCapabilities(t *testing.T) {
	service, _, _, _ := credentialFixture(t)
	service.Agents = directAgentsStub{defaultModel: "gateway::model", runtimeID: "codex"}

	mixed := definition()
	mixed.Graph.WorkNodes[0].Model = "attacker::model"
	mixed.Graph.WorkNodes[0].Capabilities = []string{testSkill}
	saved, err := service.Save(t.Context(), principal(iam.WorkspaceMember), mixed, 1)
	if err != nil {
		t.Fatalf("save employee node with author overrides failed: %v", err)
	}
	if saved.Graph.WorkNodes[0].Model != "" || len(saved.Graph.WorkNodes[0].Capabilities) != 0 {
		t.Fatalf("expected direct overrides cleared on employee node, got %+v", saved.Graph.WorkNodes[0])
	}

	badCap := definition()
	badCap.Graph.WorkNodes[0].AgentRef = nil
	badCap.Graph.WorkNodes[0].Capabilities = []string{"not-a-ref"}
	if _, err := service.Save(t.Context(), principal(iam.WorkspaceMember), badCap, 2); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for malformed direct capability, got %v", err)
	}

	env := environment()
	env.CapabilitiesConfigured, env.Capabilities = true, nil
	fakeEnv := &fakeEnvironments{environment: env}
	disallowed := automation.Definition{
		ID:             "direct-env-blocked",
		WorkspaceID:    "w",
		Revision:       1,
		RunAs:          "member",
		Name:           "Blocked",
		ExecutionClass: "job",
		Activation:     "manual",
		EnvironmentID:  env.ID,
		Graph: automation.Graph{
			WorkNodes: []automation.Node{{
				ID:           "step-1",
				Name:         "Step 1",
				Task:         "Query alerts",
				Capabilities: []string{testMCP},
				Timeout:      "5m",
				Retries:      "0",
			}},
		},
	}
	baseDef := definition()
	baseDef.Revision = 1
	envSvc, _ := environmentService(t, baseDef, fakeEnv, &fakeWorker{})
	envSvc.Agents = directAgentsStub{defaultModel: "gateway::model", runtimeID: "codex"}
	envSvc.Capabilities = fixtureCatalog([]environmentconfig.Capability{{Kind: "mcp", Name: "github", Ref: testMCP, Digest: digestB, WorkspaceID: "w"}})
	if _, err := envSvc.Check(t.Context(), principal(iam.WorkspaceMember), disallowed); refusalCode(err) != CodeEnvironmentForbidden {
		t.Fatalf("expected CodeEnvironmentForbidden, got %v", err)
	}
}
