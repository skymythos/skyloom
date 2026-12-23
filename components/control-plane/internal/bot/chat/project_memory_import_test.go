package workspaceagent_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

func TestProjectImportPreviewsAndPreservesExistingEntries(t *testing.T) {
	scope := sessiontools.ProjectToolScope{UserID: "alice", WorkspaceID: "workspace", ProjectID: "project", ConversationID: "chat", TurnID: "turn"}
	call := agentruntime.RuntimeToolCall{WorkspaceID: "workspace", TurnID: "turn", SourceCallID: "tool-1", Name: "project_memory_import__v1", Arguments: json.RawMessage(`{"title":"规则","content":"原文"}`)}
	for _, mode := range []string{"confirm", "cancel", "unchanged", "conflict", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			repo := &correctionRepo{}
			if mode == "unchanged" || mode == "conflict" {
				repo.target = api.ProjectMemory{ID: "first", ProjectID: "project", Revision: 1, Title: "规则", Content: "原文"}
				if mode == "conflict" {
					repo.target.Content = "人工修正版"
				}
			}
			asked := false
			ask, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{workspaceagent.StructuredAskUserToolDefinition()}, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, c agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				asked = true
				if !strings.Contains(string(c.Arguments), "规则") || !strings.Contains(string(c.Arguments), "原文") || len(repo.writes) != 0 {
					t.Fatal("导入确认须包含完整预览，并先于写入")
				}
				if mode == "cancel" {
					return json.RawMessage(`{"action":"accept","answers":{"decision":"cancel"}}`), nil
				}
				return json.RawMessage(`{"action":"accept","answers":{"decision":"confirm"}}`), nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			tools, err := workspaceagent.ProjectImportTool(repo, scope, ask[0], func(context.Context) error {
				if mode == "revoked" {
					return workspaceagent.ErrForbidden
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			out, err := tools[0].Execute(t.Context(), call)
			if (err != nil) != (mode == "revoked") || asked != (mode != "unchanged" && mode != "conflict") {
				t.Fatalf("asked=%v err=%v", asked, err)
			}
			if mode == "confirm" {
				if len(repo.writes) != 1 || repo.writes[0].ExpectedRevision != 0 || !strings.Contains(string(out), `"sourceTurnId":"turn"`) {
					t.Fatalf("writes=%v output=%s", repo.writes, out)
				}
			} else if len(repo.writes) != 0 || (mode != "revoked" && !strings.Contains(string(out), mode)) {
				t.Fatalf("writes=%v output=%s", repo.writes, out)
			}
		})
	}
}
