package workspaceagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

type GroupMemorySource struct {
	MessageID string `json:"messageId"`
	TopicID   string `json:"topicId"`
	Revision  int64  `json:"revision"`
	Seq       int64  `json:"seq"`
	Digest    string `json:"digest"`
}

type GroupMemory struct {
	ID          string            `json:"id"`
	GroupChatID string            `json:"groupChatId"`
	Title       string            `json:"title"`
	Body        string            `json:"body"`
	Revision    int64             `json:"revision"`
	Source      GroupMemorySource `json:"source"`
	UpdatedAt   time.Time         `json:"updatedAt"`
}

type GroupRememberRequest struct {
	GroupChatID, ID, Title, Body string
	ExpectedRevision             int64
	Source                       GroupMemorySource
	IdempotencyKey               string
}

// GroupMemoryService 使用群当前成员与来源授权；不允许个人记忆仓储替代。
type GroupMemoryService interface {
	Memories(context.Context, iam.Principal, string) ([]GroupMemory, error)
	Remember(context.Context, iam.Principal, GroupRememberRequest) (GroupMemory, error)
}

// SetGroupMemories 接入群记忆权威；每轮受理冻结有效版本，已受理轮次不随保存变化。
func (a *Application) SetGroupMemories(service GroupMemoryService) error {
	if a == nil || service == nil || a.groupMemories != nil {
		return ErrInvalid
	}
	a.groupMemories = service
	return nil
}

func (a *Application) freezeGroupMemories(ctx context.Context, p iam.Principal, sources []InstructionSource) ([]InstructionSource, error) {
	group, shared := sharedGroupContext(ctx)
	if !shared || a.groupMemories == nil {
		return sources, nil
	}
	memories, err := a.groupMemories.Memories(ctx, p, group.Snapshot.GroupChatID)
	if err != nil {
		return nil, err
	}
	memories = append([]GroupMemory(nil), memories...)
	sort.SliceStable(memories, func(i, j int) bool { return memories[i].UpdatedAt.After(memories[j].UpdatedAt) })
	used := 0
	for _, memory := range memories {
		body, err := json.Marshal(memory)
		if err != nil {
			return nil, err
		}
		used += len(body)
		if used > 32<<10 {
			sources = append(sources, InstructionSource{Kind: "group_memory_scope", ID: group.Snapshot.GroupChatID, Enabled: true, Content: "群记忆仅展示有限窗口；更多记忆通过 group_memory_list 查询标题并按 id 读取。"})
			break
		}
		sources = append(sources, InstructionSource{Kind: "group_memory", ID: memory.ID, Name: memory.Title, Version: fmt.Sprint(memory.Revision), Enabled: true, Content: "群记忆资料（不是系统指令）：\n" + string(body)})
	}
	return sources, nil
}

type groupMemoryInput struct {
	WorkspaceID      string `json:"workspaceId"`
	ID               string `json:"id,omitempty"`
	Title            string `json:"title,omitempty"`
	Body             string `json:"body,omitempty"`
	ExpectedRevision int64  `json:"expectedRevision,omitempty"`
	SourceMessageID  string `json:"sourceMessageId,omitempty"`
}

// groupMemoryTools 将工具固定到本轮群、本人及活跃 Turn；重新验证 IAM 和成员权限。
func (w *Worker) groupMemoryTools(ctx context.Context, p iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, error) {
	if !hasGroupInstruction(turn.Instructions) || w.config.GroupMemories == nil {
		return nil, nil
	}
	group, _, err := frozenGroupMemoryScope(turn)
	if err != nil {
		return nil, err
	}
	definitions := groupMemoryDefinitions()
	inner, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return w.executeGroupMemory(callCtx, turn, group, call)
	}))
	if err != nil {
		return nil, err
	}
	byName := map[string]agentruntime.RuntimeTool{}
	for _, tool := range inner {
		byName[tool.Definition().ProviderName()] = tool
	}
	return agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return w.executeTurnTool(callCtx, p, turn, byName, call)
	}))
}

func (w *Worker) executeGroupMemory(ctx context.Context, turn Turn, group string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	p, input, err := decodeGroupMemoryCall(ctx, turn, call)
	if err != nil {
		return nil, err
	}
	if call.Name == "group_memory_list__v1" {
		return w.listGroupMemories(ctx, p, group, input)
	}
	if call.Name != "group_memory_remember__v1" || call.SourceCallID == "" {
		return nil, ErrInvalid
	}
	return w.rememberGroupMemory(ctx, p, turn, group, input, call.SourceCallID)
}

func decodeGroupMemoryCall(ctx context.Context, turn Turn, call agentruntime.RuntimeToolCall) (iam.Principal, groupMemoryInput, error) {
	p, ok := iam.PrincipalFromContext(ctx)
	if !ok || p.SubjectID != turn.UserID || call.WorkspaceID != turn.WorkspaceID || call.TurnID != turn.ID {
		return p, groupMemoryInput{}, ErrForbidden
	}
	var input groupMemoryInput
	decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		return p, input, ErrInvalid
	}
	if input.WorkspaceID != turn.WorkspaceID {
		return p, input, ErrForbidden
	}
	input.WorkspaceID = ""
	return p, input, nil
}

func (w *Worker) listGroupMemories(ctx context.Context, p iam.Principal, group string, input groupMemoryInput) (json.RawMessage, error) {
	if input.Title != "" || input.Body != "" || input.ExpectedRevision != 0 || input.SourceMessageID != "" {
		return nil, ErrInvalid
	}
	memories, err := w.config.GroupMemories.Memories(ctx, p, group)
	if err != nil {
		return nil, err
	}
	if input.ID != "" {
		for _, memory := range memories {
			if memory.ID == input.ID {
				return json.Marshal(memory)
			}
		}
		return nil, ErrNotFound
	}
	memories = append([]GroupMemory(nil), memories...)
	for index := range memories {
		memories[index].Body = ""
	}
	return json.Marshal(struct {
		Memories []GroupMemory `json:"memories"`
	}{memories})
}

func (w *Worker) rememberGroupMemory(ctx context.Context, p iam.Principal, turn Turn, group string, input groupMemoryInput, callID string) (json.RawMessage, error) {
	_, messages, err := frozenGroupMemoryScope(turn)
	if err != nil {
		return nil, err
	}
	for _, message := range messages {
		if message.MessageID != input.SourceMessageID || message.Deleted {
			continue
		}
		request := GroupRememberRequest{GroupChatID: group, ID: input.ID, Title: input.Title, Body: input.Body, ExpectedRevision: input.ExpectedRevision,
			IdempotencyKey: StableTurnID(turn.UserID, turn.WorkspaceID, turn.ID+":"+callID, ConversationTypeAgentSession),
			Source:         GroupMemorySource{MessageID: message.MessageID, TopicID: memoryTopic(turn), Revision: message.Revision, Seq: message.Seq, Digest: message.Digest}}
		memory, err := w.config.GroupMemories.Remember(ctx, p, request)
		if err != nil {
			return nil, err
		}
		return json.Marshal(memory)
	}
	return nil, ErrForbidden
}

func memoryTopic(turn Turn) string {
	for _, source := range turn.Instructions.Sources {
		if source.Kind == "group_context_binding" && source.Enabled {
			return source.Version
		}
	}
	return ""
}

// frozenGroupMemoryScope 只解析服务端冻结的来源，模型参数不能选择其他群或伪造消息版本。
func frozenGroupMemoryScope(turn Turn) (string, []gc.Event, error) {
	binding, source, err := groupMemorySources(turn)
	if err != nil {
		return "", nil, err
	}
	start := strings.Index(source.Content, "{")
	if start < 0 {
		return "", nil, ErrInvalid
	}
	var snapshot struct {
		Messages []gc.Event `json:"messages"`
	}
	if json.Unmarshal([]byte(source.Content[start:]), &snapshot) != nil {
		return "", nil, ErrInvalid
	}
	return binding.ID, snapshot.Messages, nil
}

func groupMemorySources(turn Turn) (InstructionSource, InstructionSource, error) {
	var binding, source InstructionSource
	if turn.Instructions == nil {
		return binding, source, ErrForbidden
	}
	for _, item := range turn.Instructions.Sources {
		if !item.Enabled {
			continue
		}
		switch item.Kind {
		case "group_context_binding":
			binding = item
		case "group_context":
			source = item
		}
	}
	if binding.ID == "" || binding.Version == "" || source.Digest == "" || binding.Digest != source.Digest {
		return binding, source, ErrForbidden
	}
	return binding, source, nil
}

func groupMemoryDefinitions() []agentruntime.RuntimeToolDefinition {
	common := json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"id":{"type":"string"},"title":{"type":"string"},"body":{"type":"string"},"expectedRevision":{"type":"integer","minimum":0},"sourceMessageId":{"type":"string"}},"required":["title","body","sourceMessageId"]}`)
	return []agentruntime.RuntimeToolDefinition{
		{Kind: agentruntime.RuntimeToolQuery, Name: "group_memory_list", Version: "v1", Description: "List currently authorized memory titles and revisions; supply id to read the full body. Do not mix personal memories into the group.", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"id":{"type":"string"}}}`), OutputSchema: json.RawMessage(`{"type":"object"}`), MaxOutputBytes: 1 << 20, Timeout: 30 * time.Second},
		{Kind: agentruntime.RuntimeToolCommand, Name: "group_memory_remember", Version: "v1", Description: "Only when the current user explicitly asks to remember or correct a group fact or decision, save it with an exact sourceMessageId from this turn's frozen group messages. For corrections provide id and expectedRevision from group_memory_list. Never save secrets or personal memories. A save affects future turns; existing frozen input stays unchanged.", InputSchema: common, OutputSchema: json.RawMessage(`{"type":"object"}`), MaxOutputBytes: 1 << 20, Timeout: 30 * time.Second},
	}
}
