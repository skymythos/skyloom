package acpharness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoordinatorEnvironmentDisablesFeatureOverridesWithoutChangingOrdinaryRuns(t *testing.T) {
	runtimeID, coordinator := "codex", true
	environment, err := CoordinatorEnvironment([]string{`CODEX_CONFIG={"features.shell_tool":true,"features.unified_exec":true,"model":"frozen"}`}, runtimeID, coordinator)
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err = json.Unmarshal([]byte(strings.TrimPrefix(environment[0], "CODEX_CONFIG=")), &settings); err != nil {
		t.Fatal(err)
	}
	if settings["features.shell_tool"] != false || settings["features.unified_exec"] != false || settings["features.multi_agent"] != false || settings["model"] != "frozen" {
		t.Fatalf("coordinator feature override ineffective: %+v", settings)
	}
	for _, value := range []string{"CODEX_CONFIG=null", "CODEX_CONFIG=invalid", "PATH=/usr/bin"} {
		if _, err = CoordinatorEnvironment([]string{value}, runtimeID, coordinator); err == nil {
			t.Fatalf("invalid coordination configuration accepted: %s", value)
		}
	}
	ordinary := []string{`CODEX_CONFIG={"features.shell_tool":true}`}
	result, err := CoordinatorEnvironment(ordinary, "codex", false)
	if err != nil || result[0] != ordinary[0] {
		t.Fatalf("ordinary execution was restricted: %v %v", result, err)
	}
}

func TestCoordinatorCatalogRejectsEmptyAndNullModels(t *testing.T) {
	for _, data := range []string{`null`, `{}`, `{"models":[]}`, `{"models":[null]}`, `{"models":[[]]}`} {
		if _, err := coordinatorModelCatalog([]byte(data)); err == nil {
			t.Fatalf("invalid model catalog accepted: %s", data)
		}
	}
}

func TestCoordinatorCatalogRestrictsAllSelectableModelsAndRejectsCorruption(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".codex", CodexCatalogFile)
	original := []byte(`{"models":[{"slug":"first","shell_type":"unified_exec","apply_patch_tool_type":"freeform","context_window":128000},{"slug":"second","shell_type":"shell_command","experimental_supported_tools":["custom"]}]}`)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := PrepareCoordinatorTools(home, "codex", false); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != string(original) {
		t.Fatal("ordinary catalog mutated")
	}
	runtimeID, coordinator := "codex", true
	if err := PrepareCoordinatorTools(home, runtimeID, coordinator); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	var catalog struct{ Models []map[string]any }
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, model := range catalog.Models {
		if model["shell_type"] != "disabled" || model["apply_patch_tool_type"] != nil || len(model["experimental_supported_tools"].([]any)) != 0 {
			t.Fatalf("selectable model still executes: %+v", model)
		}
	}
	if catalog.Models[0]["context_window"] != float64(128000) {
		t.Fatal("coordinator restriction changed unrelated model capacity")
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := PrepareCoordinatorTools(home, runtimeID, coordinator); err == nil {
		t.Fatal("corrupt catalog fell back to unrestrained tools")
	}
	if err := PrepareCoordinatorTools(t.TempDir(), runtimeID, coordinator); err == nil {
		t.Fatal("missing native configuration fell back to unrestrained tools")
	}
}

func TestPrepareCoordinatorToolsRestrictsQwenToReadOnly(t *testing.T) {
	home := t.TempDir()
	qwenDir := filepath.Join(home, ".qwen")
	if err := os.MkdirAll(qwenDir, 0o700); err != nil {
		t.Fatal(err)
	}
	original := []byte(`{"tools":{"approvalMode":"default"},"mcpServers":{"platform":{"httpUrl":"http://127.0.0.1/mcp"}}}`)
	settingsPath := filepath.Join(qwenDir, "settings.json")
	if err := os.WriteFile(settingsPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PrepareCoordinatorTools(home, "qwen", false); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(settingsPath)
	if string(data) != string(original) {
		t.Fatal("ordinary qwen configuration mutated")
	}
	if err := PrepareCoordinatorTools(home, "qwen", true); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(settingsPath)
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	tools := settings["tools"].(map[string]any)
	core := tools["core"].([]any)
	if len(core) != 4 || core[0] != "read_file" || settings["mcpServers"] == nil {
		t.Fatalf("qwen coordinator tools incorrect: %s", data)
	}
	if err := PrepareCoordinatorTools(t.TempDir(), "qwen", true); err == nil {
		t.Fatal("missing qwen settings did not fail")
	}
}
