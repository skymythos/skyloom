package agentsession

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func TestProjectCoordinatorToolsApplyOnNewLoadAndRoleChange(t *testing.T) {
	for _, runtimeID := range []string{"codex", "claude", "pi"} {
		t.Run(runtimeID, func(t *testing.T) { verifyCoordinatorRuntime(t, runtimeID) })
	}
}

func verifyCoordinatorRuntime(t *testing.T, runtimeID string) {
	t.Helper()
	root := t.TempDir()
	script := filepath.Join(root, "coordinator-fixture.py")
	adapter := strings.Replace(fixture, "assert authenticated; ", "", 1)
	preflight := `import json, os
role=os.environ.get('FUSION_PROJECT_COORDINATOR')=='1'
open(os.path.join(os.getcwd(),'roles'),'a').write(str(role)+'\n')
if role and os.environ.get('CODEX_CONFIG'):
 config=json.loads(os.environ['CODEX_CONFIG'])
 assert config['features.shell_tool'] is False and config['features.unified_exec'] is False and config['features.multi_agent'] is False
 catalog=json.load(open(config['model_catalog_json']))
 assert all(x['shell_type']=='disabled' and x['apply_patch_tool_type'] is None for x in catalog['models'])
if not role and os.environ.get('CODEX_CONFIG'):
 config=json.loads(os.environ['CODEX_CONFIG'])
 assert all(config.get(x) is not False for x in ('features.shell_tool','features.unified_exec','features.multi_agent'))
 catalog=json.load(open(config['model_catalog_json']))
 assert all(x['shell_type']!='disabled' for x in catalog['models'])
`
	guard := "assert not role or " + boolPython(runtimeID != "claude") + " or p['_meta']['claudeCode']['options']['tools']==['Read','Grep','Glob']; "
	adapter = strings.Replace(adapter, "elif method=='session/new': ", "elif method=='session/new': "+guard, 1)
	adapter = strings.Replace(adapter, "elif method=='session/load': ", "elif method=='session/load': "+guard, 1)
	if err := os.WriteFile(script, []byte(preflight+adapter), 0700); err != nil {
		t.Fatal(err)
	}
	config := Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{runtimeID: {"python3", script}}}
	manager, err := newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	input := native.RunRequest{WorkspaceID: "ws", ConversationID: "main", RuntimeID: runtimeID, RuntimeGeneration: 7, ActionMode: "automatic", Prompt: "coordinate", Model: native.Model{ModelID: "model", BaseURL: "https://example.test", APIKey: "fixture", Protocol: "anthropic-messages"}}
	if runtimeID == "codex" {
		input.Model.Protocol = "openai-responses"
	}
	for index, role := range []bool{false, true, true} {
		input.TurnID, input.ProjectCoordinator = []string{"ordinary", "coordinator", "coordinator-again"}[index], role
		assertCoordinatorTurn(t, manager, input)
		roles, err := os.ReadFile(filepath.Join(root, "sessions", "ws", "main", "roles"))
		want := []string{"False\n", "False\nTrue\n", "False\nTrue\n"}[index]
		if err != nil || string(roles) != want {
			t.Fatalf("role=%v did not reuse/restart the expected process: %q %v", role, roles, err)
		}
	}
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	manager, err = newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.Close() }()
	input.TurnID = "restored"
	assertCoordinatorTurn(t, manager, input)
	input.TurnID, input.ProjectCoordinator = "ordinary-again", false
	assertCoordinatorTurn(t, manager, input)
	roles, err := os.ReadFile(filepath.Join(root, "sessions", "ws", "main", "roles"))
	if err != nil || string(roles) != "False\nTrue\nTrue\nFalse\n" {
		t.Fatalf("role transition/recovery skipped restart: %q %v", roles, err)
	}
}

func assertCoordinatorTurn(t *testing.T, manager *Manager, input native.RunRequest) {
	t.Helper()
	var events []native.Event
	if err := manager.Run(t.Context(), "user-1", 7, input, func(event native.Event) error { events = append(events, event); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || events[len(events)-1].Kind != "completed" {
		t.Fatalf("turn failed: %+v", events)
	}
}

func boolPython(value bool) string {
	if value {
		return "True"
	}
	return "False"
}

func TestCoordinatorPermissionGuardOverridesAutomaticOnlyForExecution(t *testing.T) {
	t.Parallel()
	for _, coordinator := range []bool{false, true} {
		for _, kind := range []acp.ToolKind{acp.ToolKindExecute, acp.ToolKindEdit, acp.ToolKindRead, acp.ToolKindOther} {
			client := &client{runtime: &runtime{current: &activeTurn{actionMode: "automatic", projectCoordinator: coordinator}}}
			decision, err := client.RequestPermission(context.Background(), acp.RequestPermissionRequest{
				ToolCall: acp.ToolCallUpdate{Kind: &kind},
				Options:  []acp.PermissionOption{{OptionId: "allow", Kind: acp.PermissionOptionKindAllowOnce}},
			})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(decision.Outcome)
			denied := coordinator && (kind == acp.ToolKindExecute || kind == acp.ToolKindEdit)
			if strings.Contains(string(raw), "cancelled") != denied {
				t.Fatalf("role=%v kind=%s outcome=%s", coordinator, kind, raw)
			}
		}
	}
}
