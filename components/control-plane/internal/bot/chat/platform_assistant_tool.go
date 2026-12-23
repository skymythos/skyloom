package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const platformAssistantDelegateToolName = "platform_assistant_delegate__v1"

type assistantDelegationInput struct {
	Question     string                              `json:"question"`
	DelegationID string                              `json:"delegationId,omitempty"`
	Target       *agentbotv1.PlatformAssistantTarget `json:"target,omitempty"`
}

type assistantDelegationRecorder func(context.Context, Event) error

// platformAssistantTools 只暴露委托，不把取证工具交给 Bot。
// running 回执先持久化才调用助手；报告写入失败不宣称成功，重试仍是只读诊断。
func (w *Worker) platformAssistantTools(turn Turn, record assistantDelegationRecorder) ([]agentruntime.RuntimeTool, error) {
	// 独立平台代理目前没有群发起人的个人付费主体，群执行不能使用平台凭据。
	if hasGroupInstruction(turn.Instructions) {
		return nil, nil
	}
	if w.config.PlatformAssistant == nil {
		return nil, nil
	}
	if record == nil {
		return nil, ErrCapabilityUnavailable
	}
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{platformAssistantToolDefinition()}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return w.executeAssistantDelegation(ctx, turn, record, call)
	}))
}

func (w *Worker) executeAssistantDelegation(ctx context.Context, turn Turn, record assistantDelegationRecorder, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	principal, request, err := newAssistantDelegationRequest(ctx, turn, call)
	if err != nil {
		return nil, err
	}
	if err = recordAssistantDelegation(ctx, record, request.Receipt); err != nil {
		return nil, err
	}
	result, err := w.config.PlatformAssistant.DelegatePlatformAssistant(ctx, principal, request)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		result = request.Receipt
		result.Status, result.Report = "failed", assistantDelegationFailure(err)
		result.Failure = assistantFailureDetails(err)
	}
	if !validAssistantDelegationResult(request.Receipt, result) {
		return nil, ErrRuntimeFailed
	}
	if err = recordAssistantDelegation(ctx, record, result); err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

func newAssistantDelegationRequest(ctx context.Context, turn Turn, call agentruntime.RuntimeToolCall) (identity.Principal, PlatformAssistantDelegationRequest, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID != turn.UserID || call.WorkspaceID != turn.WorkspaceID || call.TurnID != turn.ID || call.Name != platformAssistantDelegateToolName {
		return principal, PlatformAssistantDelegationRequest{}, ErrForbidden
	}
	var input assistantDelegationInput
	if json.Unmarshal(call.Arguments, &input) != nil {
		return principal, PlatformAssistantDelegationRequest{}, errors.Join(ErrInvalid, agentruntime.ErrRuntimeToolInvalidArguments)
	}
	input, err := normalizeAssistantDelegationInput(input)
	if err != nil {
		return principal, PlatformAssistantDelegationRequest{}, err
	}
	id, err := newID("assistant-delegation-")
	if err != nil {
		return principal, PlatformAssistantDelegationRequest{}, err
	}
	receipt := agentbotv1.PlatformAssistantReceipt{DelegationID: id, ParentDelegationID: input.DelegationID, Question: strings.TrimSpace(input.Question), Target: input.Target, Status: "running"}
	if !receipt.Valid() {
		return principal, PlatformAssistantDelegationRequest{}, errors.Join(ErrInvalid, agentruntime.ErrRuntimeToolInvalidArguments)
	}
	return principal, PlatformAssistantDelegationRequest{WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID, TurnID: turn.ID, Receipt: receipt}, nil
}

var supportedAssistantTargetKinds = map[string]bool{
	"task": true, "thread": true, "conversation": true, "project": true,
	"cowork_definition": true, "cowork_run": true, "knowledge_base": true,
	"flow": true, "worknode": true, "skill": true, "mcp": true, "agent": true,
	"environment": true, "observability_run": true, "observability_session": true,
	"knowledge_project": true,
}

// normalizeAssistantDelegationInput 兼容严格模式下填入的空字段及项目 Thread 别名，拦截无效目标类型。
// 原因：Responses 严格模式常将可选字符串填为空值或零对象，而 "project_work_item" 等未知 kind 会导致助手查询工具被鉴权拒绝。
// input → output：
//   - target={kind:"",id:""} → target=nil, nil
//   - target={kind:"project_thread",id:"thread-a"} → target={kind:"thread",id:"thread-a"}, nil
//   - target={kind:"project_work_item",id:"w"} → ErrRuntimeToolInvalidArguments
func normalizeAssistantDelegationInput(input assistantDelegationInput) (assistantDelegationInput, error) {
	if strings.TrimSpace(input.DelegationID) == "" {
		input.DelegationID = ""
	}
	if input.Target == nil {
		return input, nil
	}
	if *input.Target == (agentbotv1.PlatformAssistantTarget{}) {
		input.Target = nil
		return input, nil
	}
	if input.Target.Kind == "project_thread" {
		input.Target.Kind = "thread"
	}
	if !supportedAssistantTargetKinds[input.Target.Kind] {
		return input, errors.Join(ErrInvalid, agentruntime.ErrRuntimeToolInvalidArguments)
	}
	return input, nil
}

func validAssistantDelegationResult(request, result agentbotv1.PlatformAssistantReceipt) bool {
	return result.Valid() && result.DelegationID == request.DelegationID && result.Question == request.Question && result.ParentDelegationID == request.ParentDelegationID && result.Status != "running" && (request.Target == nil || reflect.DeepEqual(request.Target, result.Target))
}

func recordAssistantDelegation(ctx context.Context, record assistantDelegationRecorder, receipt agentbotv1.PlatformAssistantReceipt) error {
	payload, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return record(ctx, Event{Type: EventType(agentbotv1.PlatformAssistantDelegationEventType), Data: payload})
}

func assistantDelegationFailure(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "平台智能助手排查超时，尚未取得完整诊断报告。"
	case errors.Is(err, ErrForbidden):
		return "当前身份或权限已变化，平台智能助手无法继续排查。"
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrConflict):
		return "无法续接该诊断或当前会话状态已变化，请核对资源并发起新委托。"
	case errors.Is(err, ErrCapabilityUnavailable), errors.Is(err, ErrQueryToolUnavailable):
		return "平台智能助手或诊断查询能力当前不可用。"
	default:
		return "平台智能助手未能完成排查，暂时没有可信诊断结论。"
	}
}

func platformAssistantToolDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Kind: agentruntime.RuntimeToolQuery, Name: "platform_assistant_delegate", Version: "v1",
		Description:  "Delegate platform questions and task failure diagnosis to the Platform Assistant. It independently reads authorized task state, observability and Sandbox logs. Present its report; do not diagnose platform failures yourself. Use delegationId from a previous receipt for follow-up; start a new delegation when switching resources. Set target only for persisted platform resources (for example kind=\"thread\" with a threadId, kind=\"project\" with a projectId, or kind=\"task\" with a taskId); omit target and describe uncreated keys such as workItemId in question. Only diagnosis is supported; no repairs, shell commands or task retries.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["question"],"properties":{"question":{"type":"string","minLength":1,"maxLength":8000},"delegationId":{"type":"string","maxLength":200},"target":` + platformAssistantInputTargetSchema + `},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["delegationId","status","question","report"],"properties":{"delegationId":{"type":"string"},"parentDelegationId":{"type":"string"},"status":{"type":"string","enum":["completed","failed"]},"question":{"type":"string"},"report":{"type":"string","maxLength":24576},"target":` + platformAssistantOutputTargetSchema + `,"failure":` + platformAssistantFailureSchema + `},"additionalProperties":false}`),
		Timeout:      100 * time.Second, MaxOutputBytes: 192 << 10,
	}
}

const platformAssistantFailureSchema = `{"type":"object","required":["stage","code"],"properties":{"stage":{"type":"string","minLength":1,"maxLength":64},"code":{"type":"string","minLength":1,"maxLength":64},"traceId":{"type":"string","pattern":"^[a-f0-9]{32}$"}},"additionalProperties":false}`

const platformAssistantInputTargetSchema = `{"type":"object","required":["kind","id"],"properties":{"kind":{"type":"string","maxLength":64,"description":"Supported resource kinds: task, thread (or project_thread), conversation, project, cowork_definition, cowork_run, knowledge_base, flow, worknode, skill, mcp, agent, environment, observability_run, observability_session, knowledge_project. Leave empty only when target is omitted."},"id":{"type":"string","maxLength":256},"workNodeId":{"type":"string","maxLength":256},"attempt":{"type":"integer","minimum":0},"generation":{"type":"integer","minimum":0}},"additionalProperties":false}`

const platformAssistantOutputTargetSchema = `{"type":"object","required":["kind","id"],"properties":{"kind":{"type":"string","minLength":1,"maxLength":64},"id":{"type":"string","minLength":1,"maxLength":256},"workNodeId":{"type":"string","minLength":1,"maxLength":256},"attempt":{"type":"integer","minimum":0},"generation":{"type":"integer","minimum":0}},"additionalProperties":false}`

func (w *Worker) localAssistantDelegationRecorder(turn Turn) assistantDelegationRecorder {
	repository, ok := w.config.Repository.(interface {
		AppendLocalEvent(context.Context, string, string, string, string, Event) error
	})
	if !ok {
		return nil
	}
	return func(ctx context.Context, event Event) error {
		return repository.AppendLocalEvent(ctx, turn.UserID, turn.WorkspaceID, turn.ConversationID, turn.ID, event)
	}
}
