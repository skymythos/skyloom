package workspaceagent_test

import (
	"crypto/sha256"
	"encoding/hex"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	task "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
	"strings"
	"testing"
)

func TestTaskWorkspaceReferencesKeepCapturedBytesAndVersion(t *testing.T) {
	scope := task.Scope{WorkspaceID: "w", TaskID: "task", WorkNodeID: "code", Attempt: 2, ExecutionGeneration: 3, RuntimeGeneration: 4, SessionID: "session"}
	digest := sha256.Sum256([]byte("captured text"))
	ref := task.Reference{Target: scope, Area: "code", Path: "main.go", Revision: strings.Repeat("a", 64), Content: "captured text", SHA256: hex.EncodeToString(digest[:]), UseSnapshot: true}
	result := native.ComposerRuntime{Instructions: "existing documents"}
	if err := workspaceagent.AppendWorkspaceReferences(&result, "w", &native.ComposerSelection{WorkspaceReferences: []task.Reference{ref}}); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"existing documents", "captured text", `"workNodeId":"code"`, `"useSnapshot":true`, `"attempt":2`} {
		if !strings.Contains(result.Instructions, expected) {
			t.Fatalf("missing %s in %s", expected, result.Instructions)
		}
	}
	if err := workspaceagent.AppendWorkspaceReferences(&result, "foreign", &native.ComposerSelection{WorkspaceReferences: []task.Reference{ref}}); err == nil {
		t.Fatal("foreign workspace accepted")
	}
	ref.Content = "different"
	if err := workspaceagent.AppendWorkspaceReferences(&result, "w", &native.ComposerSelection{WorkspaceReferences: []task.Reference{ref}}); err == nil {
		t.Fatal("digest mismatch accepted")
	}
	if err := workspaceagent.AppendWorkspaceReferences(&result, "w", &native.ComposerSelection{}); err != nil {
		t.Fatal(err)
	}
}
