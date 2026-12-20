package runnerv1

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"time"
)

// SessionBinding is the Pod-local handoff from the Runner-owned ACP session
// gateway to the agent-ide sidecar. It is never returned to a browser because
// NativeSessionID and ObserverSocket are privileged data-plane coordinates.
type SessionBinding struct {
	TaskID            string `json:"taskId"`
	WorkNodeID        string `json:"workNodeId"`
	Attempt           int    `json:"attempt"`
	RuntimeGeneration int    `json:"runtimeGeneration"`
	WorkDir           string `json:"workDir"`
	AgentRuntime      string `json:"agentRuntime"`
	ACPSessionID      string `json:"acpSessionId"`
	NativeSessionID   string `json:"nativeSessionId"`
	Ownership         string `json:"ownership"`
	TurnStatus        string `json:"turnStatus"`
	BindingRevision   uint64 `json:"bindingRevision"`
	ObserverSocket    string `json:"observerSocket"`
	// ProviderSocket is the sidecar-visible, policy-filtered native attach
	// endpoint. The Runner-private owner socket is deliberately never mirrored.
	ProviderSocket string `json:"providerSocket,omitempty"`
	// TerminalSocket is a permanently read-only Codex app-server endpoint for
	// the native terminal UI. It never grants turn or filesystem mutations.
	TerminalSocket string    `json:"terminalSocket,omitempty"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

func SessionBindingKey(taskID, workNodeID string, attempt int) string {
	return fmt.Sprintf("%s\x00%s\x00%d", taskID, workNodeID, attempt)
}

func SessionBindingDigest(taskID, workNodeID string, attempt int) string {
	digest := sha256.Sum256([]byte(SessionBindingKey(taskID, workNodeID, attempt)))
	return hex.EncodeToString(digest[:16])
}

func SessionBindingPath(root, taskID, workNodeID string, attempt int) string {
	return filepath.Join(root, "bindings", SessionBindingDigest(taskID, workNodeID, attempt)+".json")
}
