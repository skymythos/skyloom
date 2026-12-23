package chatbridge

import (
	"context"
	"os"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway/transport"
)

// OpenManagedLarkTransport 只切换平台协议宿主，不改变 CP 的身份、绑定与持久队列。
// 开发环境未配置 endpoint 时沿用原插件；配置了 endpoint 后任何错误均返回，
// 不暗中在 CP 重启长连接。Gateway 与 CP 使用相同的内部服务 token。
func OpenManagedLarkTransport(ctx context.Context, config imgateway.AdapterConfig, registryFactory func() (*imgateway.Registry, error)) (imgateway.Adapter, error) {
	endpoint := strings.TrimSpace(os.Getenv("FUSION_IM_TRANSPORT_ENDPOINT"))
	if endpoint != "" {
		return transport.Open(ctx, endpoint, os.Getenv("FUSION_IM_TRANSPORT_TOKEN"), config)
	}
	registry, err := registryFactory()
	if err != nil {
		return nil, err
	}
	return registry.Open(config)
}
