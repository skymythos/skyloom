package workspaceagent

import (
	"context"
	"fmt"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// resolveWorkflowModel 在提案持久化前按已选位置冻结模型来源。
// 云端沿用本轮模型引用或个人执行的默认模型；存量本机目标不可新执行。
// 解析失败不会创建提案，也不会切换执行位置。
func (resolver *WorkflowProposalTools) resolveWorkflowModel(ctx context.Context, principal iam.Principal, turn Turn, request *taskcontract.CreateRequest) error {
	if request.ExecutionTarget.IsLocal() {
		return ErrExecutionEnvironment
	}
	if request.ModelRef == (taskcontract.ModelRef{}) {
		model := turn.Model
		if model.LocalMachineID != "" || model.GatewayID == "" || llmgateway.IsPersonalProviderGateway(model.GatewayID) {
			if resolver.config.DefaultModel == nil {
				return ErrCapabilityUnavailable
			}
			var err error
			model, err = resolver.config.DefaultModel(ctx)
			if err != nil {
				return fmt.Errorf("resolve platform Workflow model: %w", err)
			}
			if model.LocalMachineID != "" {
				return ErrInvalid
			}
		}
		request.ModelRef = taskcontract.ModelRef{GatewayID: model.GatewayID, Model: model.LogicalModel}
	}
	if !validWorkflowModel(*request) {
		return ErrInvalid
	}
	return nil
}

func validWorkflowModel(request taskcontract.CreateRequest) bool {
	if request.ModelSource == executionmanifest.ModelSourceLocalCLI || llmgateway.IsPersonalProviderGateway(request.ModelRef.GatewayID) {
		return false
	}
	// 保留平台模型提案的审批合同；存量 local_cli 提案不可执行。
	return (request.ModelSource == "" || request.ModelSource == executionmanifest.ModelSourcePlatform) && request.LocalCLI == nil && request.ModelRef.GatewayID != "" && request.ModelRef.Model != "" && strings.TrimSpace(request.ModelRef.GatewayID) == request.ModelRef.GatewayID && strings.TrimSpace(request.ModelRef.Model) == request.ModelRef.Model
}
