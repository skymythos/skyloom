package automation

import "testing"

func TestPromptInputsAllowOmittedFieldsWithoutInventingValues(t *testing.T) {
	node := testNode("a")
	node.Inputs = []Field{{Name: "value", Type: "string", Required: true, Source: "task:value"}, {Name: "missing", Type: "string", Required: true, Source: "task:missing"}}
	for _, parameters := range []map[string]any{nil, {"value": "known"}, {"value": ""}} {
		if err := ValidateParameters(Graph{WorkNodes: []Node{node}}, parameters); err != nil {
			t.Fatal(err)
		}
		resolved, err := ResolveInputs(node, parameters, nil)
		if err != nil || len(resolved) != len(parameters) {
			t.Fatal(resolved, err)
		}
		if _, exists := resolved["missing"]; exists {
			t.Fatal("missing input was replaced with a value")
		}
		if len(parameters) > 0 && resolved["value"] != parameters["value"] {
			t.Fatal(resolved)
		}
	}
	if err := ValidateValues(node.Outputs, nil); err == nil {
		t.Fatal("required output validation was removed")
	}
	node.Inputs[1].Source = "worknode:upstream:result"
	if _, err := ResolveInputs(node, map[string]any{"value": "known"}, nil); err == nil {
		t.Fatal("required upstream input validation was removed")
	}
}
