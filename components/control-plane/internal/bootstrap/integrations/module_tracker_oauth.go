package integrations

import (
	"context"
	"os"
	"strings"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	httptrackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/trackerconnector"
)

// TrackerOAuthRedirectEnv 供未注入平台配置的独立调用方兼容旧部署。
const TrackerOAuthRedirectEnv = "FUSION_TRACKER_OAUTH_REDIRECT_URI"

// trackerOAuthSettings 返回注入 tracker 域的 OAuth 配置。
//
// 未注入平台地址解析器时兼容环境变量，缺失时授权不可用。
func TrackerOAuthSettings() trackerconnector.OAuthSettings {
	redirectURI := strings.TrimSpace(os.Getenv(TrackerOAuthRedirectEnv))
	if redirectURI == "" {
		if base := strings.TrimRight(strings.TrimSpace(os.Getenv("FUSION_PUBLIC_BASE_URL")), "/"); base != "" {
			redirectURI = base + httptrackerconnector.OAuthCallbackPath
		}
	}
	return trackerconnector.OAuthSettings{RedirectURI: redirectURI}
}

// trackerOAuthServiceOption 把部署配置转换成 tracker 服务的构造选项。始终应用：
// 即使 callback 地址缺失，也保证 Jira provider 的默认 REST 基地址被注册，
// 使管理端配置与授权状态查询保持可用。
func TrackerOAuthServiceOption(resolvers ...func(context.Context) (string, error)) trackerconnector.ServiceOption {
	settings := TrackerOAuthSettings()
	if len(resolvers) > 0 && resolvers[0] != nil {
		settings.RedirectURI = ""
		settings.ResolveRedirectURI = func(ctx context.Context) (string, error) {
			base, err := resolvers[0](ctx)
			if err != nil || strings.TrimSpace(base) == "" {
				return "", err
			}
			return strings.TrimRight(base, "/") + httptrackerconnector.OAuthCallbackPath, nil
		}
	}
	return trackerconnector.WithOAuthSettings(settings)
}
