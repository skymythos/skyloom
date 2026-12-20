package project

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectPreviewFileRootResolverUsesPreparedSessionScopes(t *testing.T) {
	t.Parallel()
	workspaceRoot := t.TempDir()
	storeRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversations.Open(storeRoot, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	now := time.Now().UTC()
	conversation := api.Conversation{ID: "conversation", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err := store.Prepare(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	resolve := ProjectPreviewFileRootResolver(store, store, NewThreadWorkspace(workspaceRoot), workspaceRoot)
	missing := filepath.Join(workspaceRoot, "sessions", "workspace", "conversation")
	if _, err := resolve(t.Context(), "workspace", "conversation", "inputs"); err == nil {
		t.Fatal("missing session root accepted")
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview created missing root: %v", err)
	}
	if !prepareWorkspaceDirectory(missing, missing, true) {
		t.Fatal("prepare session root")
	}
	root, err := resolve(t.Context(), "workspace", "conversation", "inputs")
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(missing, "inputs"))
	if err != nil {
		t.Fatal(err)
	}
	if root.Name() != want {
		t.Fatalf("scope root = %q", root.Name())
	}
	_ = root.Close()
	if _, err := resolve(t.Context(), "workspace", "conversation", "project"); err == nil {
		t.Fatal("unbound project scope accepted")
	}
	if _, err := resolve(t.Context(), "workspace", "conversation", ".fusion"); err == nil {
		t.Fatal("private scope accepted")
	}
}

func TestProjectPreviewFileRootResolverReadsCleanedThreadArchive(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	thread := preparedThread(t, workspace, seed)
	if err := os.WriteFile(filepath.Join(thread.RootPath, "inputs", "index.html"), []byte("archived HTML"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleaned, err := workspace.Cleanup(t.Context(), thread, true)
	if err != nil {
		t.Fatal(err)
	}
	cleaned.State = api.ThreadCleaned
	store := &threadStoreFixture{threads: map[string]api.Thread{cleaned.ID: cleaned}}
	if err := ThreadAccessGuard(store)(t.Context(), cleaned.WorkspaceID, cleaned.ID); err == nil {
		t.Fatal("cleaned thread still writable")
	}
	resolve := ProjectPreviewFileRootResolver(store, store, workspace, workspace.root)
	root, err := resolve(t.Context(), cleaned.WorkspaceID, cleaned.ID, "inputs")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	content, err := root.ReadFile("index.html")
	if err != nil || string(content) != "archived HTML" {
		t.Fatalf("archived preview content: %q, %v", content, err)
	}
}

func TestProjectPreviewFileRootResolverRejectsStaleSessionDirectory(t *testing.T) {
	t.Parallel()
	workspaceRoot := t.TempDir()
	stale := filepath.Join(workspaceRoot, "sessions", "workspace", "deleted")
	if !prepareWorkspaceDirectory(stale, stale, true) {
		t.Fatal("prepare stale session directory")
	}
	if err := os.WriteFile(filepath.Join(stale, "inputs", "index.html"), []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &threadStoreFixture{threads: map[string]api.Thread{}}
	resolve := ProjectPreviewFileRootResolver(store, store, NewThreadWorkspace(workspaceRoot), workspaceRoot)
	root, err := resolve(t.Context(), "workspace", "deleted", "inputs")
	if root != nil {
		_ = root.Close()
	}
	if root != nil || !errors.Is(err, conversations.ErrNotFound) {
		t.Fatalf("stale directory regained preview access: root=%v err=%v", root, err)
	}
	if _, err := os.Stat(filepath.Join(stale, "inputs", "index.html")); err != nil {
		t.Fatalf("read-only rejection changed stale directory: %v", err)
	}
}
