package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// environmentSet 是按环境 ID 保存多个环境的假实现。它记录每次渲染的环境和使用 ID。
type environmentSet struct {
	environments map[string]environmentconfig.Environment
	values       map[string]map[string]string
	uses         []string
}

func (f *environmentSet) ResolveEnvironmentCapabilities(_ context.Context, _ iam.Principal, id string) (environmentconfig.Environment, error) {
	environment, ok := f.environments[id]
	if !ok {
		return environmentconfig.Environment{}, environmentconfig.ErrNotFound
	}
	return environment, nil
}

func (f *environmentSet) ResolveEnvironmentValues(_ context.Context, _ iam.Principal, id string, keys []string) (map[string]string, []string, error) {
	if _, ok := f.environments[id]; !ok {
		return nil, nil, environmentconfig.ErrNotFound
	}
	values, missing := map[string]string{}, []string{}
	for _, key := range keys {
		if value, ok := f.values[id][key]; ok {
			values[key] = value
			continue
		}
		missing = append(missing, key)
	}
	return values, missing, nil
}

func (f *environmentSet) ResolveRuntime(_ context.Context, _ iam.Principal, _, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	f.uses = append(f.uses, selection.EnvironmentID+"|"+useID)
	rendered := `{"mcpServers":{"internal":{"url":"https://` + selection.EnvironmentID + `.example.com/mcp"}}}`
	return artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: selection.Artifacts[0], Content: json.RawMessage(rendered)}}}, nil
}

func (f *environmentSet) Preview(context.Context, iam.Principal, environmentconfig.ResolveRequest) (environmentconfig.Preview, error) {
	return environmentconfig.Preview{Ready: true}, nil
}

// twoEnvironments 返回 env-a 和 env-b。两个环境有同一个 MCP 能力，值 MARK 不同。
func twoEnvironments() *environmentSet {
	envB := environment()
	envB.ID, envB.Revision = "env-b", 3
	return &environmentSet{
		environments: map[string]environmentconfig.Environment{"env-a": environment(), "env-b": envB},
		values:       map[string]map[string]string{"env-a": {"MARK": "alpha-7f3"}, "env-b": {"MARK": "beta-2c9"}},
	}
}

// twoNodeDefinition 返回两个节点 a 和 b。defaultID 是定义的默认环境，overrideB 覆盖 b 的环境。
// 两个节点都选择环境的 MCP，并把 MARK 读入变量 MARK_X。
func twoNodeDefinition(defaultID, overrideB string) automation.Definition {
	def := definition()
	a := def.Graph.WorkNodes[0]
	a.ID, a.Capabilities = "a", []string{testMCP}
	a.Environment = []automation.EnvironmentVariable{{Name: "MARK_X", ValueFromEnvironment: "MARK"}}
	b := a
	b.ID, b.Name, b.EnvironmentID = "b", "B", overrideB
	def.Graph.WorkNodes = []automation.Node{a, b}
	def.EnvironmentID = defaultID
	def.Revision = 1
	return def
}

func nodeByID(t *testing.T, nodes []automation.NodeMaterialization, id string) automation.NodeMaterialization {
	t.Helper()
	for _, node := range nodes {
		if node.NodeID == id {
			return node
		}
	}
	t.Fatalf("node %s not materialized: %#v", id, nodes)
	return automation.NodeMaterialization{}
}

// 两个节点用两个环境时，Run 冻结两份快照，派发时每个节点按自己的快照取值和渲染 MCP。
func TestRunAdmitsAndMaterializesEnvironmentPerNode(t *testing.T) {
	def := twoNodeDefinition("env-a", "env-b")
	environments := twoEnvironments()
	worker := &fakeWorker{result: automation.Run{WorkspaceID: "w", Status: "running"}}
	service, store := environmentService(t, def, nil, worker)
	service.Environments = environments
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.Environment == nil || run.Environment.EnvironmentID != "env-a" || len(run.Environments) != 2 || run.Environments["env-b"].Revision != 3 {
		t.Fatal(run.Environment, run.Environments)
	}
	worker.result.ID, worker.result.Digest = run.ID, run.Digest
	if err = service.reconcile(t.Context(), run); err != nil {
		t.Fatal(err, store.run.Failure)
	}
	request := worker.request
	if request.Environment == nil || request.Environment.EnvironmentID != "env-a" || !reflect.DeepEqual(request.Environments, run.Environments) {
		t.Fatal(request.Environment, request.Environments)
	}
	a, b := nodeByID(t, request.Nodes, "a"), nodeByID(t, request.Nodes, "b")
	if a.Values["MARK_X"] != "alpha-7f3" || b.Values["MARK_X"] != "beta-2c9" {
		t.Fatal(a.Values, b.Values)
	}
	if a.MCPEndpoints[0].URL != "https://env-a.example.com/mcp" || b.MCPEndpoints[0].URL != "https://env-b.example.com/mcp" {
		t.Fatal(a.MCPEndpoints, b.MCPEndpoints)
	}
	// 每个环境都在使用 ID 中显式隔离。
	want := []string{"env-a|automation-run:" + run.ID + ":env-a:" + testMCP, "env-b|automation-run:" + run.ID + ":env-b:" + testMCP}
	if !reflect.DeepEqual(environments.uses, want) {
		t.Fatal(environments.uses)
	}
}

// 定义没有默认环境、只有节点覆盖时，Run.Environment 为空，快照只在 Environments 中。
func TestRunWithOnlyNodeOverridesHasNoDefaultSnapshot(t *testing.T) {
	def := twoNodeDefinition("", "env-b")
	def.Graph.WorkNodes[0].Capabilities = nil
	def.Graph.WorkNodes[0].Environment = nil
	service, store := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = twoEnvironments()
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.Environment != nil || len(run.Environments) != 1 || run.Environments["env-b"].EnvironmentID != "env-b" {
		t.Fatal(run.Environment, run.Environments)
	}
	nodes, err := service.Materialize(t.Context(), run, store.revision)
	if err != nil || len(nodes) != 1 || nodes[0].NodeID != "b" || nodes[0].Values["MARK_X"] != "beta-2c9" {
		t.Fatal(nodes, err)
	}
}

// 缺少环境时，准入和派发都返回 environment_required，并指出需要环境的节点。
func TestEnvironmentRequiredNamesTheNode(t *testing.T) {
	def := twoNodeDefinition("", "env-b")
	def.Graph.WorkNodes[0].ID, def.Graph.WorkNodes[1].ID = "b", "a"
	def.Graph.WorkNodes[1].EnvironmentID = ""
	def.Graph.WorkNodes[0].EnvironmentID = "env-b"
	service, _ := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = twoEnvironments()
	_, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	var refusal *AdmissionError
	if !errors.As(err, &refusal) || refusal.Code != CodeEnvironmentRequired || refusal.NodeID != "a" {
		t.Fatal(err)
	}
	run := automation.Run{ID: "run", WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Environments: map[string]automation.RunEnvironment{"env-b": {EnvironmentID: "env-b"}}}
	_, err = service.Materialize(t.Context(), run, automation.Revision{Definition: def})
	if !errors.As(err, &refusal) || refusal.Code != CodeEnvironmentRequired || refusal.NodeID != "a" {
		t.Fatal(err)
	}
	legacy := environmentDefinition(true, "")
	service, _ = environmentService(t, legacy, &fakeEnvironments{}, &fakeWorker{})
	_, err = service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", legacy.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if !errors.As(err, &refusal) || refusal.Code != CodeEnvironmentRequired || refusal.NodeID != "agent" {
		t.Fatal(err)
	}
}

// 不再回补缺失的环境快照。
func TestRunWithoutExactEnvironmentSnapshotIsRejected(t *testing.T) {
	def := environmentDefinition(true, "TICKET_TOKEN")
	def.EnvironmentID = "env-a"
	service, store := environmentService(t, def, &fakeEnvironments{environment: environment()}, &fakeWorker{})
	run := automation.Run{ID: "run", WorkspaceID: "w", RunAs: "member", Environment: &automation.RunEnvironment{EnvironmentID: "env-a"}}
	if _, err := service.Materialize(t.Context(), run, store.revision); refusalCode(err) != CodeEnvironmentRequired {
		t.Fatal(err)
	}
}

// 恢复命令把 Run 冻结的多环境快照原样交给 Worker。
func TestRecoveryPassesFrozenEnvironments(t *testing.T) {
	service, store, worker := recoveryFixture(t)
	store.run.Environments = map[string]automation.RunEnvironment{"env-a": {EnvironmentID: "env-a", Revision: 7}}
	var got automation.ExecuteRequest
	worker.recover = func(_ context.Context, request automation.ExecuteRequest) (automation.Run, error) {
		got = request
		return automation.Run{}, ErrUnavailable
	}
	if _, err := service.recoverRun(t.Context(), recovery.Command{Key: recovery.Key{WorkspaceID: "w", Kind: agentsRecoveryKind, RunID: store.run.ID, CommandID: "cmd"}, ActorID: "member", ExpectedGeneration: 1}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Environments, store.run.Environments) || got.CommandID != "cmd" || got.ExpectedGeneration != 1 {
		t.Fatal(got)
	}
}

// 每个环境独立准入：一个环境的失败指出这个环境或缺少的值。
func TestRunAdmissionRefusesPerEnvironment(t *testing.T) {
	cases := map[string]struct {
		mutate func(*environmentSet)
		code   string
		detail string
	}{
		"environment missing":   {mutate: func(f *environmentSet) { delete(f.environments, "env-b") }, code: CodeEnvironmentNotFound, detail: "env-b"},
		"value missing":         {mutate: func(f *environmentSet) { delete(f.values, "env-b") }, code: CodeEnvironmentValueMissing, detail: "MARK"},
		"other workspace":       {mutate: func(f *environmentSet) { f.environments["env-b"] = ownedBy("other") }, code: CodeEnvironmentScope, detail: "env-b"},
		"platform for a member": {mutate: func(f *environmentSet) { f.environments["env-b"] = ownedBy("") }, code: CodeEnvironmentScope, detail: "env-b"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			def := twoNodeDefinition("env-a", "env-b")
			environments := twoEnvironments()
			tc.mutate(environments)
			service, _ := environmentService(t, def, nil, &fakeWorker{})
			service.Environments = environments
			_, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
			var refusal *AdmissionError
			if !errors.As(err, &refusal) || refusal.Code != tc.code || refusal.Detail != tc.detail {
				t.Fatal(err)
			}
		})
	}
}

func ownedBy(workspace string) environmentconfig.Environment {
	value := environment()
	value.ID, value.WorkspaceID = "env-b", workspace
	return value
}

func TestAdmissionNeedsTheEnvironments(t *testing.T) {
	def := environmentDefinition(true, "")
	def.EnvironmentID = "env-a"
	service, _ := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = nil
	if _, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

// 派发时 Run 创建者的身份不可用或环境依赖不可用，Run 不能渲染环境。
func TestMaterializeNeedsTheCreatorAndTheEnvironments(t *testing.T) {
	def := twoNodeDefinition("env-a", "env-b")
	run := automation.Run{ID: "run", WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Environment: &automation.RunEnvironment{EnvironmentID: "env-a"}, Environments: map[string]automation.RunEnvironment{"env-a": {EnvironmentID: "env-a"}, "env-b": {EnvironmentID: "env-b"}}}
	service, _ := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = nil
	if _, err := service.Materialize(t.Context(), run, automation.Revision{Definition: def}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	service.Environments = twoEnvironments()
	revoked := run
	revoked.RunAs = "ghost"
	if _, err := service.Materialize(t.Context(), revoked, automation.Revision{Definition: def}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	service.Principals = func(context.Context, string) (iam.Principal, error) { return iam.Principal{}, errors.New("down") }
	if _, err := service.Materialize(t.Context(), run, automation.Revision{Definition: def}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	service, _ = environmentService(t, def, nil, &fakeWorker{})
	environments := twoEnvironments()
	delete(environments.environments, "env-b")
	service.Environments = environments
	if _, err := service.Materialize(t.Context(), run, automation.Revision{Definition: def}); !errors.As(err, new(*AdmissionError)) {
		t.Fatal(err)
	}
	environments = twoEnvironments()
	delete(environments.values, "env-b")
	service.Environments = environments
	if _, err := service.Materialize(t.Context(), run, automation.Revision{Definition: def}); !errors.As(err, new(*AdmissionError)) {
		t.Fatal(err)
	}
}

// 同一节点读取的值不在环境值中时，拒绝指出节点。
func TestNodeEnvironmentValuesNamesTheNode(t *testing.T) {
	node := automation.Node{ID: "a", Environment: []automation.EnvironmentVariable{{Name: "PLAIN", Value: "v"}, {Name: "MARK_X", ValueFromEnvironment: "MARK"}}}
	_, err := nodeEnvironmentValues(node, map[string]string{})
	var refusal *AdmissionError
	if !errors.As(err, &refusal) || refusal.NodeID != "a" || refusal.Detail != "MARK" {
		t.Fatal(err)
	}
	values, err := nodeEnvironmentValues(node, map[string]string{"MARK": "m"})
	if err != nil || !reflect.DeepEqual(values, map[string]string{"MARK_X": "m"}) {
		t.Fatal(values, err)
	}
}
