package managed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestMemberNativeRunKeepsLargeFrozenRulesOutOfTaskPrompt(t *testing.T) {
	root := t.TempDir()
	started := make(chan agentbotv1.RunRequest, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input agentbotv1.RunRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		started <- input
		_ = json.NewEncoder(w).Encode(agentbotv1.Event{Kind: "completed"})
	})
	engine := newTestMemberEngine(NewSupervisorManagedEngine("user-1", root, nil), handler, 7)
	defer engine.Close()
	request := managedEngineTestRequest()
	request.RuntimeID, request.ActionMode = "codex", "automatic"
	request.InstructionContext = "冻结个人规则 v5：\n" + strings.Repeat("文", 6000) + "\n冻结项目规则 v8：\n检查测试"
	if err := request.Validate(); err != nil {
		t.Fatalf("large frozen context invalid: %v", err)
	}
	workspace := filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID)
	if _, err := engine.Start(t.Context(), request, workspace); err != nil {
		t.Fatal(err)
	}
	select {
	case input := <-started:
		if input.Prompt != request.Instruction || !strings.HasPrefix(input.Context, request.RolePrompt) || !strings.Contains(input.Context, request.InstructionContext) || strings.Contains(input.Prompt, "冻结个人规则") {
			t.Fatalf("task/context boundary lost: prompt=%q contextBytes=%d", input.Prompt, len(input.Context))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("native member was not started")
	}
	changed := request
	changed.InstructionContext += "已篡改"
	if memberRequestDigest(changed) == memberRequestDigest(request) || nonSecretRequestDigest(changed) == nonSecretRequestDigest(request) {
		t.Fatal("frozen instruction context omitted from retry identity")
	}
}

func TestLegacyManagedFlowIncludesIndependentFrozenInstructionContext(t *testing.T) {
	request := managedEngineTestRequest()
	request.InstructionContext = "冻结个人规则 v5：保持证据"
	stage, err := managedStageRequest("exec-1", "/tmp/ws", "/tmp/rt", "/tmp/att", "/tmp/out", request, nil, managedResolvedModel(request))
	if err != nil {
		t.Fatal(err)
	}
	prompt := stage.Prompt
	if !strings.Contains(prompt, request.InstructionContext) || !strings.Contains(prompt, "## 当前任务\n"+request.Instruction) || strings.Index(prompt, request.InstructionContext) > strings.Index(prompt, "## 当前任务") {
		t.Fatalf("legacy managed flow lost context source or task boundary: %q", prompt)
	}
	tooLarge := request
	tooLarge.InstructionContext = strings.Repeat("文", (128<<10)/3+1)
	if err := tooLarge.Validate(); err == nil {
		t.Fatal("context larger than 128 KiB accepted")
	}
}

func TestEmptyInstructionContextKeepsPreUpgradeRetryDigests(t *testing.T) {
	request := managedEngineTestRequest()
	request.RuntimeID, request.ActionMode = "codex", "automatic"
	memberRaw, _ := json.Marshal(struct{ Agent, Workspace, Conversation, Session, Turn, Release, Digest, Runtime, Instruction, Role, Mode, Model, Protocol, Gateway string }{request.AgentID, request.WorkspaceID, request.ConversationID, request.SessionID, request.TurnID, request.ReleaseID, request.ReleaseDigest, request.RuntimeID, request.Instruction, request.RolePrompt, request.ActionMode, request.Model.ModelID, request.Model.Protocol, request.Model.GatewayID})
	memberSum := sha256.Sum256(memberRaw)
	if memberRequestDigest(request) != hex.EncodeToString(memberSum[:]) {
		t.Fatal("native member retry identity changed for an empty new field")
	}
	profiled := request
	profiled.ProfileDigest = "profile-1"
	profiled.CapabilitySnapshotDigest = "sha256:capability"
	if memberRequestDigest(profiled) == memberRequestDigest(request) {
		t.Fatal("owner profile and capability snapshot did not freeze into the runner identity")
	}
	changed := profiled
	changed.CapabilitySnapshotDigest = "sha256:other"
	if memberRequestDigest(changed) == memberRequestDigest(profiled) {
		t.Fatal("capability snapshot change reused the previous runner identity")
	}
	legacyRaw, _ := json.Marshal(struct {
		InvocationID, WorkspaceID, ConversationID, SessionID, ReleaseID, ReleaseDigest, RolePrompt, Instruction string
	}{request.InvocationID, request.WorkspaceID, request.ConversationID, request.SessionID, request.ReleaseID, request.ReleaseDigest, request.RolePrompt, request.Instruction})
	binding, _ := json.Marshal(struct{ RuntimeID, GatewayID, ModelID string }{request.RuntimeID, request.Model.GatewayID, request.Model.ModelID})
	legacyRaw = append(legacyRaw, binding...)
	legacySum := sha256.Sum256(legacyRaw)
	if nonSecretRequestDigest(request) != hex.EncodeToString(legacySum[:]) {
		t.Fatal("managed execution retry identity changed for an empty new field")
	}
}
