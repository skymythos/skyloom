package automation

import (
	"encoding/json"
	"testing"
)

func TestEnvironmentVariableAcceptsOneSourceOnly(t *testing.T) {
	var variable EnvironmentVariable
	if err := json.Unmarshal([]byte(`{"name":"TOKEN","valueFromEnvironment":"TICKET_TOKEN"}`), &variable); err != nil {
		t.Fatal(err)
	}
	if variable.ValueFromEnvironment != "TICKET_TOKEN" || variable.Value != "" {
		t.Fatal(variable)
	}
	for _, raw := range []string{
		`{"name":"TOKEN","valueFromEnvironment":""}`,
		`{"name":"TOKEN","value":"literal","valueFromEnvironment":"KEY"}`,
		`{"name":"TOKEN","valueFromSystemEnv":"SOURCE","valueFromEnvironment":"KEY"}`,
	} {
		if err := json.Unmarshal([]byte(raw), &variable); err == nil {
			t.Fatal("ambiguous environment variable accepted", raw)
		}
	}
	if err := ValidateEnvironment([]EnvironmentVariable{{Name: "TOKEN", ValueFromEnvironment: "TICKET_TOKEN"}}); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []EnvironmentVariable{
		{Name: "TOKEN", ValueFromEnvironment: "lowercase"},
		{Name: "TOKEN", ValueFromEnvironment: "KEY", Value: "literal"},
		{Name: "TOKEN", ValueFromEnvironment: "KEY", ValueFromSystemEnv: "SOURCE"},
	} {
		if err := ValidateEnvironment([]EnvironmentVariable{invalid}); err == nil {
			t.Fatal("invalid environment variable accepted", invalid)
		}
	}
}

// 环境值引用必须参与不可变发布摘要。
func TestPublicationFreezesEnvironmentValueReferences(t *testing.T) {
	def := testDefinition()
	plain, err := Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	def.Graph.WorkNodes[0].Environment = []EnvironmentVariable{{Name: "TOKEN", ValueFromEnvironment: "TICKET_TOKEN"}}
	inheriting, err := Freeze(def, nil)
	if err != nil || Verify(inheriting) != nil {
		t.Fatal(err)
	}
	if inheriting.Digest == plain.Digest {
		t.Fatal("environment switch left the revision digest unchanged")
	}
}
