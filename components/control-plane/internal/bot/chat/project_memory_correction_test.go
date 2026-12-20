package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type correctionRepo struct {
	target api.ProjectMemory
	writes []api.Request
}

func (r *correctionRepo) CallProject(_ context.Context, user string, q api.Request) (json.RawMessage, error) {
	if user != "alice" || q.WorkspaceID != "workspace" || q.ProjectID != "project" {
		return nil, workspaceagent.ErrForbidden
	}
	switch q.Operation {
	case "project.memory.page":
		return json.Marshal(projectmemory.Page{Items: []api.ProjectMemory{r.target}})
	case "project.memory.upsert":
		r.writes = append(r.writes, q)
		if q.ExpectedRevision != r.target.Revision {
			return nil, workspaceagent.ErrConflict
		}
		return q.Value, nil
	}
	return nil, workspaceagent.ErrInvalid
}

func TestProjectCorrectionRequiresHumanAndCurrentRevision(t *testing.T) {
	for _, mode := range []string{"confirm", "cancel", "concurrent-edit", "revoke", "stale", "other-turn"} {
		t.Run(mode, func(t *testing.T) {
			scope := sessiontools.ProjectToolScope{UserID: "alice", WorkspaceID: "workspace", ProjectID: "project", ConversationID: "chat", TurnID: "turn"}
			repo := &correctionRepo{target: api.ProjectMemory{ID: "rule", ProjectID: "project", Revision: 7, Title: "验收", Content: "旧命令"}}
			asked := false
			ask, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{workspaceagent.StructuredAskUserToolDefinition()}, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, c agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				asked = true
				if len(repo.writes) > 0 || !strings.Contains(string(c.Arguments), "旧命令") || !strings.Contains(string(c.Arguments), "新命令") {
					t.Fatalf("bad confirmation %s", c.Arguments)
				}
				if mode == "concurrent-edit" {
					repo.target.Revision++
				}
				if mode == "cancel" {
					return json.RawMessage(`{"action":"accept","answers":{"decision":"cancel"}}`), nil
				}
				return json.RawMessage(`{"action":"accept","answers":{"decision":"confirm"}}`), nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			tools, err := workspaceagent.ProjectCorrectionTool(repo, scope, ask[0], func(context.Context) error {
				if mode == "revoke" {
					return workspaceagent.ErrForbidden
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			call := agentruntime.RuntimeToolCall{Name: "project_memory_correct__v1", SourceCallID: "tool-1", WorkspaceID: "workspace", TurnID: "turn", Arguments: json.RawMessage(`{"id":"rule","expectedRevision":7,"content":"新命令"}`)}
			if mode == "stale" {
				repo.target.Revision++
			}
			if mode == "other-turn" {
				call.TurnID = "other"
			}
			out, err := tools[0].Execute(t.Context(), call)
			switch mode {
			case "confirm":
				if err != nil || len(repo.writes) != 1 || !strings.Contains(string(out), `"sourceTurnId":"turn"`) || repo.writes[0].ExpectedRevision != 7 {
					t.Fatalf("update %s %#v %v", out, repo.writes, err)
				}
			case "cancel":
				if err != nil || !strings.Contains(string(out), "cancelled") || len(repo.writes) != 0 {
					t.Fatalf("cancel %s %v", out, err)
				}
			case "stale", "concurrent-edit":
				if err != nil || !strings.Contains(string(out), "conflict") {
					t.Fatalf("revision conflict: %v", err)
				}
			default:
				if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || len(repo.writes) != 0 {
					t.Fatalf("denied: %v", err)
				}
			}
			if asked != (mode != "stale" && mode != "other-turn") {
				t.Fatalf("unexpected question %v", asked)
			}
		})
	}
}
