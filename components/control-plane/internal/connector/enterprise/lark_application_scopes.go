package enterpriseconnector

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// ErrApplicationScopeMissing 表示供应商不允许读取应用权限，与租户身份查询缺权限分开反馈。
var ErrApplicationScopeMissing = errors.New("enterprise application scope missing")

const ApplicationInfoScope = "application:application:self_manage"

type larkApplicationScope struct {
	Scope      string   `json:"scope"`
	TokenTypes []string `json:"token_types"`
}

func (a *LarkAdapter) authorizationScopes(ctx context.Context, purpose Purpose) ([]string, error) {
	if isIdentityAuthPurpose(purpose) {
		return a.config.LoginScopes, nil
	}
	if !a.config.UseApplicationScopes {
		return a.config.ContentScopes, nil
	}
	return a.applicationUserScopes(ctx)
}

// CLI 沿用同一企业应用的用户身份权限；不能把 tenant 权限或 Fusion 的旧配置列表传给用户 OAuth。
// 权限来源是供应商应用信息 API 的 scopes/token_types，实际授权以换码返回的 scope 为准。
func (a *LarkAdapter) applicationUserScopes(ctx context.Context) ([]string, error) {
	client := *a.client
	if client.Timeout <= 0 {
		client.Timeout = verificationTimeout
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	verifier := &officialTenantVerifier{client: &client}
	origin := strings.TrimRight(a.config.APIBaseURL, "/")
	token, err := verifier.tenantAccessToken(ctx, origin, a.config.AppID, a.config.AppSecret)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/open-apis/application/v6/applications/"+url.PathEscape(a.config.AppID)+"?lang=zh_cn", nil)
	if err != nil {
		return nil, ErrProviderUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+token)
	var response struct {
		Code *int `json:"code"`
		Data struct {
			App struct {
				Scopes *[]larkApplicationScope `json:"scopes"`
			} `json:"app"`
		} `json:"data"`
	}
	_, err = verifier.readJSON(request, &response)
	if response.Code != nil && *response.Code == providerScopeDeniedCode {
		return nil, ErrApplicationScopeMissing
	}
	if err != nil || response.Code == nil || *response.Code != 0 || response.Data.App.Scopes == nil {
		return nil, ErrProviderUnavailable
	}
	return larkUserScopes(*response.Data.App.Scopes)
}

func larkUserScopes(scopes []larkApplicationScope) ([]string, error) {
	result := []string{"offline_access"}
	for _, scope := range scopes {
		if len(scope.TokenTypes) == 0 {
			return nil, ErrProviderUnavailable
		}
		if !slices.Contains(scope.TokenTypes, "user") {
			continue
		}
		name := strings.TrimSpace(scope.Scope)
		if name == "" || len(strings.Fields(name)) != 1 {
			return nil, ErrProviderUnavailable
		}
		result = append(result, name)
	}
	return uniqueStrings(result), nil
}

func (a *LarkAdapter) mcpAppUserScopes(ctx context.Context) ([]string, error) {
	if a == nil {
		return nil, ErrProviderUnavailable
	}
	if !a.config.UseApplicationScopes {
		return uniqueStrings(a.config.ContentScopes), nil
	}
	return a.applicationUserScopes(ctx)
}
