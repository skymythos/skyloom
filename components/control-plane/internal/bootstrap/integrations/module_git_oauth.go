package integrations

import (
	"context"
	"strings"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	httpplatformconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/platformconfig"
)

// gitOAuthServiceOption 从持久化平台访问地址生成回调，不采用当前请求的 Host。
func GitOAuthServiceOption(resolveBaseURL func(context.Context) (string, error)) gitconnector.ServiceOption {
	return gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{ResolveRedirectURI: func(ctx context.Context) (string, error) {
		if resolveBaseURL == nil {
			return "", gitconnector.ErrSecretUnavailable
		}
		base, err := resolveBaseURL(ctx)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(base) == "" {
			return "", gitconnector.ErrSecretUnavailable
		}
		return strings.TrimRight(base, "/") + httpplatformconfig.GitOAuthCallbackPath, nil
	}})
}
