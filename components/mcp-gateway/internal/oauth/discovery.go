package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type serverMetadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	AuthMethods           []string `json:"token_endpoint_auth_methods_supported"`
	ChallengeMethods      []string `json:"code_challenge_methods_supported"`
}

type resourceMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	Scopes               []string `json:"scopes_supported"`
}

// configure 同时支持 OpenAPI 显式端点和 MCP 受保护资源发现；发现失败绝不退化为无鉴权。
func (m *Manager) configure(ctx context.Context, source api.Source, callback string) (clientConfig, error) {
	if source.Auth.OAuth == nil {
		return clientConfig{}, errors.New("oauth configuration missing")
	}
	config := *source.Auth.OAuth
	metadata, err := m.resolveMetadata(ctx, source, &config)
	if err != nil {
		return clientConfig{}, err
	}
	resource := ""
	if source.Type == "remote_mcp" {
		resource = source.URL
	}
	client := clientConfig{ClientID: config.ClientID, ClientSecret: config.ClientSecret, AuthorizationURL: metadata.AuthorizationEndpoint, TokenURL: metadata.TokenEndpoint, Resource: resource, Scopes: config.Scopes}
	if client.ClientID == "" {
		if err := m.register(ctx, &client, metadata, callback); err != nil {
			return clientConfig{}, err
		}
	}
	method, err := selectAuthMethod(metadata.AuthMethods, client.ClientSecret)
	if err != nil {
		return clientConfig{}, err
	}
	client.AuthMethod = method
	return client, nil
}

func (m *Manager) resolveMetadata(ctx context.Context, source api.Source, config *api.OAuthConfig) (serverMetadata, error) {
	metadata := serverMetadata{AuthorizationEndpoint: config.AuthorizationURL, TokenEndpoint: config.TokenURL}
	if metadata.AuthorizationEndpoint == "" || metadata.TokenEndpoint == "" {
		discovered, scopes, err := m.discover(ctx, source.URL)
		if err != nil {
			return serverMetadata{}, err
		}
		metadata = discovered
		if len(config.Scopes) == 0 {
			config.Scopes = scopes
		}
	}
	if err := m.validateEndpoints(metadata); err != nil {
		return serverMetadata{}, err
	}
	if len(metadata.ChallengeMethods) > 0 && !slices.Contains(metadata.ChallengeMethods, "S256") {
		return serverMetadata{}, errors.New("oauth server does not support S256")
	}
	return metadata, nil
}

func (m *Manager) validateEndpoints(metadata serverMetadata) error {
	for _, endpoint := range []string{metadata.AuthorizationEndpoint, metadata.TokenEndpoint} {
		if err := m.validateURL(endpoint); err != nil {
			return err
		}
	}
	return nil
}

func selectAuthMethod(methods []string, secret string) (string, error) {
	if len(methods) == 0 {
		if secret != "" {
			return "client_secret_basic", nil
		}
		return "none", nil
	}
	if secret != "" {
		for _, method := range []string{"client_secret_basic", "client_secret_post"} {
			if slices.Contains(methods, method) {
				return method, nil
			}
		}
	}
	if slices.Contains(methods, "none") {
		return "none", nil
	}
	return "", errors.New("oauth unsupported token authentication method")
}

func (m *Manager) discover(ctx context.Context, resource string) (serverMetadata, []string, error) {
	protected, challengeScopes, err := m.discoverResource(ctx, resource)
	if err != nil {
		return serverMetadata{}, nil, err
	}
	if protected.Resource != resource || len(protected.AuthorizationServers) == 0 {
		return serverMetadata{}, nil, errors.New("oauth invalid protected resource metadata")
	}
	scopes := protected.Scopes
	if challengeScopes != "" {
		scopes = strings.Fields(challengeScopes)
	}
	var last error
	for _, issuer := range protected.AuthorizationServers {
		metadata, err := m.discoverIssuer(ctx, issuer)
		if err == nil {
			return metadata, scopes, nil
		}
		last = err
	}
	return serverMetadata{}, nil, last
}

var challengeParameter = regexp.MustCompile(`(?i)(resource_metadata|scope)\s*=\s*(?:"((?:[^"\\]|\\.)*)"|([^,\s]+))`)

func (m *Manager) discoverResource(ctx context.Context, resource string) (resourceMetadata, string, error) {
	response, err := m.request(ctx, http.MethodGet, resource, nil, "")
	if err != nil {
		return resourceMetadata{}, "", err
	}
	_ = response.Body.Close()
	metadataURL, scopes := parseChallenge(response.Header.Values("WWW-Authenticate"))
	if metadataURL != "" {
		var result resourceMetadata
		err = m.getJSON(ctx, metadataURL, &result)
		return result, scopes, err
	}
	target, err := url.Parse(resource)
	if err != nil {
		return resourceMetadata{}, "", errors.New("oauth invalid resource URL")
	}
	paths := []string{"/.well-known/oauth-protected-resource" + strings.TrimRight(target.Path, "/"), "/.well-known/oauth-protected-resource"}
	for _, path := range slices.Compact(paths) {
		target.Path, target.RawPath, target.RawQuery, target.Fragment = path, "", "", ""
		var result resourceMetadata
		err = m.getJSON(ctx, target.String(), &result)
		if err == nil {
			return result, scopes, nil
		}
	}
	return resourceMetadata{}, "", err
}

func parseChallenge(headers []string) (string, string) {
	var metadata, scopes string
	for _, header := range headers {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(header)), "bearer ") {
			continue
		}
		for _, match := range challengeParameter.FindAllStringSubmatch(header, -1) {
			value := match[2]
			if value == "" {
				value = match[3]
			}
			if strings.EqualFold(match[1], "resource_metadata") {
				metadata = value
			} else {
				scopes = value
			}
		}
	}
	return metadata, scopes
}

func (m *Manager) discoverIssuer(ctx context.Context, issuer string) (serverMetadata, error) {
	if err := m.validateURL(issuer); err != nil {
		return serverMetadata{}, err
	}
	target, _ := url.Parse(issuer)
	if target.RawQuery != "" || target.Fragment != "" {
		return serverMetadata{}, errors.New("oauth invalid issuer")
	}
	path := strings.TrimRight(target.Path, "/")
	paths := []string{"/.well-known/oauth-authorization-server" + path, "/.well-known/openid-configuration" + path, path + "/.well-known/openid-configuration"}
	var last error
	for _, path := range slices.Compact(paths) {
		target.Path, target.RawPath = path, ""
		var metadata serverMetadata
		last = m.getJSON(ctx, target.String(), &metadata)
		if last != nil {
			continue
		}
		if metadata.Issuer != issuer {
			return serverMetadata{}, errors.New("oauth metadata issuer mismatch")
		}
		return metadata, nil
	}
	return serverMetadata{}, last
}

func (m *Manager) register(ctx context.Context, client *clientConfig, metadata serverMetadata, callback string) error {
	if metadata.RegistrationEndpoint == "" {
		return errors.New("oauth client registration required")
	}
	body, _ := json.Marshal(map[string]any{"client_name": "Fusion MCP Gateway", "redirect_uris": []string{callback}, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "token_endpoint_auth_method": "none"})
	response, err := m.request(ctx, http.MethodPost, metadata.RegistrationEndpoint, strings.NewReader(string(body)), "application/json")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	var registered struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err = decodeResponse(response, &registered); err != nil {
		return err
	}
	if registered.ClientID == "" {
		return errors.New("oauth registration missing client id")
	}
	client.ClientID, client.ClientSecret = registered.ClientID, registered.ClientSecret
	return nil
}

func (m *Manager) validateURL(value string) error {
	target, err := url.Parse(value)
	if err != nil || target.Host == "" || target.User != nil || target.Fragment != "" || (target.Scheme != "https" && target.Scheme != "http") {
		return errors.New("oauth invalid endpoint URL")
	}
	if m.checkURL == nil {
		return errors.New("oauth URL policy missing")
	}
	if err := m.checkURL(value); err != nil {
		return fmt.Errorf("oauth endpoint rejected: %w", err)
	}
	return nil
}

func (m *Manager) request(ctx context.Context, method, target string, body io.Reader, contentType string) (*http.Response, error) {
	if err := m.validateURL(target); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, errors.New("oauth invalid HTTP request")
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	request.Header.Set("Accept", "application/json")
	response, err := m.client.Do(request)
	if err != nil {
		return nil, errors.New("oauth authorization server unavailable")
	}
	return response, nil
}

func (m *Manager) getJSON(ctx context.Context, target string, value any) error {
	response, err := m.request(ctx, http.MethodGet, target, nil, "")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	return decodeResponse(response, value)
}

func decodeResponse(response *http.Response, value any) error {
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("oauth server returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
	if err != nil {
		return errors.New("oauth response read failed")
	}
	if len(body) > 1<<20 {
		return errors.New("oauth response exceeds limit")
	}
	if json.Unmarshal(body, value) != nil {
		return errors.New("oauth invalid JSON response")
	}
	return nil
}
