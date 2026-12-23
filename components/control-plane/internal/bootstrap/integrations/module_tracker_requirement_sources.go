package integrations

import (
	"context"
	"sort"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	identityhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/identity"
)

// trackerRequirementSourceProvider 把 tracker Connector 目录适配成 identity handler 的
// 需求来源端口。它只投影已启用 Connector 的 provider id（去重、排序），地址与凭据
// 都不越过 connector 包边界。
//
// 输入：带已认证 principal 的请求 context（Registry.ListAvailable 由其解析用户）。
// 输出：如 ["linear"]；没有启用的 Connector 时返回空切片。失败原样返回，由 identity
// handler 降级为“不追加”并记录日志。
type trackerRequirementSourceProvider struct{ registry *trackerconnector.Registry }

func (provider trackerRequirementSourceProvider) AvailableRequirementProviders(ctx context.Context) ([]string, error) {
	if provider.registry == nil {
		return nil, nil
	}
	connectors, err := provider.registry.ListAvailable(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(connectors))
	providers := make([]string, 0, len(connectors))
	for _, connector := range connectors {
		id := string(connector.Provider)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		providers = append(providers, id)
	}
	// 目录顺序在不同仓储实现下可能不同；需求来源列表要稳定，便于前端与测试断言。
	sort.Strings(providers)
	return providers, nil
}

// newTrackerRequirementSources 构造 identity handler 的 tracker 目录端口。registry 为
// nil（装配测试未打开存储）时返回 nil 接口，让 handler 走“没有 tracker”的旧行为，
// 避免 typed-nil 指针进入接口后调用 panic。
func NewTrackerRequirementSources(registry *trackerconnector.Registry) identityhttp.TrackerRequirementSources {
	if registry == nil {
		return nil
	}
	return trackerRequirementSourceProvider{registry: registry}
}
