package development

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	projectworkdir "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestDevelopmentDiagnosticDirectoryUsesOwnedConversation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := agentconversation.Open(filepath.Join(root, "store"), "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	memories, err := recordstest.New(recordstest.Config{Root: filepath.Join(root, "memory")})
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(memories)
	store.SetProjectRootResolver(projectworkdir.DevelopmentProjectRootResolver(root))
	project := api.Project{ID: "project", UserID: "owner", WorkspaceID: "workspace", Name: "诊断项目"}
	value, err := json.Marshal(project)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "create-project", Value: value}); err != nil {
		t.Fatal(err)
	}
	resolve := developmentDiagnosticDirectory(store, root, "owner", 7)
	cwd := filepath.Join(root, "projects", "workspace", project.ID)
	projectTarget := sandboxdiagnostic.Target{Kind: "project", ID: project.ID, WorkspaceID: "workspace", OwnerID: "owner", Generation: 7}
	if actual, err := resolve(t.Context(), projectTarget); err != nil || actual != cwd {
		t.Fatalf("project before conversation directory=%q err=%v", actual, err)
	}
	for _, name := range []string{"owner", "workspace", "generation", "project"} {
		t.Run("project-"+name, func(t *testing.T) {
			invalid := projectTarget
			switch name {
			case "owner":
				invalid.OwnerID = "other"
			case "workspace":
				invalid.WorkspaceID = "other"
			case "generation":
				invalid.Generation--
			case "project":
				invalid.ID = "other"
			}
			if actual, err := resolve(t.Context(), invalid); err == nil || actual != "" {
				t.Fatalf("invalid project scope accepted: cwd=%q err=%v", actual, err)
			}
		})
	}
	now := time.Now().UTC()
	conversation := api.Conversation{ID: "conversation", UserID: "owner", WorkspaceID: "workspace", ProjectID: project.ID, Type: "agent_session", Title: "诊断会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err := store.Prepare(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	target := sandboxdiagnostic.Target{Kind: "development", ID: conversation.ID, WorkspaceID: conversation.WorkspaceID, OwnerID: "owner", Generation: 7}
	if actual, err := resolve(t.Context(), target); err != nil || actual != cwd {
		t.Fatalf("owned conversation directory=%q err=%v", actual, err)
	}
	for _, name := range []string{"kind", "owner", "workspace", "generation", "conversation"} {
		t.Run(name, func(t *testing.T) {
			invalid := target
			switch name {
			case "kind":
				invalid.Kind = "task"
			case "owner":
				invalid.OwnerID = "other"
			case "workspace":
				invalid.WorkspaceID = "other"
			case "generation":
				invalid.Generation--
			case "conversation":
				invalid.ID = "unknown"
			}
			if actual, err := resolve(t.Context(), invalid); err == nil || actual != "" {
				t.Fatalf("invalid development scope accepted: cwd=%q err=%v", actual, err)
			}
		})
	}
	authorize := developmentDiagnosticAuthorization(resolve, "owner")
	if err := authorize(t.Context(), sandboxdiagnostic.Request{UserID: "other", Target: target}); err == nil {
		t.Fatal("foreign diagnostic caller accepted")
	}
	if err := os.Remove(cwd); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(t.Context(), target); err == nil {
		t.Fatal("missing target directory fell back to environment root")
	}
	if _, err := resolve(t.Context(), projectTarget); err == nil {
		t.Fatal("missing project directory fell back to environment root")
	}
	if _, err := os.Stat(cwd); !os.IsNotExist(err) {
		t.Fatal("diagnostic recreated missing conversation workspace")
	}
}
