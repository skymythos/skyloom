package automation

import "testing"

func TestStateBindingValidatesDeclaredTypedOptionalParameter(t *testing.T) {
	valid := testDefinition()
	valid.Graph.WorkNodes[0].Inputs[0].Required = false
	valid.State = &StateBinding{From: "worknode:a:value", Input: "value"}
	if _, err := Freeze(valid, nil); err != nil {
		t.Fatal("valid state binding rejected", err)
	}

	tests := []struct {
		name   string
		change func(*Definition)
	}{
		{"undeclared output", func(def *Definition) { def.State.From = "worknode:a:missing" }},
		{"unknown parameter", func(def *Definition) { def.State.Input = "missing" }},
		{"required parameter", func(def *Definition) { def.Graph.WorkNodes[0].Inputs[0].Required = true }},
		{"different type", func(def *Definition) { def.Graph.WorkNodes[0].Outputs[0].Type = "object" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			def := valid
			def.State = &StateBinding{From: valid.State.From, Input: valid.State.Input}
			def.Graph.WorkNodes = append([]Node(nil), valid.Graph.WorkNodes...)
			def.Graph.WorkNodes[0].Inputs = append([]Field(nil), valid.Graph.WorkNodes[0].Inputs...)
			def.Graph.WorkNodes[0].Outputs = append([]Field(nil), valid.Graph.WorkNodes[0].Outputs...)
			test.change(&def)
			if _, err := Freeze(def, nil); err == nil {
				t.Fatal("invalid state binding accepted")
			}
		})
	}
}

func TestDefinitionWithoutStateKeepsGoldenDigest(t *testing.T) {
	const golden = "eb78bd81e7dabbce53bcc1c316adc06e59b1ff84be3d0880b19e7d43a75767ae"
	revision, err := Freeze(testDefinition(), nil)
	if err != nil || revision.Digest != golden {
		t.Fatalf("digest changed: %s, %v", revision.Digest, err)
	}
}
