package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

type enterprisePolicy struct {
	allowed            []string
	denied             []string
	managedCallAllowed bool
}

func (p enterprisePolicy) allows(name string) bool {
	if slices.Contains(p.denied, name) {
		return false
	}
	return allows(p.allowed, name)
}

// enterpriseTools 每次向可信控制面查询，不缓存允许结果，覆盖策略变更前创建的连接。
// 覆盖全部 Marketplace MCP（内置与非内置），由控制面返回资产总开关、允许白名单及显式禁用工具列表。
func (s *Service) enterpriseTools(ctx context.Context, assetID string) (enterprisePolicy, error) {
	return s.requestEnterprisePolicy(ctx, api.BuiltinPolicyRequest{AssetID: assetID})
}

func (s *Service) requestEnterprisePolicy(ctx context.Context, query api.BuiltinPolicyRequest) (enterprisePolicy, error) {
	if s.config.BuiltinURL == "" {
		if query.ManagedCall != nil {
			return enterprisePolicy{}, ErrForbidden
		}
		return enterprisePolicy{}, nil
	}
	endpoint, err := url.Parse(s.config.BuiltinURL)
	if err != nil {
		return enterprisePolicy{}, ErrUpstream
	}
	endpoint.Path = api.BuiltinPolicyPath
	raw, err := json.Marshal(query)
	if err != nil {
		return enterprisePolicy{}, ErrInvalid
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(raw))
	if err != nil {
		return enterprisePolicy{}, ErrUpstream
	}
	request.Header.Set("Authorization", "Bearer "+s.config.ManagementToken)
	request.Header.Set("Content-Type", "application/json")
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 64 << 10}
	defer transport.CloseIdleConnections()
	client := safehttp.NewWithTransport(transport, 5*time.Second, true)
	response, err := client.Do(request)
	if err != nil {
		return enterprisePolicy{}, ErrUpstream
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return enterprisePolicy{}, ErrUpstream
	}
	return decodeEnterprisePolicy(response.Body)
}

func decodeEnterprisePolicy(body io.Reader) (enterprisePolicy, error) {
	var value struct {
		Builtin            *bool           `json:"builtin"`
		Enabled            *bool           `json:"enabled"`
		AllowedTools       json.RawMessage `json:"allowedTools"`
		DeniedTools        json.RawMessage `json:"deniedTools"`
		ManagedCallAllowed *bool           `json:"managedCallAllowed"`
	}
	decoder := json.NewDecoder(io.LimitReader(body, 64<<10))
	if decoder.Decode(&value) != nil || value.Builtin == nil || value.Enabled == nil || value.AllowedTools == nil {
		return enterprisePolicy{}, ErrUpstream
	}
	if decoder.Decode(new(any)) != io.EOF {
		return enterprisePolicy{}, ErrUpstream
	}
	policy, err := parseEnterprisePolicyLists(value.AllowedTools, value.DeniedTools)
	if err != nil {
		return enterprisePolicy{}, err
	}
	if !*value.Enabled {
		return enterprisePolicy{}, ErrForbidden
	}
	policy.managedCallAllowed = value.ManagedCallAllowed != nil && *value.ManagedCallAllowed
	return policy, nil
}

func parseEnterprisePolicyLists(rawAllowed, rawDenied json.RawMessage) (enterprisePolicy, error) {
	var names []string
	if json.Unmarshal(rawAllowed, &names) != nil || !validEnterpriseTools(names) {
		return enterprisePolicy{}, ErrUpstream
	}
	var denied []string
	if trimmed := bytes.TrimSpace(rawDenied); len(trimmed) > 0 && string(trimmed) != "null" {
		if json.Unmarshal(trimmed, &denied) != nil || !validPersonalTools(denied) {
			return enterprisePolicy{}, ErrUpstream
		}
	}
	return enterprisePolicy{allowed: names, denied: denied}, nil
}

func (s *Service) authorizeEnterpriseTool(ctx context.Context, assetID, name string, managedCall *api.ManagedToolCall) error {
	if managedCall != nil && !managedCall.Valid() {
		return ErrInvalid
	}
	policy, err := s.requestEnterprisePolicy(ctx, api.BuiltinPolicyRequest{AssetID: assetID, ManagedCall: managedCall})
	if err != nil {
		return err
	}
	if !policy.allows(name) || (managedCall != nil && !policy.managedCallAllowed) {
		return ErrForbidden
	}
	return nil
}

func validEnterpriseTools(names []string) bool {
	return names == nil || validPersonalTools(names)
}

// validBuiltinURL 限制可信部署配置为控制面的官方预设企业策略端点（兼容历史 /internal/v1/builtin-mcp 前缀配置）。
func validBuiltinURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Opaque == "" &&
		(u.Path == api.BuiltinPolicyPath || u.Path == "/internal/v1/builtin-mcp")
}
