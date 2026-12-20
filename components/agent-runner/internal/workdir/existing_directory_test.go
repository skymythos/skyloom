package sandboxprovider

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExistingDirectoryPinsManagedWorkNodeToConversationWorkspace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions", "workspace-a", "conversation-a")
	if err := mkdirAll(root); err != nil {
		t.Fatal(err)
	}
	provider, err := NewExistingDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	sandbox, err := provider.Prepare(t.Context(), Request{TaskID: "task-managed-a", TaskWorkspace: root, StageWorkspaces: map[string]string{"role": root}})
	if err != nil {
		t.Fatal(err)
	}
	if sandbox.WorkDir != root || sandbox.TaskDir != root || sandbox.RuntimeDir != filepath.Join(root, ".fusion", "managed-executions", "task-managed-a") {
		t.Fatalf("Sandbox = %#v", sandbox)
	}
	attempt, err := provider.PrepareAttempt(t.Context(), sandbox, AttemptRequest{WorkNodeID: "role", AttemptID: "attempt-1"})
	if err != nil || attempt != root {
		t.Fatalf("PrepareAttempt() = %q, %v", attempt, err)
	}
}

func TestExistingDirectoryRejectsPathSubstitution(t *testing.T) {
	root := t.TempDir()
	provider, _ := NewExistingDirectory(root)
	if _, err := provider.Prepare(t.Context(), Request{TaskID: "task-managed-a", TaskWorkspace: filepath.Join(root, "other"), StageWorkspaces: map[string]string{"role": root}}); err == nil {
		t.Fatal("Prepare accepted another task workspace")
	}
	if _, err := provider.Prepare(t.Context(), Request{TaskID: "task-managed-a", TaskWorkspace: root, StageWorkspaces: map[string]string{"role": filepath.Join(root, "other")}}); err == nil {
		t.Fatal("Prepare accepted another WorkNode workspace")
	}
}

func mkdirAll(path string) error { return os.MkdirAll(path, 0o750) }
