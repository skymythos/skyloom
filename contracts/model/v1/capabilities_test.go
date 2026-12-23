package v1

import (
	"encoding/json"
	"math"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCapabilitiesCloneEqualAndConvert(t *testing.T) {
	orig := Capabilities{
		ContextWindowTokens: 128000,
		MaxOutputTokens:     8192,
		InputModalities:     []string{"text", "image"},
	}
	cloned := orig.Clone()
	if !orig.Equal(cloned) {
		t.Fatalf("expected clone %+v to equal %+v", cloned, orig)
	}
	cloned.InputModalities[0] = "audio"
	if orig.InputModalities[0] != "text" {
		t.Fatalf("Clone aliased InputModalities: %v", orig.InputModalities)
	}
	if orig.Equal(cloned) {
		t.Fatalf("expected mutated clone not to equal original")
	}
	if !orig.Valid() || !orig.HasTokenCapacities() {
		t.Fatalf("expected valid positive capabilities: %+v", orig)
	}
	if (Capabilities{ContextWindowTokens: -1}).Valid() {
		t.Fatal("negative ContextWindowTokens must be invalid")
	}

	rt := orig.ToRuntime()
	if rt.ContextWindowTokens != 128000 || rt.MaxOutputTokens != 8192 {
		t.Fatalf("unexpected runtime capabilities: %+v", rt)
	}
	if !rt.Equal(rt.Clone()) {
		t.Fatalf("runtime clone mismatch")
	}
	roundTrip := rt.ToCapabilities()
	if !orig.Equal(roundTrip) {
		t.Fatalf("round-trip mismatch: got %+v want %+v", roundTrip, orig)
	}
	if neg := (Capabilities{ContextWindowTokens: -5, MaxOutputTokens: -1}).ToRuntime(); neg.ContextWindowTokens != 0 || neg.MaxOutputTokens != 0 {
		t.Fatalf("negative bounds should clamp to 0, got %+v", neg)
	}
	if huge := (RuntimeCapabilities{ContextWindowTokens: math.MaxUint64}).ToCapabilities(); huge.ContextWindowTokens != math.MaxInt {
		t.Fatalf("overflow bound should clamp to MaxInt, got %d", huge.ContextWindowTokens)
	}
}

func TestCapabilitiesEmbeddedJSONAndYAMLFlatten(t *testing.T) {
	type jsonHolder struct {
		Name string `json:"name"`
		Capabilities
	}
	data, err := json.Marshal(jsonHolder{
		Name: "gpt",
		Capabilities: Capabilities{
			ContextWindowTokens: 200000,
			MaxOutputTokens:     16384,
			InputModalities:     []string{"text", "image"},
		},
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	const wantJSON = `{"name":"gpt","contextWindowTokens":200000,"maxOutputTokens":16384,"inputModalities":["text","image"]}`
	if string(data) != wantJSON {
		t.Fatalf("embedded JSON mismatch:\ngot:  %s\nwant: %s", data, wantJSON)
	}
	var decodedJSON jsonHolder
	if err := json.Unmarshal(data, &decodedJSON); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decodedJSON.ContextWindowTokens != 200000 || decodedJSON.MaxOutputTokens != 16384 || len(decodedJSON.InputModalities) != 2 {
		t.Fatalf("decoded JSON mismatch: %+v", decodedJSON)
	}

	type yamlHolder struct {
		Name                string `yaml:"name" json:"name"`
		RuntimeCapabilities `yaml:",inline"`
	}
	rawYAML, err := yaml.Marshal(yamlHolder{
		Name: "claude",
		RuntimeCapabilities: RuntimeCapabilities{
			ContextWindowTokens: 200000,
			MaxOutputTokens:     32768,
			InputModalities:     []string{"text", "pdf"},
		},
	})
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	var asMap map[string]any
	if err := yaml.Unmarshal(rawYAML, &asMap); err != nil {
		t.Fatalf("yaml.Unmarshal map: %v", err)
	}
	if asMap["contextWindowTokens"] != 200000 || asMap["maxOutputTokens"] != 32768 {
		t.Fatalf("YAML fields were not flattened at top level: %s", rawYAML)
	}
	var decodedYAML yamlHolder
	if err := yaml.Unmarshal(rawYAML, &decodedYAML); err != nil {
		t.Fatalf("yaml.Unmarshal struct: %v", err)
	}
	if decodedYAML.ContextWindowTokens != 200000 || decodedYAML.MaxOutputTokens != 32768 || len(decodedYAML.InputModalities) != 2 {
		t.Fatalf("decoded YAML mismatch: %+v", decodedYAML)
	}
}
