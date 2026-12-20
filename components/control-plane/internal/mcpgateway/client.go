// Package mcpgateway 提供独立 MCP Gateway 的内部管理客户端。
package mcpgateway

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const maxBody = 4 << 20

type bindingPurposeKey struct{}

func WithBindingPurpose(ctx context.Context, purpose string) context.Context {
	if strings.TrimSpace(purpose) == "" {
		return ctx
	}
	return context.WithValue(ctx, bindingPurposeKey{}, strings.TrimSpace(purpose))
}

func BindingPurpose(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(bindingPurposeKey{}).(string)
	return v
}

// ErrUnavailable 不包含内部地址、Token 或上游响应内容。
var ErrUnavailable = errors.New("MCP gateway unavailable")

// Failure 只公开稳定的 Gateway 错误码，避免依赖系统错误包含凭据。
type Failure struct {
	Code           string
	UpstreamStatus int
	RPCCode        int
}

func (e *Failure) Error() string { return "MCP gateway: " + e.Code }

// Client 只调用内部管理端点；不会跟随重定向发送管理 Token。
type Client struct {
	base  string
	token string
	http  *http.Client
}

// New 接收可信内部服务地址与服务 Token。未完整配置时返回错误。
func New(base, token string) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || !validManagementURL(u) || !validServiceToken(token) {
		return nil, ErrUnavailable
	}
	client := safehttp.NewDirect(35 * time.Second)
	if tr, ok := client.Transport.(*http.Transport); ok {
		tr.MaxResponseHeaderBytes = 64 << 10
		tr.ResponseHeaderTimeout = 35 * time.Second
	}
	return &Client{base: strings.TrimRight(base, "/"), token: token, http: client}, nil
}

// Prepare 创建当前主体的独立连接，仅返回 Gateway 地址与短期凭据。
func (c *Client) Prepare(ctx context.Context, q api.BindingRequest) (api.Prepared, error) {
	var v api.Prepared
	err := c.post(ctx, "/v1/bindings", q, &v)
	if err != nil {
		return api.Prepared{}, err
	}
	bearer := v.Headers["Authorization"]
	if !c.validPrepared(v) {
		return api.Prepared{}, ErrUnavailable
	}
	if q.ManagedScope != nil {
		if !strings.HasPrefix(bearer, "Bearer v4.") {
			return api.Prepared{}, ErrUnavailable
		}
	} else if len(q.ScopedDeniedTools) > 0 && !strings.HasPrefix(bearer, "Bearer v3.") {
		return api.Prepared{}, ErrUnavailable
	}
	return v, nil
}

// Discover 只读取工具声明，不执行工具。
func (c *Client) Discover(ctx context.Context, q api.BindingRequest) (api.Discovery, error) {
	var v api.Discovery
	err := c.post(ctx, "/v1/discover", q, &v)
	return v, err
}

// Call 返回未经业务解包的标准 MCP CallToolResult。
func (c *Client) Call(ctx context.Context, q api.CallRequest) (json.RawMessage, error) {
	var v json.RawMessage
	err := c.post(ctx, "/v1/call", q, &v)
	return v, err
}

// BeginOAuth 创建一次性的 OAuth state，由 Gateway 保存授权事务。
func (c *Client) BeginOAuth(ctx context.Context, q api.OAuthBeginRequest) (api.OAuthBegin, error) {
	var v api.OAuthBegin
	err := c.post(ctx, "/v1/oauth/begin", q, &v)
	return v, err
}

// CompleteOAuth 消耗一次性 state 并返回由发起方固定的站内路径。
func (c *Client) CompleteOAuth(ctx context.Context, q api.OAuthCallback) (api.OAuthFinished, error) {
	var v api.OAuthFinished
	err := c.post(ctx, "/v1/oauth/complete", q, &v)
	return v, err
}

// RevokeOAuth 撤销当前主体连接的授权。
func (c *Client) RevokeOAuth(ctx context.Context, q api.ConnectionRequest) error {
	return c.post(ctx, "/v1/oauth/revoke", q, nil)
}

// Policy 将运行时工具范围收窄到发布范围内。
func (c *Client) Policy(ctx context.Context, q api.PolicyRequest) error {
	return c.post(ctx, "/v1/policy", q, nil)
}

func (c *Client) post(ctx context.Context, path string, q, out any) error {
	if c == nil {
		return ErrUnavailable
	}
	data, err := json.Marshal(q)
	if err != nil || len(data) > maxBody {
		return &Failure{Code: "invalid_request"}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(data))
	if err != nil {
		return ErrUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return ErrUnavailable
	}
	// 响应已完整读取；关闭失败没有可恢复的业务副作用。
	defer func() { _ = response.Body.Close() }()
	return decodeResponse(response, out)
}
func decodeResponse(response *http.Response, out any) error {
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return ErrUnavailable
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return gatewayFailure(body)
	}
	if out != nil && json.Unmarshal(body, out) != nil {
		return ErrUnavailable
	}
	return nil
}

func gatewayFailure(body []byte) error {
	var fault api.Fault
	if json.Unmarshal(body, &fault) != nil {
		return ErrUnavailable
	}
	switch fault.Code {
	case "invalid_request", "authorization_required", "forbidden", "upstream_unavailable", "conflict", "upstream_http_error", "upstream_timeout", "upstream_dns_error", "upstream_tls_error", "upstream_connection_failed", "upstream_protocol_error", "upstream_invalid_response", "upstream_limit_exceeded":
		return &Failure{Code: fault.Code, UpstreamStatus: fault.UpstreamStatus, RPCCode: fault.RPCCode}
	default:
		return ErrUnavailable
	}
}

// TrustedEndpoint 只信任配置 Gateway 同源且位于其路径下的 MCP 地址。
func (c *Client) TrustedEndpoint(endpoint string) bool {
	if c == nil {
		return false
	}
	base, err := url.Parse(c.base)
	if err != nil {
		return false
	}
	target, err := url.Parse(endpoint)
	if err != nil || !sameGatewayOrigin(base, target) {
		return false
	}
	return validGatewayMCPPath(base.Path, target.Path)
}
func sameGatewayOrigin(base, target *url.URL) bool {
	return target.User == nil && target.Fragment == "" && target.RawQuery == "" && target.Scheme == base.Scheme && target.Host == base.Host
}
func validGatewayMCPPath(basePath, targetPath string) bool {
	prefix := strings.TrimRight(basePath, "/") + "/mcp/"
	id := strings.TrimPrefix(targetPath, prefix)
	decoded, err := hex.DecodeString(id)
	return err == nil && len(decoded) == 32 && strings.ToLower(id) == id && path.Clean(targetPath) == targetPath && targetPath == prefix+id
}

func (c *Client) validPrepared(v api.Prepared) bool {
	if !c.TrustedEndpoint(v.URL) || len(v.Headers) != 1 || !strings.HasSuffix(v.URL, "/"+v.ConnectionID) {
		return false
	}
	bearer := v.Headers["Authorization"]
	return strings.HasPrefix(bearer, "Bearer ") && len(bearer) > 7 && !strings.ContainsAny(bearer, "\r\n")
}

func validManagementURL(value *url.URL) bool {
	return (value.Scheme == "http" || value.Scheme == "https") && value.Host != "" && value.User == nil && value.RawQuery == "" && !value.ForceQuery && value.Fragment == ""
}
func validServiceToken(value string) bool {
	return strings.TrimSpace(value) != "" && !strings.ContainsAny(value, "\r\n")
}
