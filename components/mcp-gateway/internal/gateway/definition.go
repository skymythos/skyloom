package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// sameDefinition 固定资产版本的执行映射。仅凭据值允许轮换，目标、工具和文档必须发布新版本。
// Header/Query 名称也属于定义；OAuth 客户端轮换另行撤销旧授权。
func sameDefinition(a, b api.Source) bool {
	x, _ := json.Marshal(withoutSecrets(a))
	y, _ := json.Marshal(withoutSecrets(b))
	return bytes.Equal(x, y)
}

func withoutSecrets(source api.Source) api.Source {
	if source.Transport == "auto" {
		source.Transport = ""
	}
	source.Headers = maps.Clone(source.Headers)
	for key := range source.Headers {
		source.Headers[key] = ""
	}
	source.Query = maps.Clone(source.Query)
	for key := range source.Query {
		source.Query[key] = ""
	}
	if source.Auth.OAuth != nil {
		config := *source.Auth.OAuth
		config.ClientID, config.ClientSecret = "", ""
		source.Auth.OAuth = &config
	}
	return source
}

func (s *Service) revokeChangedOAuth(ctx context.Context, id string, previous api.BindingRequest, next api.Source) error {
	a, b := previous.Source.Auth.OAuth, next.Auth.OAuth
	if a == nil || b == nil || (a.ClientID == b.ClientID && a.ClientSecret == b.ClientSecret) {
		return nil
	}
	sharedID, err := s.oauth.BindingID(ctx, id, previous)
	if err != nil {
		return err
	}
	return s.oauth.Revoke(ctx, sharedID)
}
