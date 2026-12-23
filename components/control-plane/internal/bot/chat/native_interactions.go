package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

const (
	EventPlanUpdated       EventType = "plan.updated"
	EventQuestionRequested EventType = "question.requested"
)

const nativeInteractionPrompt = `For multi-step work you may use skymythos_plan_update to share the complete current plan. Updates carry the complete current plan. Preserve the stable id of every unfinished entry; active plans cannot be cleared or silently dropped. A plan never grants permission. Once activated, keep executing until verified with skymythos_plan_finish, awaiting necessary input, or explicitly blocked. Use skymythos_ask_user when missing user information prevents correct progress. Ask one focused question with optional suggested answers; users can always enter free text. Never request passwords, tokens, private keys, payment credentials or other secrets. After a successful question, platform tools reject further calls for this turn. A native CLI is not forcibly stopped, so end the turn yourself and do not batch any further tool calls with it. The user's answer, decline or cancellation arrives in a subsequent conversation turn. Do not assume an answer or approval. Ordinary conversational questions remain supported. Neither tool authorizes platform actions.`

func newNativeInteractionTools(tracker *designEventTracker) ([]agentruntime.RuntimeTool, error) {
	var mu sync.Mutex
	asked := false
	definitions := []agentruntime.RuntimeToolDefinition{
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_plan_update", Version: "v1", Description: "发布完整当前执行计划，由执行闭环跟踪；保留未完成步骤的 id，执行中不能清空计划。计划不授予权限。", Timeout: 10 * time.Second, MaxOutputBytes: 1024,
			InputSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["entries"],"properties":{"entries":{"type":"array","maxItems":40,"items":{"type":"object","additionalProperties":false,"required":["status","priority"],"properties":{"id":{"type":"string","minLength":1,"maxLength":80,"pattern":"^[A-Za-z0-9_-]+$"},"content":{"type":"string","minLength":1,"maxLength":1000},"status":{"type":"string","enum":["pending","in_progress","completed"]},"priority":{"type":"string","enum":["high","medium","low"]}}}}}}`),
			OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["status"],"properties":{"status":{"type":"string","enum":["updated","rejected"]},"message":{"type":"string"}}}`)},
		nativeAskUserToolDefinition(),
	}
	return agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		lease := tracker.currentLease()
		if asked || call.TurnID != lease.Turn.ID || call.WorkspaceID != lease.Turn.WorkspaceID {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		switch call.Name {
		case agentruntime.NativePlanTool:
			var input struct {
				Entries []struct {
					ID       string `json:"id,omitempty"`
					Content  string `json:"content"`
					Status   string `json:"status"`
					Priority string `json:"priority"`
				} `json:"entries"`
			}
			if json.Unmarshal(call.Arguments, &input) != nil {
				return nil, ErrInvalid
			}
			for _, entry := range input.Entries {
				if strings.TrimSpace(entry.Content) == "" {
					return nil, ErrInvalid
				}
			}
			data, err := json.Marshal(input)
			if err != nil {
				return nil, err
			}
			if err = tracker.appendEvent(ctx, EventPlanUpdated, data); err != nil {
				return nil, err
			}
			return json.RawMessage(`{"status":"updated"}`), nil
		case agentruntime.NativeAskUserTool:
			output, err := executeNativeAskUser(ctx, call, func(eventContext context.Context, data json.RawMessage) error {
				return tracker.appendEvent(eventContext, EventQuestionRequested, data)
			})
			if err != nil {
				return nil, err
			}
			asked = true
			return output, nil
		}
		return nil, agentruntime.ErrRuntimeToolInvocation
	}))
}

// newAssistantQuestionTool 为资源创建语境下的平台助手轮次暴露单次提问工具 skymythos_ask_user__v1（不暴露计划工具）。
func newAssistantQuestionTool(tracker *designEventTracker) ([]agentruntime.RuntimeTool, error) {
	var mu sync.Mutex
	asked := false
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{nativeAskUserToolDefinition()}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		lease := tracker.currentLease()
		if asked || call.Name != agentruntime.NativeAskUserTool || call.TurnID != lease.Turn.ID || call.WorkspaceID != lease.Turn.WorkspaceID {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		output, err := executeNativeAskUser(ctx, call, func(eventContext context.Context, data json.RawMessage) error {
			return tracker.appendEvent(eventContext, EventQuestionRequested, data)
		})
		if err != nil {
			return nil, err
		}
		asked = true
		return output, nil
	}))
}

func nativeAskUserToolDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_ask_user", Version: "v1", Description: "向用户询问一个必要的非敏感问题，可给建议答案。调用成功后本轮平台工具会被拒绝；原生 CLI 需自行结束本轮并等待后续用户答复。不用于权限审批或收集秘密。", Timeout: 10 * time.Second, MaxOutputBytes: 8192,
		InputSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["message"],"properties":{"message":{"type":"string","minLength":1,"maxLength":2000},"options":{"type":"array","maxItems":6,"uniqueItems":true,"items":{"type":"string","minLength":1,"maxLength":200}}}}`),
		OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["status","question"],"properties":{"status":{"const":"awaiting_user"},"question":{"type":"object","required":["id","message"],"properties":{"id":{"type":"string"},"message":{"type":"string"},"options":{"type":"array","items":{"type":"string"}}},"additionalProperties":false}}}`)}
}

// executeNativeAskUser owns the shared, schema-backed question payload and the
// durable event boundary. The caller supplies its execution-store adapter.
func executeNativeAskUser(ctx context.Context, call agentruntime.RuntimeToolCall, appendEvent func(context.Context, json.RawMessage) error) (json.RawMessage, error) {
	if appendEvent == nil {
		return nil, ErrInvalid
	}
	var question agentruntime.NativeQuestion
	if json.Unmarshal(call.Arguments, &question) != nil || strings.TrimSpace(question.Message) == "" {
		return nil, ErrInvalid
	}
	for _, option := range question.Options {
		if strings.TrimSpace(option) == "" {
			return nil, ErrInvalid
		}
	}
	var err error
	question.ID, err = newID("question-")
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(question)
	if err != nil {
		return nil, err
	}
	if err = appendEvent(ctx, data); err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Status   string                      `json:"status"`
		Question agentruntime.NativeQuestion `json:"question"`
	}{"awaiting_user", question})
}
