package workspaceagent

import (
	"context"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// restorePersonalModelEndpoint 补齐本地会话 JSON 不携带的私有端点，不重新选择模型或凭据。
// 只有目录仍匹配冻结版本和执行参数时才恢复；目录漂移必须拒绝，不能静默切换地址。
func (r *PlatformModelResolver) restorePersonalModelEndpoint(ctx context.Context, lock ModelLock) (ModelLock, error) {
	if llmgateway.IsPersonalProviderGateway(lock.GatewayID) {
		catalog, ok := r.models.(interface {
			PersonalProviderGateway(context.Context, string) (llmgateway.AvailableGateway, error)
		})
		if !ok {
			return lock, ErrCapabilityUnavailable
		}
		gateway, err := catalog.PersonalProviderGateway(ctx, lock.GatewayID)
		if err != nil {
			return lock, err
		}
		endpoint, err := frozenCatalogModelEndpoint(gateway, lock)
		if err != nil {
			return lock, err
		}
		if lock.BaseURL != "" && lock.BaseURL != endpoint {
			return lock, ErrConflict
		}
		lock.BaseURL = endpoint
		return lock, nil
	}
	if lock.BaseURL != "" || lock.LocalMachineID != "" {
		return lock, nil
	}
	catalog, ok := r.models.(platformSelectableModels)
	if !ok {
		return lock, ErrCapabilityUnavailable
	}
	gateways, err := catalog.ListAvailable(ctx)
	if err != nil {
		return lock, err
	}
	for _, gateway := range gateways {
		if gateway.ID != lock.GatewayID {
			continue
		}
		lock.BaseURL, err = frozenCatalogModelEndpoint(gateway, lock)
		return lock, err
	}
	return lock, ErrNotFound
}

func frozenCatalogModelEndpoint(gateway llmgateway.AvailableGateway, lock ModelLock) (string, error) {
	model, exists := gateway.Models[lock.LogicalModel]
	if !exists || gateway.Revision != lock.GatewayRevision || !matchesFrozenModelEndpoint(model, lock) {
		return "", ErrConflict
	}
	endpoint := gateway.BaseURL
	if model.BaseURL != "" {
		endpoint = model.BaseURL
	}
	return llmgateway.RuntimeBaseURL(endpoint, runnerv1.ModelProtocol(lock.Protocol)), nil
}

func matchesFrozenModelEndpoint(model llmgateway.Model, lock ModelLock) bool {
	if model.ProviderID != lock.ProviderID || model.ModelID != lock.ModelID || model.ContextWindowTokens != lock.ContextWindowTokens || model.MaxOutputTokens != lock.MaxOutputTokens {
		return false
	}
	_, supported := llmgateway.SelectCLIProtocol(model.SupportedProtocols, []string{string(lock.Protocol)})
	return supported
}
