package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type projectCorrection struct {
	ID               string `json:"id"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	Content          string `json:"content"`
}

func projectCorrectionTool(repo projectRepository, scope sessiontools.ProjectToolScope, ask agentruntime.RuntimeTool, authorize func(context.Context) error) ([]agentruntime.RuntimeTool, error) {
	def := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "project_memory_correct", Version: "v1",
		Description:  "用户明确纠正当前项目的约定时，先召回原条目，传入其 ID、revision 和纠正后的完整正文。工具展示新旧内容并等待真人确认。取消后停止。",
		InputSchema:  json.RawMessage(`{"type":"object","required":["id","expectedRevision","content"],"properties":{"id":{"type":"string","minLength":1,"maxLength":200},"expectedRevision":{"type":"integer","minimum":1},"content":{"type":"string","minLength":1,"maxLength":8000}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Interaction: agentruntime.RuntimeInteractionUserQuestion, Timeout: time.Hour, MaxOutputBytes: 256 << 10}
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{def}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		input, err := parseCorrection(scope, call)
		if err != nil {
			return nil, err
		}
		old, err := readCorrectionTarget(ctx, repo, scope, input)
		if err != nil {
			return correctionResult(nil, err)
		}
		body, _ := json.Marshal(input)
		key := fmt.Sprintf("project-correction-%x", sha256.Sum256([]byte(scope.TurnID+"\x00"+string(body))))
		summary := fmt.Sprintf("项目 %s · %s\n\n原内容（版本 %d）\n%s\n\n纠正后的内容\n%s", scope.ProjectID, old.Title, old.Revision, old.Content, input.Content)
		ok, err := ConfirmRuntimeOperation(ctx, ask, call, key, summary)
		if err != nil {
			return nil, err
		}
		if !ok {
			return json.RawMessage(`{"status":"cancelled"}`), nil
		}
		if err = authorize(ctx); err != nil {
			return nil, err
		}
		memory := api.ProjectMemory{ID: old.ID, ProjectID: scope.ProjectID, Title: old.Title, Content: input.Content, SourceConversationID: scope.ConversationID, SourceTurnID: scope.TurnID}
		request := api.Request{Operation: "project.memory.upsert", WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ExpectedRevision: old.Revision, IdempotencyKey: key}
		request.Value, _ = json.Marshal(memory)
		result, err := repo.CallProject(ctx, scope.UserID, request)
		return correctionResult(result, err)
	}))
}

func readCorrectionTarget(ctx context.Context, repo projectRepository, scope sessiontools.ProjectToolScope, input projectCorrection) (api.ProjectMemory, error) {
	query, _ := json.Marshal(projectmemory.PageQuery{ID: input.ID, Size: 1, State: "enabled"})
	request := api.Request{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, Operation: "project.memory.page", Value: query}
	data, err := repo.CallProject(ctx, scope.UserID, request)
	if err != nil {
		return api.ProjectMemory{}, err
	}
	var page projectmemory.Page
	if json.Unmarshal(data, &page) != nil {
		return api.ProjectMemory{}, ErrAgentServerUnavailable
	}
	if len(page.Items) != 1 {
		return api.ProjectMemory{}, ErrNotFound
	}
	old := page.Items[0]
	if old.ID != input.ID || old.ProjectID != scope.ProjectID || old.Disabled || old.SourceStatus == "unavailable" {
		return api.ProjectMemory{}, ErrForbidden
	}
	if old.Revision != input.ExpectedRevision {
		return api.ProjectMemory{}, ErrConflict
	}
	return old, nil
}

func parseCorrection(scope sessiontools.ProjectToolScope, call agentruntime.RuntimeToolCall) (projectCorrection, error) {
	var input projectCorrection
	if call.TurnID != scope.TurnID || call.WorkspaceID != scope.WorkspaceID || call.SourceCallID == "" {
		return input, ErrForbidden
	}
	if json.Unmarshal(call.Arguments, &input) != nil || input.ExpectedRevision == 0 || input.ID == "" || strings.TrimSpace(input.Content) == "" {
		return input, ErrInvalid
	}
	return input, nil
}
func correctionResult(result json.RawMessage, err error) (json.RawMessage, error) {
	if !errors.Is(err, ErrConflict) {
		return result, err
	}
	return json.RawMessage(`{"status":"conflict","message":"原条目版本已变，请重新召回并向用户展示最新差异后再确认。"}`), nil
}
