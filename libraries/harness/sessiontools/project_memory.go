package sessiontools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var (
	// ErrProjectToolInvalid 表示不合法的本地项目工具输入，不包含存储错误。
	ErrProjectToolInvalid = errors.New("invalid project tool input")
	// ErrProjectToolResponse 表示权威存储返回了无法解析的项目数据。
	ErrProjectToolResponse = errors.New("invalid project tool response")
)

// ProjectToolScope 由可信会话冻结；模型参数不能选择用户、项目或来源。
type ProjectToolScope struct {
	UserID         string
	WorkspaceID    string
	ProjectID      string
	ConversationID string
	TurnID         string
}

func (scope ProjectToolScope) valid() bool {
	return scope.UserID != "" && scope.WorkspaceID != "" && scope.ProjectID != "" && scope.ConversationID != "" && scope.TurnID != ""
}

type projectMemoryInput struct {
	Query   string `json:"query"`
	Title   string `json:"title"`
	Content string `json:"content"`
}

// ProjectMemory 保持跨轮次稳定记忆身份和追加规则；实际授权由调用方在执行前检查。
// call 只能转到该会话的权威 Project Store，不允许以错误或空结果回退至另一存储。
func ProjectMemory(ctx context.Context, call func(context.Context, string, api.Request) (json.RawMessage, error), scope ProjectToolScope, name string, raw json.RawMessage) (json.RawMessage, error) {
	if call == nil || !scope.valid() {
		return nil, ErrProjectToolInvalid
	}
	input, query, err := parseProjectMemory(name, raw)
	if err != nil {
		return nil, err
	}
	value, err := call(ctx, scope.UserID, api.Request{Operation: "project.memory.recall", WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, Value: projectJSON(query)})
	if err != nil {
		return nil, err
	}
	var memories []api.ProjectMemory
	if json.Unmarshal(value, &memories) != nil {
		return nil, ErrProjectToolResponse
	}
	if name == native.SessionToolProjectMemoryRecall {
		return json.Marshal(map[string]any{"items": memories})
	}
	for _, memory := range memories {
		if memory.Title == input.Title && memory.Content == input.Content {
			return json.Marshal(memory)
		}
	}
	key := "remember-" + projectMemoryDigest(scope.TurnID, input.Title+"\n"+input.Content)
	id := projectMemoryID(scope, projectMemoryDigest(input.Title, input.Content))
	memory := api.ProjectMemory{ID: id, ProjectID: scope.ProjectID, Title: input.Title, Content: input.Content, SourceConversationID: scope.ConversationID, SourceTurnID: scope.TurnID}
	return call(ctx, scope.UserID, api.Request{Operation: "project.memory.upsert", WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, IdempotencyKey: key, Value: projectJSON(memory)})
}

func parseProjectMemory(name string, raw json.RawMessage) (projectMemoryInput, api.ProjectMemoryRecallRequest, error) {
	var input projectMemoryInput
	if name != native.SessionToolProjectMemoryRecall && name != native.SessionToolProjectMemoryRemember || json.Unmarshal(raw, &input) != nil {
		return input, api.ProjectMemoryRecallRequest{}, ErrProjectToolInvalid
	}
	input.Title, input.Content = strings.TrimSpace(input.Title), strings.TrimSpace(input.Content)
	if name == native.SessionToolProjectMemoryRemember {
		if input.Title == "" || input.Content == "" || len(input.Content) > 32<<10 {
			return input, api.ProjectMemoryRecallRequest{}, ErrProjectToolInvalid
		}
		return input, api.ProjectMemoryRecallRequest{ExactTitle: input.Title, ExactContent: input.Content}, nil
	}
	return input, api.ProjectMemoryRecallRequest{Query: input.Query}, nil
}

func projectMemoryDigest(base, content string) string {
	hash := sha256.Sum256([]byte(base + "\x00project:" + content))
	return hex.EncodeToString(hash[:])
}

func projectMemoryID(scope ProjectToolScope, key string) string {
	hash := sha256.Sum256([]byte(strings.Join([]string{scope.UserID, scope.WorkspaceID, scope.ProjectID, key}, "\x00")))
	return "project-" + hex.EncodeToString(hash[:16])
}

func projectJSON(value any) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}
