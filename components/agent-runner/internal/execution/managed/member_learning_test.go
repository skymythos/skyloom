package managed

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func TestMemberRunInjectsOnlyBoundProjectContext(t *testing.T) {
	root := t.TempDir()
	conversationRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversations.Open(conversationRoot, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	for _, project := range []api.Project{
		{ID: "project-a", UserID: "user-1", WorkspaceID: "workspace", Name: "A", RootPath: filepath.Join(root, "project-a"), Instructions: "只属于项目 A 的说明"},
		{ID: "project-b", UserID: "user-1", WorkspaceID: "workspace", Name: "B", RootPath: filepath.Join(root, "project-b"), Instructions: "只属于项目 B 的说明"},
	} {
		if err := os.MkdirAll(project.RootPath, 0o750); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "create-" + project.ID, Value: projectValue(t, project)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: "project-a", IdempotencyKey: "memory-a", Value: projectValue(t, api.ProjectMemory{ID: "memory-a", ProjectID: "project-a", Title: "A 记忆", Content: "项目 A 专属经验"})}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, binding := range []struct{ conversationID, projectID string }{{"conversation-a", "project-a"}, {"conversation-b", "project-b"}} {
		conversation := api.Conversation{ID: binding.conversationID, UserID: "user-1", WorkspaceID: "workspace", ProjectID: binding.projectID, Type: "agent_session", Title: binding.conversationID, RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
		if _, err := store.Prepare(t.Context(), conversation); err != nil {
			t.Fatal(err)
		}
	}
	var inputs []agentbotv1.RunRequest
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input agentbotv1.RunRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		inputs = append(inputs, input)
		_ = json.NewEncoder(w).Encode(agentbotv1.Event{Kind: "message", Text: "成员完成"})
		_ = json.NewEncoder(w).Encode(agentbotv1.Event{Kind: "completed"})
	})
	engine := newTestMemberEngine(NewSupervisorManagedEngine("user-1", root, nil), handler, 7)
	engine.conversations = store
	defer engine.Close()
	run := func(workspaceID, conversationID, memberID string) {
		t.Helper()
		request := managedEngineTestRequest()
		request.WorkspaceID, request.ConversationID, request.SessionID = workspaceID, conversationID, memberID
		request.RuntimeID, request.ActionMode = "codex", "automatic"
		result := runMemberFixture(t, engine, request, filepath.Join(root, "sessions", workspaceID, conversationID), "execution-"+conversationID)
		if result.State != managedrole.StateCompleted {
			t.Fatalf("run %s: %#v", conversationID, result)
		}
	}
	legacy := filepath.Join(root, "sessions", "workspace", "conversation-a", ".agent-home", "members", "member-a", "skills", "learned", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("legacy-learning-must-stay-unloaded"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("workspace", "conversation-a", "member-a")
	raw, err := os.ReadFile(legacy)
	if err != nil || string(raw) != "legacy-learning-must-stay-unloaded" {
		t.Fatalf("legacy files changed: %s %v", raw, err)
	}
	if strings.Contains(inputs[0].Context, "legacy-learning-must-stay-unloaded") {
		t.Fatal("legacy learning injected")
	}

	run("workspace", "conversation-b", "member-b")
	run("workspace-old", "conversation-old", "member-old")
	if !strings.Contains(inputs[0].Context, "只属于项目 A 的说明") || strings.Contains(inputs[0].Context, "项目 A 专属经验") || strings.Contains(inputs[0].Context, "项目 B") {
		t.Fatalf("project A context=%q", inputs[0].Context)
	}
	if !strings.Contains(inputs[1].Context, "只属于项目 B 的说明") || strings.Contains(inputs[1].Context, "项目 A 专属经验") {
		t.Fatalf("project B context=%q", inputs[1].Context)
	}
	if strings.Contains(inputs[2].Context, "项目 A") || strings.Contains(inputs[2].Context, "项目 B") {
		t.Fatalf("legacy workspace context=%q", inputs[2].Context)
	}
	for _, home := range []string{
		filepath.Join(root, "sessions", "workspace", "conversation-a", ".agent-home", "members-memory", "member-a"),
		filepath.Join(root, "sessions", "workspace", "conversation-b", ".agent-home", "members-memory", "member-b"),
	} {
		if info, err := os.Stat(home); err != nil || !info.IsDir() {
			t.Fatalf("private member home %q: %v", home, err)
		}
	}
}
