// Package imtransport 将共享 RPC transport 接到 Gateway 的真实 IM 插件注册表。
package imtransport

import (
	"strings"

	pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway/transport"
	implugins "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins"
	"google.golang.org/grpc"
)

// Register 仅在配置了独立内部监听和认证 token 时调用；不允许匿名接入。
func Register(server *grpc.Server, token string) error {
	registry, err := implugins.NewRegistry()
	if err != nil {
		return err
	}
	service, err := transport.NewServer(strings.TrimSpace(token), registry.Open)
	if err != nil {
		return err
	}
	pb.RegisterIMTransportServiceServer(server, service)
	return nil
}
