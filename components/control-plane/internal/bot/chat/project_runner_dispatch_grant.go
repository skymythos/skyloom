package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type runnerDispatchAuthorityProvider interface {
	PrepareRunnerDispatchScope(context.Context, iam.Principal, native.RunRequest, api.Accept) (*native.ProjectDispatchAuthority, error)
	PrepareRunnerDispatchRegistration(context.Context, iam.Principal, native.ProjectDispatchAuthority, string, json.RawMessage) (api.ProjectDispatchRecord, error)
}

func isLocalDispatchTool(name string) bool {
	switch name {
	case native.SessionToolProjectThreadDispatch, native.SessionToolProjectThreadDispatchGet, native.SessionToolProjectThreadDispatchStop:
		return true
	default:
		return false
	}
}

func withoutDispatchTools(names []string) []string {
	result := make([]string, 0, len(names))
	for _, name := range names {
		if !isLocalDispatchTool(name) {
			result = append(result, name)
		}
	}
	return result
}

func (w *Worker) localDispatchAuthority(ctx context.Context, principal iam.Principal, run native.RunRequest, accepted api.Accept, names []string) (*native.ProjectDispatchAuthority, error) {
	if !slices.Contains(names, native.SessionToolProjectThreadDispatch) {
		return nil, nil
	}
	provider, ok := w.config.ProjectTools.(runnerDispatchAuthorityProvider)
	if !ok {
		return nil, nil
	}
	authority, err := provider.PrepareRunnerDispatchScope(ctx, principal, run, accepted)
	if err != nil || authority == nil {
		return authority, err
	}
	if !validLocalDispatchAuthority(*authority, principal, run, accepted) {
		return nil, ErrForbidden
	}
	frozen := *authority
	return &frozen, nil
}

func validLocalDispatchAuthority(authority native.ProjectDispatchAuthority, principal iam.Principal, run native.RunRequest, accepted api.Accept) bool {
	return authority.UserID == principal.SubjectID && authority.WorkspaceID == run.WorkspaceID && authority.ProjectID == accepted.Conversation.ProjectID && authority.ParentConversationID == run.ConversationID && authority.OrganizationID == dispatchOrganization(principal, run.WorkspaceID) && authority.Epoch != 0
}

func runnerDispatchPrepareDefinition() agentruntime.RuntimeToolDefinition {
	for _, definition := range projectThreadDefinitions() {
		if definition.ProviderName() != native.SessionToolProjectThreadDispatch {
			continue
		}
		definition.Name = strings.TrimSuffix(native.SessionDispatchPrepareToolName, "__v1")
		definition.Description = "Prepare a user-authorized project dispatch in the bound scope."
		definition.Scope = agentruntime.RuntimeToolScopeIdentity
		return definition
	}
	return agentruntime.RuntimeToolDefinition{}
}

func (w *Worker) prepareRunnerDispatchRegistration(ctx context.Context, scope sessionAuthorizationScope, principal iam.Principal, authority *native.ProjectDispatchAuthority, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if authority == nil || !w.validRunnerDispatchSession(ctx, scope, call) {
		return nil, ErrForbidden
	}
	if !w.sessionPrincipalAuthorized(ctx, scope) || !w.localProjectPolicyAllowed(ctx, native.SessionToolProjectThreadDispatch) {
		return nil, ErrForbidden
	}
	provider, ok := w.config.ProjectTools.(runnerDispatchAuthorityProvider)
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	record, err := provider.PrepareRunnerDispatchRegistration(iam.WithPrincipal(ctx, principal), principal, *authority, scope.run.TurnID, call.Arguments)
	if err != nil {
		if rejection, ok := dispatchZeroWriteRejection(err); ok {
			return rejection, nil
		}
		return nil, err
	}
	return json.Marshal(record)
}

// dispatchZeroWriteRejection 将已知的零写入参数或能力冲突转为结构化 rejected 结果，避免 MCP 退化为黑盒失败。
// 原因：仓库路径不匹配与模型运行器不兼容均未产生持久派发，返回可修正原因可防止模型误判为副作用未知而拒绝重试。
// 未命中白名单的内部错误仍返回 false，保留原有的错误信息脱敏边界。
// input → output：
//   - *dispatchRepositoryError → ({"status":"rejected","code":"invalid_repository_selection",...}, true)
//   - ErrModelRuntimeUnavailable → ({"status":"rejected","code":"model_runtime_unavailable",...}, true)
//   - 其它错误 → (nil, false)
func dispatchZeroWriteRejection(err error) (json.RawMessage, bool) {
	if rejection, ok := dispatchRepositoryRejection(err); ok {
		return rejection, true
	}
	if errors.Is(err, ErrModelRuntimeUnavailable) {
		return modelRuntimeRejectionJSON(), true
	}
	return nil, false
}

func modelRuntimeRejectionJSON() json.RawMessage {
	return dispatchPayload(struct {
		Status  string `json:"status"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}{
		Status:  "rejected",
		Code:    "model_runtime_unavailable",
		Message: "所选模型与运行器不兼容或缺少所需容量，请检查模型协议和指定的 CLI。派发未登记。",
	})
}

func (w *Worker) validRunnerDispatchSession(ctx context.Context, scope sessionAuthorizationScope, call agentruntime.RuntimeToolCall) bool {
	return scope.lifetime.Err() == nil && ctx.Err() == nil && call.WorkspaceID == scope.run.WorkspaceID &&
		call.TurnID == scope.run.TurnID && w.localInteractionCurrent(scope.subjectID, scope.run, scope.gate) &&
		!scope.gate.blocked() && slices.Contains(scope.names, native.SessionToolProjectThreadDispatch)
}
