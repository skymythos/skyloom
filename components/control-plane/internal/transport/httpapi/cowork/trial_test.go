package agentshttp

import (
	"context"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// trialStore 保存一个草稿，并记录试运行创建的 Run。
type trialStore struct {
	agentsservice.Store
	run automation.Run
}

func (s *trialStore) GetDefinition(context.Context, string, string) (automation.Definition, error) {
	return automation.Definition{ID: "d", WorkspaceID: "w", Name: "Draft", Revision: 3, ExecutionClass: "job", Activation: "manual", Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "agent", Name: "Agent", AgentRef: &automation.AgentReference{AssetID: "a", ReleaseID: "r", Version: "1.0.0", Digest: "d"}, Task: "Return JSON", Timeout: "1m", Retries: "0"}}}}, nil
}
func (s *trialStore) SaveTrialRevision(context.Context, automation.Revision) error { return nil }
func (s *trialStore) CreateRun(_ context.Context, run automation.Run, _, _ string) (automation.Run, error) {
	s.run = run
	return run, nil
}

type trialWorker struct{ agentsservice.Worker }

// run-trial 要求 Idempotency-Key，拒绝 revision 和已退役的 agentCoworkId，成功时返回 202 Run。
func TestRunTrialRoute(t *testing.T) {
	store := &trialStore{}
	h := Handler{Service: &agentsservice.Service{Agents: trialHub{}, Store: store, Workers: trialWorker{}, Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}}}
	for _, tc := range []struct {
		name, body, key string
		status          int
		contains        string
	}{
		{"other workspace", `{"workspaceId":"other","definitionId":"d","inputs":{}}`, "k", 403, "cowork.forbidden"},
		{"needs a key", `{"workspaceId":"w","definitionId":"d"}`, "", 400, "cowork.invalid"},
		{"no revision", `{"workspaceId":"w","definitionId":"d","revision":1}`, "k", 400, "cowork.invalid"},
		{"no assistant", `{"workspaceId":"w","definitionId":"d","agentCoworkId":"acw"}`, "k", 400, "cowork.invalid"},
		{"empty scope target", `{"workspaceId":"w","definitionId":"d","inputs":{},"scope":{"targetNodeId":""}}`, "k", 400, "cowork.invalid"},
		{"unknown scope node", `{"workspaceId":"w","definitionId":"d","inputs":{},"scope":{"targetNodeId":"missing"}}`, "k", 400, "cowork.invalid"},
		{"accepted", `{"workspaceId":"w","definitionId":"d","inputs":{}}`, "k", 202, `"trial":true`},
		{"accepted scoped", `{"workspaceId":"w","definitionId":"d","inputs":{},"scope":{"targetNodeId":"agent","includeUpstream":false}}`, "k", 202, `"trial":true`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serveLifecycle(h, "POST", "/api/v1/cowork/run-trial", tc.body, tc.key)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
	if store.run.Trigger == nil || store.run.Trigger.Kind != agentsservice.TriggerTrial || store.run.Revision != 3 {
		t.Fatal(store.run)
	}
}

type trialHub struct{}

func (trialHub) Resolve(context.Context, iam.Principal, string, automation.AgentReference, string) (agentsservice.HubAgent, error) {
	return agentsservice.HubAgent{Instructions: "Role", Model: "gateway::model", RuntimeID: "codex"}, nil
}
