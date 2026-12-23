package assistant

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestAssistantQueryToolsExposeSandboxLogsAlongsidePageState(t *testing.T) {
	t.Parallel()
	conversations, err := workspaceagent.New(chattest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	registry, authorizer, err := NewQueryTools(&PageResourceQuery{}, conversations)
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "u", WorkspaceIDs: []string{"workspace-a"}})
	tools, err := registry.ResolveForTurn(ctx, authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "t", WorkspaceID: "workspace-a"})
	if err != nil || len(tools) != 3 {
		t.Fatalf("registered tools = %#v, %v", tools, err)
	}
	seen := map[string]bool{}
	for _, tool := range tools {
		seen[tool.Definition().Name] = true
	}
	if !seen[workspaceagent.AssistantTaskLogsToolName] || !seen[workspaceagent.AssistantPageResourceToolName] {
		t.Fatalf("state/log tools missing: %#v", seen)
	}
	if _, _, err := NewQueryTools(nil, conversations); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
		t.Fatalf("nil query = %v", err)
	}
	if _, _, err := NewQueryTools(&PageResourceQuery{}, nil); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
		t.Fatalf("nil conversations = %v", err)
	}
	if _, _, err := NewQueryTools(&PageResourceQuery{}, conversations, workspaceagent.QueryToolRegistration{}); err == nil {
		t.Fatal("invalid base registration accepted")
	}
}

func TestAssistantQueryToolsExposeConversationList(t *testing.T) {
	t.Parallel()
	conversations, err := workspaceagent.New(chattest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	registry, authorizer, err := NewQueryTools(&PageResourceQuery{}, conversations)
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "u", WorkspaceIDs: []string{"workspace-a"}})
	tools, err := registry.ResolveForTurn(ctx, authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "t", WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().Name != "workspace_conversations" {
			continue
		}
		runtimeTools, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{QueryTools: []workspaceagent.AuthorizedQueryTool{tool}})
		if err != nil {
			t.Fatal(err)
		}
		output, err := runtimeTools[0].Execute(ctx, agentruntime.RuntimeToolCall{
			TurnID: "t", WorkspaceID: "workspace-a", Name: "workspace_conversations__v1", Arguments: json.RawMessage(`{}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Conversations []json.RawMessage `json:"conversations"`
			Count         int               `json:"count"`
		}
		if json.Unmarshal(output, &result) != nil || result.Conversations == nil || len(result.Conversations) != 0 || result.Count != 0 {
			t.Fatalf("empty conversation list = %s", output)
		}
		return
	}
	t.Fatal("assistant cannot query the user's conversation list: workspace_conversations is not exposed")
}
