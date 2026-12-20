package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type projectImportEntry struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

func projectImportTool(repo projectRepository, scope sessiontools.ProjectToolScope, ask agentruntime.RuntimeTool, authorize func(context.Context) error) ([]agentruntime.RuntimeTool, error) {
	def := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "project_memory_import", Version: "v1",
		Description:  "从用户提供的文本中逐条导入当前项目约定。每条展示完整正文并等待真人确认。已有同名不同内容时请使用纠正工具。",
		InputSchema:  json.RawMessage(`{"type":"object","required":["title","content"],"properties":{"title":{"type":"string","minLength":1,"maxLength":200},"content":{"type":"string","minLength":1,"maxLength":2000}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Interaction: agentruntime.RuntimeInteractionUserQuestion, Timeout: time.Hour, MaxOutputBytes: 256 << 10}
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{def}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if call.TurnID != scope.TurnID || call.WorkspaceID != scope.WorkspaceID || call.SourceCallID == "" {
			return nil, ErrForbidden
		}
		var input projectImportEntry
		if err := json.Unmarshal(call.Arguments, &input); err != nil {
			return nil, ErrInvalid
		}
		input.Title, input.Content = strings.TrimSpace(input.Title), strings.TrimSpace(input.Content)
		if input.Title == "" || utf8.RuneCountInString(input.Title) > 200 || input.Content == "" || utf8.RuneCountInString(input.Content) > 2000 || len(input.Content)+len(input.Title) > 3200 {
			return nil, ErrInvalid
		}
		return importProjectEntry(ctx, repo, scope, ask, authorize, call, input)
	}))
}

func importProjectEntry(ctx context.Context, repo projectRepository, scope sessiontools.ProjectToolScope, ask agentruntime.RuntimeTool, authorize func(context.Context) error, call agentruntime.RuntimeToolCall, input projectImportEntry) (json.RawMessage, error) {
	existing, err := existingProjectImport(ctx, repo, scope, input.Title)
	if err != nil {
		return correctionResult(nil, err)
	}
	if existing.ID != "" {
		if existing.Content != input.Content || existing.Disabled || existing.SourceStatus == "unavailable" {
			return json.RawMessage(`{"status":"conflict","message":"已有同名记忆，请召回并核对当前版本后纠正。"}`), nil
		}
		return json.Marshal(map[string]any{"status": "unchanged", "id": existing.ID, "revision": existing.Revision})
	}
	id := fmt.Sprintf("import-%x", sha256.Sum256([]byte(strings.Join([]string{scope.UserID, scope.WorkspaceID, scope.ProjectID, input.Title}, "\x00"))))
	key := fmt.Sprintf("import-%x", sha256.Sum256([]byte(scope.TurnID+"\x00"+id+"\x00"+input.Content)))
	ok, err := ConfirmRuntimeOperation(ctx, ask, call, key, fmt.Sprintf("导入项目 %s 的记忆\n\n%s\n%s", scope.ProjectID, input.Title, input.Content))
	if err != nil {
		return nil, err
	}
	if !ok {
		return json.RawMessage(`{"status":"cancelled"}`), nil
	}
	if err = authorize(ctx); err != nil {
		return nil, err
	}
	value, _ := json.Marshal(api.ProjectMemory{ID: id, ProjectID: scope.ProjectID, Title: input.Title, Content: input.Content, SourceConversationID: scope.ConversationID, SourceTurnID: scope.TurnID})
	raw, err := repo.CallProject(ctx, scope.UserID, api.Request{Operation: "project.memory.upsert", WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, IdempotencyKey: key, Value: value})
	return correctionResult(raw, err)
}

func existingProjectImport(ctx context.Context, repo projectRepository, scope sessiontools.ProjectToolScope, title string) (api.ProjectMemory, error) {
	var found api.ProjectMemory
	q := projectmemory.PageQuery{Query: title, State: "all", Size: 100}
	for {
		v, _ := json.Marshal(q)
		raw, err := repo.CallProject(ctx, scope.UserID, api.Request{Operation: "project.memory.page", WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, Value: v})
		if err != nil {
			return found, err
		}
		var page projectmemory.Page
		if json.Unmarshal(raw, &page) != nil {
			return found, ErrAgentServerUnavailable
		}
		found, err = matchProjectImport(page.Items, found, scope.ProjectID, title)
		if err != nil {
			return found, err
		}
		if page.NextCursor == "" {
			return found, nil
		}
		if page.NextCursor == q.Cursor {
			return found, ErrAgentServerUnavailable
		}
		q.Cursor = page.NextCursor
	}
}

func matchProjectImport(items []api.ProjectMemory, found api.ProjectMemory, projectID, title string) (api.ProjectMemory, error) {
	for _, m := range items {
		if m.Title != title {
			continue
		}
		if m.ProjectID != projectID || found.ID != "" {
			return found, ErrConflict
		}
		found = m
	}
	return found, nil
}
