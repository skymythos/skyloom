package workspaceagent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const AssistantConversationsToolName = "workspace_conversations"

// AssistantConversationListReader 复用个人会话导航查询，保留用户隔离和群执行过滤。
type AssistantConversationListReader interface {
	ListPersonalConversations(context.Context, string, string, ConversationType) ([]Conversation, error)
}

type assistantConversationListInput struct {
	WorkspaceID string           `json:"workspaceId"`
	Type        ConversationType `json:"type,omitempty"`
	Search      string           `json:"search,omitempty"`
	Offset      int              `json:"offset,omitempty"`
	Limit       int              `json:"limit,omitempty"`
}

type assistantConversationSummary struct {
	ID               string           `json:"id"`
	Title            string           `json:"title"`
	Type             ConversationType `json:"type"`
	ProjectID        string           `json:"projectId,omitempty"`
	RunningTurnCount int              `json:"runningTurnCount"`
	UpdatedAt        time.Time        `json:"updatedAt"`
}

type assistantConversationList struct {
	Conversations []assistantConversationSummary `json:"conversations"`
	Count         int                            `json:"count"`
	Total         int                            `json:"total"`
	HasMore       bool                           `json:"hasMore"`
}

// NewAssistantConversationsListQueryTool 创建当前用户在可信 Workspace 中的只读会话列表工具。
// 默认查询 Fusion Bot 会话；type=assistant_chat 查询助手历史。只投影导航元数据，
// 不读取消息正文、模型凭据或本地路径；查询失败不能伪装成空列表或权限不足。
func NewAssistantConversationsListQueryTool(reader AssistantConversationListReader) (QueryToolRegistration, error) {
	if reader == nil {
		return QueryToolRegistration{}, ErrInvalidQueryTool
	}
	return QueryToolRegistration{Definition: QueryToolDefinition{
		Name: AssistantConversationsToolName, Version: "v1",
		Description:  "List the authenticated user's personal conversations in the current Workspace and execution environment, newest first. Defaults to SkyBot conversations (agent_session); use assistant_chat for Platform Assistant history. Search titles and paginate with offset/limit. Returns navigation metadata only, never message content, credentials or local paths. Use this tool when the user asks to see their conversation/session list; no conversation ID is required. Do not infer a permission denial from missing page context or unavailable queries.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{"type":{"type":"string","enum":["agent_session","assistant_chat"]},"search":{"type":"string","maxLength":200},"offset":{"type":"integer","minimum":0,"maximum":10000},"limit":{"type":"integer","minimum":1,"maximum":50}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["conversations","count","total","hasMore"],"properties":{"conversations":{"type":"array","maxItems":50,"items":{"type":"object","required":["id","title","type","runningTurnCount","updatedAt"],"properties":{"id":{"type":"string"},"title":{"type":"string"},"type":{"type":"string","enum":["agent_session","assistant_chat"]},"projectId":{"type":"string"},"runningTurnCount":{"type":"integer","minimum":0},"updatedAt":{"type":"string"}},"additionalProperties":false}},"count":{"type":"integer","minimum":0,"maximum":50},"total":{"type":"integer","minimum":0},"hasMore":{"type":"boolean"}},"additionalProperties":false}`),
		Timeout:      10 * time.Second, MaxOutputBytes: 64 << 10,
	}, Executor: QueryToolExecutorFunc(func(ctx context.Context, call QueryToolCall) (json.RawMessage, error) {
		return executeAssistantConversationList(ctx, reader, call)
	})}, nil
}

func executeAssistantConversationList(ctx context.Context, reader AssistantConversationListReader, call QueryToolCall) (json.RawMessage, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID == "" || !principal.CanAccessWorkspace(call.WorkspaceID) {
		return nil, ErrQueryToolAuthorization
	}
	input, err := assistantConversationListArguments(call)
	if err != nil {
		return nil, err
	}
	values, err := reader.ListPersonalConversations(ctx, principal.SubjectID, call.WorkspaceID, input.Type)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, ErrForbidden) {
		return nil, ErrQueryToolAuthorization
	}
	if err != nil {
		return nil, ErrQueryToolUnavailable
	}
	result, err := projectAssistantConversationList(values, principal.SubjectID, input)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

func assistantConversationListArguments(call QueryToolCall) (assistantConversationListInput, error) {
	var input assistantConversationListInput
	if json.Unmarshal(call.Arguments, &input) != nil || input.WorkspaceID != call.WorkspaceID {
		return input, ErrQueryToolAuthorization
	}
	if input.Type == "" {
		input.Type = ConversationTypeAgentSession
	}
	if input.Limit == 0 {
		input.Limit = 20
	}
	if !input.valid() {
		return input, ErrInvalidQueryTool
	}
	return input, nil
}

func (input assistantConversationListInput) valid() bool {
	return ValidConversationType(input.Type) && utf8.RuneCountInString(input.Search) <= 200 &&
		input.Offset >= 0 && input.Offset <= 10000 && input.Limit >= 1 && input.Limit <= 50
}

func projectAssistantConversationList(values []Conversation, userID string, input assistantConversationListInput) (assistantConversationList, error) {
	filtered := make([]Conversation, 0, len(values))
	search := strings.ToLower(strings.TrimSpace(input.Search))
	for _, value := range values {
		if value.UserID != userID || value.WorkspaceID != input.WorkspaceID {
			return assistantConversationList{}, ErrQueryToolAuthorization
		}
		if value.Type == input.Type && strings.Contains(strings.ToLower(value.Title), search) {
			filtered = append(filtered, value)
		}
	}
	slices.SortFunc(filtered, func(a, b Conversation) int {
		if order := b.UpdatedAt.Compare(a.UpdatedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	start := min(input.Offset, len(filtered))
	end := min(start+input.Limit, len(filtered))
	result := assistantConversationList{Conversations: make([]assistantConversationSummary, 0, end-start), Total: len(filtered), HasMore: end < len(filtered)}
	for _, value := range filtered[start:end] {
		result.Conversations = append(result.Conversations, assistantConversationSummary{
			ID: value.ID, Title: value.Title, Type: value.Type, ProjectID: value.ProjectID,
			RunningTurnCount: value.RunningTurnCount, UpdatedAt: value.UpdatedAt,
		})
	}
	result.Count = len(result.Conversations)
	return result, nil
}
