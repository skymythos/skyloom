package automation

import (
	"encoding/json"
	"strings"
	"testing"
)

func testNode(id string) Node {
	return Node{ID: id, Name: id, Prompt: "Read {{{input.value}}}", Model: "gateway::model", ModelMode: "fixed", Timeout: "1m", Retries: "0", Inputs: []Field{{Name: "value", Type: "string", Required: true}}, Outputs: []Field{{Name: "value", Type: "string", Required: true}}}
}
func testDefinition() Definition {
	return Definition{ID: "sample", WorkspaceID: "workspace-a", Name: "Example", Revision: 1, ExecutionClass: "job", Activation: "manual", Graph: Graph{WorkNodes: []Node{testNode("a")}, Edges: []Edge{}}}
}
func TestOneNodeAndManyNodesUseOneGraphContract(t *testing.T) {
	def := testDefinition()
	one, err := Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = Verify(one); err != nil {
		t.Fatal(err)
	}
	def.Graph.WorkNodes = append(def.Graph.WorkNodes, testNode("b"))
	def.Graph.WorkNodes[1].Inputs[0].Source = "worknode:a:value"
	def.Graph.Edges = []Edge{{Source: "a", Target: "b"}}
	many, err := Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if many.Digest == one.Digest {
		t.Fatal("graph digest unchanged")
	}
	def.Graph.WorkNodes[0], def.Graph.WorkNodes[1] = def.Graph.WorkNodes[1], def.Graph.WorkNodes[0]
	reordered, err := Freeze(def, nil)
	if err != nil || reordered.Digest != many.Digest {
		t.Fatal("node ordering changes execution digest")
	}
	def.Graph.Edges = append(def.Graph.Edges, Edge{Source: "b", Target: "a"})
	if _, err = Freeze(def, nil); err == nil {
		t.Fatal("cycle accepted")
	}
}
func TestBindingAndCapabilitiesFailClosed(t *testing.T) {
	def := testDefinition()
	def.Graph.WorkNodes = append(def.Graph.WorkNodes, testNode("b"))
	def.Graph.WorkNodes[1].Inputs[0].Source = "worknode:a:value"
	if _, err := Freeze(def, nil); err == nil {
		t.Fatal("unreachable binding accepted")
	}
	def.Graph.Edges = []Edge{{Source: "a", Target: "b"}}
	def.Graph.WorkNodes[0].Outputs[0].Type = "number"
	if _, err := Freeze(def, nil); err == nil {
		t.Fatal("incompatible types accepted")
	}
	def = testDefinition()
	def.Graph.WorkNodes[0].Capabilities = []string{"skill/11111111-1111-4111-8111-111111111111@1.0.0"}
	if _, err := Freeze(def, nil); err == nil {
		t.Fatal("unresolved skill accepted")
	}
	revision, err := Freeze(def, []Capability{{Kind: "skill", Ref: "skill/11111111-1111-4111-8111-111111111111@1.0.0", SHA256: strings.Repeat("a", 64)}})
	if err != nil {
		t.Fatal(err)
	}
	revision.Definition.Graph.WorkNodes[0].Prompt = "tampered"
	if Verify(revision) == nil {
		t.Fatal("tampered revision accepted")
	}
}
func TestInputsAreTypedBoundedAndIsolated(t *testing.T) {
	node := testNode("a")
	node.Inputs = []Field{{Name: "payload", Type: "object", Required: true, Source: "task:shared"}}
	parameters := map[string]any{"shared": map[string]any{"value": "original"}}
	input, err := ResolveInputs(node, parameters, nil)
	if err != nil {
		t.Fatal(err)
	}
	input["payload"].(map[string]any)["value"] = "mutated"
	if parameters["shared"].(map[string]any)["value"] != "original" {
		t.Fatal("input shares mutable task parameters")
	}
	if err = ValidateValues(node.Outputs, map[string]any{"value": 12}); err == nil {
		t.Fatal("wrong output type accepted")
	}
	if err = ValidateValues(node.Outputs, map[string]any{"value": "ok", "secret": "extra"}); err == nil {
		t.Fatal("undeclared output accepted")
	}
}

func TestEnvironmentWireRejectsAmbiguousOrEmptyReferences(t *testing.T) {
	for _, raw := range []string{`{"name":"TOKEN","valueFromSystemEnv":""}`, `{"name":"TOKEN","value":"","valueFromSystemEnv":"SOURCE"}`, `{"name":"TOKEN","unknown":"secret"}`} {
		var value EnvironmentVariable
		if json.Unmarshal([]byte(raw), &value) == nil {
			t.Fatal("ambiguous environment accepted", raw)
		}
	}
	var value EnvironmentVariable
	if err := json.Unmarshal([]byte(`{"name":"EMPTY","value":""}`), &value); err != nil {
		t.Fatal("empty literal rejected", err)
	}
}

func TestValidateGraphRejectsBadApproval(t *testing.T) {
	node := testNode("a")
	node.Approval = &Approval{When: "end"}
	if _, err := ValidateGraph(Graph{WorkNodes: []Node{node}}); err == nil {
		t.Fatal("When 不是 start 的审批必须被拒绝")
	}
	node.Approval = &Approval{When: "start", Approvers: []string{"u1"}}
	node.EnvironmentID = "dev"
	if _, err := ValidateGraph(Graph{WorkNodes: []Node{node}}); err != nil {
		t.Fatal(err)
	}
}
func TestUndeclaredOutputsBindImplicitResultAndFiles(t *testing.T) {
	def := testDefinition()
	def.Graph.WorkNodes[0].Outputs = nil
	b := testNode("b")
	b.Inputs = []Field{
		{Name: "summary", Type: "string", Required: true, Source: "worknode:a:result"},
		{Name: "attachments", Type: "file[]", Source: "worknode:a:files"},
	}
	def.Graph.WorkNodes = append(def.Graph.WorkNodes, b)
	def.Graph.Edges = []Edge{{Source: "a", Target: "b"}}
	if _, err := Freeze(def, nil); err != nil {
		t.Fatalf("implicit outputs rejected: %v", err)
	}
	def.Graph.WorkNodes[1].Inputs[1].Required = true
	if _, err := Freeze(def, nil); err == nil {
		t.Fatal("required input accepted optional implicit files")
	}
	def.Graph.WorkNodes[1].Inputs[1].Required = false
	def.Graph.WorkNodes[0].Outputs = []Field{{Name: "value", Type: "string", Required: true}}
	if _, err := Freeze(def, nil); err == nil {
		t.Fatal("declared outputs still expose implicit result")
	}
}
