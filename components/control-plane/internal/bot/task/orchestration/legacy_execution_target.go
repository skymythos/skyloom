package remotetask

import (
	"bytes"
	"encoding/json"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// localTargetIntent 仅保留历史请求摘要的目标身份；旧绑定不能启动或迁移到云端。
func localTargetIntent(target taskcontract.ExecutionTarget) *taskcontract.ExecutionTarget {
	if !target.IsLocal() {
		return nil
	}
	return &target
}

// retiredLocalRecord 合并独立持久证据，不将缺失 executionTarget 解释成云端迁移。
// localFrozen=true 或仅剩本机模型/工具链 -> true，在云端副作用前拒绝且不改原记录；
// 旧云任务省略目标、nativeToolchain=null 且没有本机证据 -> false，沿用云端恢复。
// 不按 Profile/Provider 名称猜来源；云模型允许用户命名，不能因此误判。
func retiredLocalRecord(record persistedRecord) bool {
	return record.LocalFrozen || hasNativeToolchain(record.NativeToolchain) || retiredLocalRequest(record.Request) ||
		record.Model.Source == executionmanifest.ModelSourceLocalCLI || record.Model.LocalCLI != nil
}

// retiredLocalRequest 在目标、模型选择或能力证据任一仍指向本机时拒绝。
// 判定原始受理记录，不能先清空 FrozenFlow/ExecutionCapabilities 再尝试恢复。
func retiredLocalRequest(request CreateRequest) bool {
	if request.ExecutionTarget.IsLocal() || request.ExecutionTarget.MachineID != "" ||
		request.ModelSource == executionmanifest.ModelSourceLocalCLI || request.LocalCLI != nil ||
		localExecutionCapabilities(request.ExecutionCapabilities) {
		return true
	}
	return request.FrozenFlow != nil && localExecutionCapabilities(request.FrozenFlow.ExecutionCapabilities)
}

func localExecutionCapabilities(snapshot *executionmanifest.ExecutionCapabilitySnapshot) bool {
	return snapshot != nil && (snapshot.TargetKind == executionmanifest.ExecutionTargetMachine ||
		snapshot.Profile.ModelSource == executionmanifest.ModelSourceLocalCLI)
}

func hasNativeToolchain(value json.RawMessage) bool {
	value = bytes.TrimSpace(value)
	return len(value) > 0 && !bytes.Equal(value, []byte("null"))
}

// rejectRetiredLocalExecution 阻止历史本机意图通过云端创建/凭据预检重新受理。
func rejectRetiredLocalExecution(request CreateRequest) error {
	if retiredLocalRequest(request) {
		return executioncore.ErrTargetUnavailable
	}
	return nil
}

func rejectRetiredLocalRecord(record persistedRecord) error {
	if retiredLocalRecord(record) {
		return executioncore.ErrTargetUnavailable
	}
	return nil
}
