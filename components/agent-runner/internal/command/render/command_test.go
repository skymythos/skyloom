package render

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/artifactgenerate"
)

func TestRenderCommand(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "input.json")
	request := artifactgenerate.Input{Environment: "dev", Artifacts: []artifactgenerate.Artifact{{Kind: "skill", ID: "one", Version: "1", Files: []artifactgenerate.File{{Path: "SKILL.md", Format: "text", Template: "# one"}}}}}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "out")
	cmd := NewCommand()
	cmd.SetArgs([]string{"--input", input, "--output", out})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(out, "SKILL.md")); err != nil || string(data) != "# one" {
		t.Fatalf("rendered=%q err=%v", data, err)
	}
	for name, args := range map[string][]string{
		"help":           {"--help", "--output", filepath.Join(root, "help")},
		"unknown":        {"--unknown", "x", "--input", input, "--output", filepath.Join(root, "unknown")},
		"extra":          {"extra", "--input", input, "--output", filepath.Join(root, "extra")},
		"missing output": {"--input", input},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := NewCommand()
			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetErr(&output)
			cmd.SetArgs(args)
			err := cmd.Execute()
			if name == "help" && err != nil {
				t.Fatal(err)
			}
			if name != "help" && err == nil {
				t.Fatal("invalid command accepted")
			}
			if _, statErr := os.Stat(filepath.Join(root, name)); !os.IsNotExist(statErr) {
				t.Fatalf("unexpected output: %v", statErr)
			}
			if name == "help" && !strings.Contains(output.String(), "--output") {
				t.Fatal("missing help")
			}
		})
	}
}
