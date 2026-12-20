//go:build browser_preview_smoke

package browserpreview

import (
	"context"
	"encoding/json"
	"os/exec"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// TestBrowserPreviewRuntimeSmoke 只作为真实隔离运行时的显式入口；通过公开gRPC准备会话，再走HTTP预览API。
func TestBrowserPreviewRuntimeSmoke(t *testing.T) {
	connection, err := grpc.NewClient("127.0.0.1:8081", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "x-fusion-user-id", "preview-smoke-user", "x-fusion-runtime-generation", "1")
	now := time.Now().UTC()
	conversation := api.Conversation{ID: "preview-smoke-conversation", UserID: "preview-smoke-user", WorkspaceID: "preview-smoke-workspace", Type: "agent_session", Title: "独立浏览器验收", RuntimeID: "codex", AgentBotID: "skybot", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	value, err := json.Marshal(conversation)
	if err != nil {
		t.Fatal(err)
	}
	response, err := api.Call(ctx, connection, api.Request{Operation: "prepare", WorkspaceID: conversation.WorkspaceID, Value: value})
	if err != nil || response.Error != "" {
		t.Fatal(response.Error, err)
	}
	command := exec.CommandContext(t.Context(), "node", "/preview-smoke.mjs")
	output, err := command.CombinedOutput()
	t.Log(string(output))
	if err != nil {
		t.Fatal(err)
	}
}
