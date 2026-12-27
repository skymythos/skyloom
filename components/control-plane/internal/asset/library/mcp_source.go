package assetlibrary

import (
	"fmt"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"gopkg.in/yaml.v3"
)

func validateMCPSourceWithOptions(source api.Source, policy mcpendpoint.Policy, allowEnterpriseConnector bool) error {
	if source.Type == "local_mcp" {
		return validateLocalMCPSource(source)
	}
	if err := validateRemoteMCPSourceFieldsWithOptions(source, policy, allowEnterpriseConnector); err != nil {
		return err
	}
	if err := validateMCPAuthenticationWithOptions(source.Auth, policy, allowEnterpriseConnector); err != nil {
		return err
	}
	if (source.Auth.Type == api.AuthTypeEnterpriseConnector || source.Auth.Type == api.AuthTypeBuiltinEnterpriseIM) && source.Type != "" && source.Type != "remote_mcp" {
		return ErrInvalid
	}
	return validateMCPToolScope(source.AllowedTools)
}

func validateRemoteMCPSourceFieldsWithOptions(source api.Source, policy mcpendpoint.Policy, allowEnterpriseConnector bool) error {
	if source.Command != "" || len(source.Args) != 0 || len(source.Env) != 0 {
		return ErrInvalid
	}
	if err := validateMCPTransport(source); err != nil {
		return err
	}
	if err := validateMCPSourceLocationWithOptions(source, policy, allowEnterpriseConnector); err != nil {
		return err
	}
	return validateMCPCredentialPlacement(source)
}
func validateMCPTransport(source api.Source) error {
	if source.Type == "openapi" && source.Transport != "" {
		return ErrInvalid
	}
	switch source.Transport {
	case "", "auto", "streamable-http", "sse":
		return nil
	default:
		return ErrInvalid
	}
}

// validateMCPCredentialPlacement 保证凭据只出现在与 auth.type 对应的字段中。
// 认证查询参数与请求头互斥，不能借 Header 或 OAuth 字段夹带另一种凭据。
func validateMCPCredentialPlacement(source api.Source) error {
	switch source.Auth.Type {
	case "":
		// 兼容未声明 auth.type 的旧 Header 定义；新 Query 定义必须显式声明 query。
		if len(source.Query) > 0 {
			return ErrInvalid
		}
	case "none", "oauth", api.AuthTypeEnterpriseConnector, api.AuthTypeBuiltinEnterpriseIM:
		if len(source.Headers) > 0 || len(source.Query) > 0 {
			return ErrInvalid
		}
	case "header", "query":
		if (source.Auth.Type == "header") != (len(source.Headers) > 0) ||
			(source.Auth.Type == "query") != (len(source.Query) > 0) {
			return ErrInvalid
		}
	}
	return nil
}

func validateMCPToolScope(tools []string) error {
	if len(tools) > 1000 {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, tool := range tools {
		if strings.TrimSpace(tool) == "" || len(tool) > 256 || strings.Contains(tool, "{{") || seen[tool] {
			return ErrInvalid
		}
		seen[tool] = true
	}
	return nil
}
func validateMCPSourceLocationWithOptions(source api.Source, policy mcpendpoint.Policy, allowEnterpriseConnector bool) error {
	_, builtinIM := api.BuiltinIMProviderFromURL(source.URL)
	if !allowEnterpriseConnector || source.Auth.Type != api.AuthTypeBuiltinEnterpriseIM || !builtinIM {
		if err := validateOptionalMCPEndpoint(source.URL, policy); err != nil {
			return err
		}
	}
	switch source.Type {
	case "", "remote_mcp":
		if source.URL == "" || source.Document != "" || source.DocumentURL != "" {
			return ErrInvalid
		}
		return nil
	case "openapi":
		return validateOpenAPISource(source, policy)
	default:
		return ErrInvalid
	}
}
func validateOptionalMCPEndpoint(endpoint string, policy mcpendpoint.Policy) error {
	if endpoint == "" {
		return nil
	}
	if _, err := policy.Check(endpoint); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return nil
}
func validateOpenAPISource(source api.Source, policy mcpendpoint.Policy) error {
	if (source.Document == "") == (source.DocumentURL == "") {
		return ErrInvalid
	}
	if source.DocumentURL != "" {
		return validateOptionalMCPEndpoint(source.DocumentURL, policy)
	}
	if len(source.Document) > 2<<20 || strings.Contains(source.Document, "{{") {
		return ErrInvalid
	}
	var document map[string]any
	if yaml.Unmarshal([]byte(source.Document), &document) != nil || document["openapi"] == nil {
		return ErrInvalid
	}
	return nil
}
func validateMCPAuthenticationWithOptions(auth api.Authentication, policy mcpendpoint.Policy, allowEnterpriseConnector bool) error {
	switch auth.Type {
	case "", "none", "header", "query":
		if auth.OAuth != nil {
			return ErrInvalid
		}
		return nil
	case "oauth":
		if auth.OAuth == nil {
			return nil
		}
		return validateOAuthConfiguration(*auth.OAuth, policy)
	case api.AuthTypeEnterpriseConnector, api.AuthTypeBuiltinEnterpriseIM:
		if !allowEnterpriseConnector || auth.OAuth != nil {
			return ErrInvalid
		}
		return nil
	default:
		return ErrInvalid
	}
}
func validateOAuthConfiguration(oauth api.OAuthConfig, policy mcpendpoint.Policy) error {
	if oauth.ClientSecret != "" && oauth.ClientID == "" {
		return ErrInvalid
	}
	if len(oauth.ClientID) > 2048 || (strings.Contains(oauth.ClientID, "{{") && validateOAuthSecret(oauth.ClientID) != nil) {
		return ErrInvalid
	}
	if err := validateOAuthSecret(oauth.ClientSecret); err != nil {
		return err
	}
	for _, endpoint := range []string{oauth.AuthorizationURL, oauth.TokenURL} {
		if err := validateOptionalMCPEndpoint(endpoint, policy); err != nil {
			return err
		}
	}
	return validateOAuthScopes(oauth.Scopes)
}
func validateOAuthSecret(secret string) error {
	if len(secret) > 8192 || strings.ContainsAny(secret, "\r\n") {
		return ErrInvalid
	}
	if secret == "" || !strings.Contains(secret, "{{") {
		return nil
	}
	refs := artifacttemplateRefs(secret)
	if len(refs) != 1 || !validMCPTemplateValue(secret) || secret != "{{"+refs[0]+"}}" {
		return ErrInvalid
	}
	return nil
}
func validateOAuthScopes(scopes []string) error {
	if len(scopes) > 64 {
		return ErrInvalid
	}
	for _, scope := range scopes {
		if scope == "" || len(scope) > 256 || strings.Contains(scope, "{{") {
			return ErrInvalid
		}
	}
	return nil
}
