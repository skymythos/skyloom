package remotetask

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"strings"
	"testing"

	contract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	task "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

func TestTaskReferencesCannotRetargetAcrossStageOrGeneration(t *testing.T) {
	scope := task.Scope{WorkspaceID: "w", TaskID: "task", WorkNodeID: "code", Attempt: 2, ExecutionGeneration: 3, RuntimeGeneration: 4, SessionID: "session"}
	digest := sha256.Sum256([]byte("selected"))
	ref := task.Reference{Target: scope, Area: "inputs", Path: "requirements.md", Revision: strings.Repeat("a", 64), Content: "selected", SHA256: hex.EncodeToString(digest[:])}
	message := contract.SessionComposerMessage{WorkspaceID: scope.WorkspaceID, TaskID: scope.TaskID, WorkNodeID: scope.WorkNodeID, SessionID: scope.SessionID, ExpectedAttempt: 2, ExpectedExecutionGeneration: 3, ExpectedRuntimeGeneration: 4, Composer: &native.ComposerSelection{WorkspaceReferences: []task.Reference{ref}}}
	if !validTaskWorkspaceReferences(message) {
		t.Fatal("exact binding rejected")
	}
	message.WorkNodeID = "other"
	if validTaskWorkspaceReferences(message) {
		t.Fatal("reference rebound to different stage")
	}
	message.WorkNodeID = scope.WorkNodeID
	message.ExpectedExecutionGeneration = math.MaxUint64
	if validTaskWorkspaceReferences(message) {
		t.Fatal("overflow accepted")
	}
	message.Composer = nil
	if !validTaskWorkspaceReferences(message) {
		t.Fatal("legacy empty composer rejected")
	}
}
