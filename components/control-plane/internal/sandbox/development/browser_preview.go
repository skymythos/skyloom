package developmentenvironment

import (
	"context"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// BrowserPreviewEndpoint 仅解析本人指定环境；查询不启动环境，也不延长闲置期限。
func (service *Service) BrowserPreviewEndpoint(ctx context.Context, p identity.Principal, id string) (string, uint64, error) {
	if id == "" {
		return "", 0, ErrInvalid
	}
	record, err := service.owned(ctx, p, id)
	if err != nil {
		return "", 0, err
	}
	return service.recordConversationEndpoint(ctx, record, 0)
}
