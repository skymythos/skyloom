package application

import (
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// workflowPlannerForRequest 只解析云端模型的中央 Planner；旧 local_cli 来源明确不可用。
func workflowPlannerForRequest(platform *flowplanner.Service, request remotetask.CreateRequest) (*flowplanner.Service, string, error) {
	if platform == nil {
		return nil, "", flowplanner.ErrInvalidConfig
	}
	switch request.ModelSource {
	case "", executionmanifest.ModelSourcePlatform:
		if request.LocalCLI != nil {
			return nil, "", executioncore.ErrInvalidIntent
		}
		return platform, request.ModelRef.Model, nil
	case executionmanifest.ModelSourceLocalCLI:
		return nil, "", executioncore.ErrTargetUnavailable
	default:
		return nil, "", executioncore.ErrInvalidIntent
	}
}
