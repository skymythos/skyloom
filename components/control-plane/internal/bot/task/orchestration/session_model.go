package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// SendSessionMessageWithModel freezes only the follow-up selection. It cannot
// replace the Sandbox credential, CLI, initial Flow model, or past turn evidence.
func (m *Manager) SendSessionMessageWithModel(ctx context.Context, workspaceID, taskID, workNodeID, userID, sessionID, message string, reference taskcontract.ModelRef, force bool) error {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return err
	}
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || record.WorkspaceID != workspaceID {
		return ErrTaskNotFound
	}
	if userID != record.Request.CreatedByUserID {
		return taskpolicy.ErrForbidden
	}
	if sessionID == "" || reference.GatewayID == "" || reference.Model == "" || record.Model.Source == "local_cli" {
		return fmt.Errorf("%w: 当前执行环境不能使用此平台模型", taskcontract.ErrSessionModelUnavailable)
	}
	if record.Request.PersonalProviderModel {
		selected, authorized, err := m.authorizeFrozenComposerModel(ctx, record, reference)
		if err != nil {
			return err
		}
		return m.sendSessionModelMessage(authorized, route, workspaceID, taskID, workNodeID, userID, sessionID, message, selected, force)
	}
	intent := record.Request
	intent.CreatedByUserID = userID
	intent.ModelRef = llmgateway.ModelRef{GatewayID: reference.GatewayID, Model: reference.Model}
	authorized, err := m.authorizeCreationIntent(ctx, intent)
	if err != nil {
		return err
	}
	// 同一模型的续聊已经过 AuthorizeTaskModel 核对额度；只有跨模型
	// 选择才会混合 Task 的模型归属，需要额外禁止独立月度额度绕过。
	if reference.GatewayID != record.Model.GatewayID || reference.Model != record.Model.Profile {
		principal, _ := iam.PrincipalFromContext(authorized)
		policies, err := m.modelPolicies.ListModelPolicies(authorized, principal, workspaceID)
		if err != nil {
			return taskpolicy.ErrUnavailable
		}
		for _, policy := range policies {
			if (policy.ModelKey == reference.GatewayID+":"+reference.Model || policy.ModelKey == record.Model.GatewayID+":"+record.Model.Profile) && (policy.MonthlyTokenLimit > 0 || policy.MonthlyCostLimitUSD > 0) {
				return fmt.Errorf("%w: 当前或所选模型设置了独立月度额度，暂不支持在同一 Workflow 内切换模型", taskcontract.ErrSessionModelUnavailable)
			}
		}
	}
	// 模型凭据归用户所有；Workspace 仅用于上面的授权与额度校验。
	resolved, err := m.resolveModel(authorized, userID, intent.ModelRef)
	if err != nil {
		return fmt.Errorf("%w: 模型当前不可用", taskcontract.ErrSessionModelUnavailable)
	}
	protocol, compatible := llmgateway.SelectCLIProtocol(resolved.SupportedProtocols, []string{record.Model.Protocol})
	if !compatible {
		return fmt.Errorf("%w: 所选模型不支持当前 CLI 的协议", taskcontract.ErrSessionModelUnavailable)
	}
	resolved.Protocol = protocol
	selected := modelSelection(resolved)
	frozen := record.Model
	if selected.GatewayID != frozen.GatewayID || selected.GatewayRevision != frozen.GatewayRevision || selected.CredentialRevision != frozen.CredentialRevision || selected.CredentialSource != frozen.CredentialSource || selected.ProviderID != frozen.ProviderID || selected.Protocol != frozen.Protocol {
		return fmt.Errorf("%w: 只能选择当前 Sandbox 网关、凭据和协议兼容的模型", taskcontract.ErrSessionModelUnavailable)
	}
	return m.sendSessionModelMessage(authorized, route, workspaceID, taskID, workNodeID, userID, sessionID, message, selected, force)
}

func (m *Manager) sendSessionModelMessage(authorized context.Context, route *route, workspaceID, taskID, workNodeID, userID, sessionID, message string, selected ModelSelection, force bool) error {
	payload, err := runnerModelSelectionJSON(selected)
	if err != nil {
		return err
	}
	command := runnerport.SessionModelMessageCommand{WorkNodeID: workNodeID, Message: message, ModelSelectionJSON: payload, ExpectedSessionID: sessionID, Force: force}
	_, err = route.runner.ApplyCommand(authorized, runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, RequestedByUserID: userID, IdempotencyKey: operationKey("session-model-message", taskID), Command: command})
	if errors.Is(err, runnerport.ErrInvalidRequest) {
		return fmt.Errorf("%w: 当前 Runner 不支持模型切换命令，请更新运行环境", taskcontract.ErrSessionModelUnavailable)
	}
	return mapRunnerPortError(err)
}

// runnerModelSelectionJSON 将控制面模型快照投影为 Runner 的续聊传输合同。
// SupportedProtocols 仅供控制面冻结与准入；Runner 消费已经选定的 Protocol，
// 且严格拒绝未知字段。输入包含两种能力的模型 → 输出保留选定协议及其他冻结字段，
// 省略能力集合；只修改值副本，不改变持久化模型或放宽 Runner 解码。
func runnerModelSelectionJSON(selection ModelSelection) ([]byte, error) {
	selection.SupportedProtocols = nil
	return json.Marshal(selection)
}

// validateTaskModelSource 在接受 Task 前拒绝非平台模型来源。
func validateTaskModelSource(request CreateRequest) error {
	switch request.ModelSource {
	case "", executionmanifest.ModelSourcePlatform:
		return nil
	default:
		return fmt.Errorf("%w: unsupported model source", executioncore.ErrInvalidIntent)
	}
}

func cloneModelSelection(selection ModelSelection) ModelSelection {
	if selection.SupportedProtocols != nil {
		selection.SupportedProtocols = append([]string{}, selection.SupportedProtocols...)
	}
	return selection
}
