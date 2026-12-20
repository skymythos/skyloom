package artifactgenerate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func fixture() Input {
	return Input{Environment: "dev", Platform: map[string]string{"TOKEN": "a<&>\"\n"}, Artifacts: []Artifact{
		{Kind: "skill", ID: "skill-one", Version: "1", Info: json.RawMessage(`{"name":"one","tools":["read","write"]}`), Files: []File{{Path: "skills/one/SKILL.md", Format: "text", Template: "# {{info.name}}\n{{#info.tools}}- {{.}}\n{{/info.tools}}"}}},
		{Kind: "mcp", ID: "mcp-one", Version: "1", Values: map[string]string{"URL": "https://example.test?a=1&b=2"}, Files: []File{{Path: "mcp.json", Format: "json", Template: `{"url":"{{artifact.URL}}","token":"{{platform.TOKEN}}"}`}}},
		{Kind: "agent", ID: "agent-one", Version: "1", Info: json.RawMessage(`{"name":"Agent"}`), Files: []File{{Path: "agent.json", Format: "json", Template: `{"name":"{{info.name}}","environment":"{{environment}}"}`}}},
	}}
}
func TestGenerateArtifacts(t *testing.T) {
	output := filepath.Join(t.TempDir(), "generated")
	if err := Generate(fixture(), output); err != nil {
		t.Fatal(err)
	}
	skill, err := os.ReadFile(filepath.Join(output, "skills/one/SKILL.md"))
	if err != nil || string(skill) != "# one\n- read\n- write\n" {
		t.Fatalf("skill generation: %q %v", skill, err)
	}
	data, _ := os.ReadFile(filepath.Join(output, "mcp.json"))
	var config map[string]string
	if json.Unmarshal(data, &config) != nil || config["token"] != fixture().Platform["TOKEN"] || config["url"] != "https://example.test?a=1&b=2" {
		t.Fatal("MCP config value changed")
	}
	data, _ = os.ReadFile(filepath.Join(output, "agent.json"))
	if json.Unmarshal(data, &config) != nil || config["environment"] != "dev" || config["name"] != "Agent" {
		t.Fatal("Agent config mismatch")
	}
	info, _ := os.Stat(filepath.Join(output, "mcp.json"))
	if info.Mode().Perm() != 0o600 {
		t.Fatal("config permissions")
	}
	if Generate(fixture(), output) == nil {
		t.Fatal("existing output overwritten")
	}
}
func TestInvalidGenerationCreatesNoOutput(t *testing.T) {
	for _, change := range []func(*Input){
		func(i *Input) { i.Artifacts[0].Files[0].Path = "../escape" },
		func(i *Input) { i.Artifacts[0].Files[0].Template = "{{> /etc/passwd}}" },
		func(i *Input) { delete(i.Platform, "TOKEN") },
		func(i *Input) { i.Artifacts[0].Files[0].Path = "mcp.json" },
	} {
		input := fixture()
		change(&input)
		output := filepath.Join(t.TempDir(), "generated")
		if Generate(input, output) == nil {
			t.Fatal("invalid input accepted")
		}
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Fatal("partial output exists")
		}
	}
}
func TestRunStrictInput(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "input.json")
	encoded, _ := json.Marshal(fixture())
	if err := os.WriteFile(input, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := GenerateEncoded(mustOpen(t, input), filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, append(encoded, []byte(" {}")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := GenerateEncoded(mustOpen(t, input), filepath.Join(root, "bad")); err == nil {
		t.Fatal("trailing input accepted")
	}
}

func mustOpen(t *testing.T, name string) *os.File {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}
