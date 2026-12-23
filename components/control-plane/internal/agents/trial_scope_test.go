package agentsservice

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func threeStepDraftForScopeTest() automation.Definition {
	def := twoNodeDefinition("env-a", "env-b")
	base := def.Graph.WorkNodes[0]
	def.Revision = 2

	collect := base
	collect.ID, collect.Name = "collect", "拉取告警"
	collect.Task = "查询 {{{input.window}}} 内告警"
	collect.Inputs = []automation.Field{{Name: "window", Type: "string", Source: "task:window"}}
	collect.Outputs = nil

	analyze := base
	analyze.ID, analyze.Name, analyze.EnvironmentID = "analyze", "根因聚合", "env-b"
	analyze.Task = "结合 {{{input.collect_result}}} 分析"
	analyze.Inputs = []automation.Field{
		{Name: "collect_result", Type: "string", Required: true, Source: "worknode:collect:result"},
		{Name: "collect_files", Type: "file[]", Required: false, Source: "worknode:collect:files"},
	}
	analyze.Outputs = nil

	deliver := base
	deliver.ID, deliver.Name = "deliver", "生成摘要"
	deliver.Task = "" // 下游尚未填写完成，不应阻塞上游单步或子图试运行。
	deliver.Inputs = []automation.Field{
		{Name: "analyze_result", Type: "string", Required: true, Source: "worknode:analyze:result"},
		{Name: "channel", Type: "string", Source: "task:channel"},
	}
	deliver.Outputs = nil

	def.Graph.WorkNodes = []automation.Node{collect, analyze, deliver}
	def.Graph.Edges = []automation.Edge{
		{Source: "collect", Target: "analyze"},
		{Source: "analyze", Target: "deliver"},
	}
	return fixtureHubDefinition(def)
}

func TestTrialScopedSubgraphIgnoresIncompleteDownstream(t *testing.T) {
	def := threeStepDraftForScopeTest()
	service, store := environmentService(t, publishedDefinition(), nil, &fakeWorker{})
	service.Environments = twoEnvironments()
	store.definition = def

	run, err := service.TrialScoped(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, map[string]any{"window": "24h", "channel": "#oncall"}, &TrialScope{
		TargetNodeID:    "analyze",
		IncludeUpstream: true,
	}, "subgraph-key")
	if err != nil {
		t.Fatalf("unexpected subgraph error: %v", err)
	}
	if !run.Trial || run.Inputs["window"] != "24h" {
		t.Fatalf("unexpected run or inputs: %+v", run)
	}
	if _, leaked := run.Inputs["channel"]; leaked {
		t.Fatalf("downstream task parameter leaked into subgraph run: %+v", run.Inputs)
	}
	if len(store.revision.Definition.Graph.WorkNodes) != 2 || len(store.revision.Definition.Graph.Edges) != 1 {
		t.Fatalf("unexpected sliced graph: %+v", store.revision.Definition.Graph)
	}
}

func TestTrialScopedSingleStepInjectsUpstreamMock(t *testing.T) {
	def := threeStepDraftForScopeTest()
	service, store := environmentService(t, publishedDefinition(), nil, &fakeWorker{})
	service.Environments = twoEnvironments()
	store.definition = def

	run, err := service.TrialScoped(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, map[string]any{"window": "24h"}, &TrialScope{
		TargetNodeID:    "analyze",
		UpstreamOutputs: map[string]string{"collect": `{"alerts":[]}`},
	}, "single-step-key")
	if err != nil {
		t.Fatalf("unexpected single-step error: %v", err)
	}
	if run.Inputs["collect_result"] != `{"alerts":[]}` {
		t.Fatalf("expected pinned upstream output in collect_result, got: %+v", run.Inputs)
	}
	if _, hasWindow := run.Inputs["window"]; hasWindow {
		t.Fatalf("upstream task parameter should be pruned from isolated node: %+v", run.Inputs)
	}
	if len(store.revision.Definition.Graph.WorkNodes) != 1 || len(store.revision.Definition.Graph.Edges) != 0 {
		t.Fatalf("unexpected isolated graph: %+v", store.revision.Definition.Graph)
	}
}

func TestTrialScopedRejectsInvalidScopes(t *testing.T) {
	def := threeStepDraftForScopeTest()
	service, store := environmentService(t, publishedDefinition(), nil, &fakeWorker{})
	service.Environments = twoEnvironments()
	store.definition = def

	cases := map[string]struct {
		inputs map[string]any
		scope  *TrialScope
	}{
		"missing node": {
			scope: &TrialScope{TargetNodeID: "unknown"},
		},
		"non upstream mock": {
			scope: &TrialScope{TargetNodeID: "collect", UpstreamOutputs: map[string]string{"analyze": "x"}},
		},
		"both includeUpstream and mock": {
			scope: &TrialScope{TargetNodeID: "analyze", IncludeUpstream: true, UpstreamOutputs: map[string]string{"collect": "x"}},
		},
		"undeclared input parameter": {
			inputs: map[string]any{"bad_param": "1"},
			scope:  &TrialScope{TargetNodeID: "analyze"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := service.TrialScoped(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, tc.inputs, tc.scope, "bad-"+name); !errors.Is(err, ErrInvalid) {
				t.Fatalf("expected ErrInvalid, got %v", err)
			}
		})
	}
}
