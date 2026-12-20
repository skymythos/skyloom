package conversationworkspace

import (
	"context"
	"net/url"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ResourceGuard 核对持久来源绑定，不提供第二种执行或文件传输路径。
type ResourceGuard interface {
	ValidateConversation(context.Context, iam.Principal, api.Request) error
	ValidateWorkspace(context.Context, iam.Principal, string, url.Values, []byte) error
}

// SetResourceGuard 在装配时设置来源检查；旧绑定不能被当作新云端资源。
func (s *Service) SetResourceGuard(guard ResourceGuard) error {
	if guard == nil {
		return ErrInvalid
	}
	s.guard = guard
	return nil
}
