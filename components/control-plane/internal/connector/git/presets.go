package gitconnector

import (
	"context"
	"net/url"
	"strings"
)

// BootstrapDefaults 默认禁用内置公共 Git 站点，保留管理员已保存的配置和凭据关联。
func (r *Registry) BootstrapDefaults(ctx context.Context) error {
	for _, connector := range []Connector{
		{ID: "github-com", Name: "GitHub", Provider: ProviderGitHub, BaseURL: "https://github.com", Enabled: false},
		{ID: "gitlab-com", Name: "GitLab.com", Provider: ProviderGitLab, BaseURL: "https://gitlab.com", Enabled: false},
	} {
		if err := r.Bootstrap(ctx, connector); err != nil {
			return err
		}
	}
	return nil
}

// defaultAPIBaseURL 从已校验的站点地址生成默认 API 地址；显式覆盖由调用方保留。
func defaultAPIBaseURL(provider Provider, base *url.URL) string {
	if provider == ProviderGitHub && canonicalAuthority(base) == "github.com:443" && strings.Trim(base.Path, "/") == "" {
		return "https://api.github.com"
	}
	suffix := "/api/v4"
	if provider == ProviderGitHub {
		suffix = "/api/v3"
	}
	return strings.TrimRight(base.String(), "/") + suffix
}

func connectorAPIURL(provider Provider, base *url.URL, override string) (*url.URL, error) {
	if override == "" {
		override = defaultAPIBaseURL(provider, base)
	}
	return canonicalHTTPSURL(override)
}
