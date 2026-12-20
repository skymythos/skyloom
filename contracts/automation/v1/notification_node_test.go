package automation

import (
	"reflect"
	"strings"
	"testing"
)

func TestProgressNotificationProtocolKeepsAuthorConfiguration(t *testing.T) {
	def := testDefinition()
	def.Graph.WorkNodes[0].Outputs = nil
	def.Graph.WorkNodes[0].Prompt += "\nReply in one plain sentence, not JSON."
	before, err := Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	def.NotifyOnProgressOnly = true
	revision, err := Freeze(def, nil)
	if err != nil || Verify(revision) != nil || before.Digest == revision.Digest {
		t.Fatal("notification policy was not frozen", revision, err)
	}
	authored := revision.Definition.Graph.WorkNodes[0]
	prepared, err := ExecutionNode(revision.Definition, authored)
	if err != nil || !strings.Contains(prepared.Prompt, "notify=false") || !strings.HasPrefix(prepared.Prompt, authored.Prompt) || !strings.Contains(prepared.Prompt[len(authored.Prompt):], "overrides conflicting requests") {
		t.Fatal(prepared, err)
	}
	if err = ValidateValues(EffectiveOutputs(prepared), map[string]any{"result": "无新进展", "notify": false}); err != nil {
		t.Fatal(err)
	}
	if err = ValidateValues(EffectiveOutputs(prepared), map[string]any{"result": "无新进展"}); err == nil {
		t.Fatal("missing notification decision accepted")
	}
	if NodeDeclaresFiles(prepared) {
		t.Fatal("optional implicit files suddenly require artifact storage")
	}
	if len(authored.Outputs) != 0 || !reflect.DeepEqual(def.Graph, revision.Definition.Graph) {
		t.Fatal("author configuration changed")
	}
	plain, err := ExecutionNode(before.Definition, before.Definition.Graph.WorkNodes[0])
	if err != nil || !reflect.DeepEqual(plain, authored) {
		t.Fatal("disabled policy changed the node", plain, err)
	}
}

func TestProgressNotificationsPreserveCustomOutputsAndRejectConflictingTypes(t *testing.T) {
	def := testDefinition()
	def.NotifyOnProgressOnly = true
	def.Graph.WorkNodes = append(def.Graph.WorkNodes, testNode("b"), testNode("c"))
	def.Graph.Edges = []Edge{{Source: "a", Target: "b"}, {Source: "a", Target: "c"}}
	for _, node := range def.Graph.WorkNodes {
		prepared, err := ExecutionNode(def, node)
		if err != nil || !reflect.DeepEqual(prepared.Outputs[0], node.Outputs[0]) {
			t.Fatal("custom field changed", prepared, err)
		}
		if node.ID == "a" && !reflect.DeepEqual(prepared, node) {
			t.Fatal("intermediate node changed")
		}
		if node.ID != "a" && len(prepared.Outputs) != 3 {
			t.Fatal("final branch has no notification protocol")
		}
	}
	for _, field := range []Field{{Name: "result", Type: "number"}, {Name: "notify", Type: "string"}} {
		def.Graph.WorkNodes[1].Outputs = []Field{field}
		if _, err := Freeze(def, nil); err == nil {
			t.Fatal("conflicting author field was overwritten", field)
		}
	}
}
