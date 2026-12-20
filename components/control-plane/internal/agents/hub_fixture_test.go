package agentsservice

import (
	"context"
	"sync"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

var fixtureHubReleases sync.Map

type fixtureHubAgents struct{}

func (fixtureHubAgents) Resolve(_ context.Context, _ iam.Principal, _ string, ref automation.AgentReference, runtimeOverride string) (HubAgent, error) {
	key := ref.Digest
	if ref.EmployeeID != "" {
		key = ref.EmployeeID
	}
	value, found := fixtureHubReleases.Load(key)
	if !found {
		return HubAgent{}, ErrForbidden
	}
	agent := value.(HubAgent)
	if runtimeOverride != "" {
		agent.RuntimeID = runtimeOverride
	}
	return agent, nil
}

// fixtureHubDefinition 将测试角色注册成授权 Employee 修订；HTTP请求本身不能定义执行配置。
func fixtureHubDefinition(def automation.Definition) automation.Definition {
	def.RunAs = "member"
	for index, node := range def.Graph.WorkNodes {
		if node.Task == "" {
			node.Task = node.Prompt
		}
		agent := HubAgent{Instructions: "Fixture Hub Agent", Model: node.Model, RuntimeID: "codex"}
		for _, raw := range node.Capabilities {
			ref, err := automation.ParseCapabilityRef(raw)
			if err != nil {
				continue
			}
			digest := digestA
			if ref.Kind == "cli" {
				digest = digestC
			}
			if raw == testMCP || raw == "skill/9e8d7c6b-5a4f-4e3d-8c2b-1a0f9e8d7c6b@1.0.0" {
				digest = digestB
			}
			name := ""
			for _, entry := range environment().Capabilities {
				if entry.Ref == raw {
					name = entry.Name
				}
			}
			agent.Capabilities = append(agent.Capabilities, automation.Capability{Kind: ref.Kind, Ref: raw, SHA256: digest, Name: name})
		}
		digest := hashValue(agent)
		fixtureHubReleases.Store(digest, agent)
		node.AgentRef = &automation.AgentReference{EmployeeID: digest, EmployeeRevision: 1}
		node.RolePrompt, node.RuntimeID, node.AgentCapabilities = agent.Instructions, agent.RuntimeID, agent.Capabilities
		def.Graph.WorkNodes[index] = node
	}
	return def
}

func fixturePrincipals(_ context.Context, subject string) (iam.Principal, error) {
	p := principal(iam.WorkspaceMember)
	p.SubjectID = subject
	return p, nil
}

func fixtureGate() *AttemptGate {
	return &AttemptGate{Key: []byte("fixture-attempt-signing-key-32-characters"), URL: "https://cp.example/internal/automation/authorize"}
}

func fixtureBindings(t *testing.T, def automation.Definition) []automation.ModelBinding {
	t.Helper()
	service := Service{Credentials: newFakeCredentials()}
	bindings, err := service.bindModels(t.Context(), def)
	if err != nil {
		t.Fatal(err)
	}
	return bindings
}

func fixtureEmployeeReference() automation.AgentReference {
	return *definition().Graph.WorkNodes[0].AgentRef
}

// fixtureLegacyDefinition 保留升级前 Hub 流程的兼容回归。
func fixtureLegacyDefinition() automation.Definition {
	def := definition()
	for i, node := range def.Graph.WorkNodes {
		digest := node.AgentRef.EmployeeID
		def.Graph.WorkNodes[i].AgentRef = &automation.AgentReference{AssetID: "fixture-hub", ReleaseID: digest, Version: "1.0.0", Digest: digest}
	}
	return def
}
