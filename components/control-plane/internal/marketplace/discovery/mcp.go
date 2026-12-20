// Package discovery 提供受控 MCP 发现与一次性调用；MCPTools 始终只读取能力声明。
package discovery

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var ErrDiscovery = errors.New("remote MCP discovery failed")

// MCPTools 只对已经授权并解析个人参数的连接执行初始化和 tools/list。
// 返回结构为远端当前声明，不能用它证明工具执行成功或替代发布版本定义。
// 地址按 policy 检查：允许明文时可以连接 HTTP 和内网地址，否则只连接 HTTPS 公网地址。
func MCPTools(ctx context.Context, policy mcpendpoint.Policy, content json.RawMessage) ([]*mcp.Tool, error) {
	endpoint, client, closeClient, err := mcpHTTPClient(policy, content)
	if err != nil {
		return nil, err
	}
	defer closeClient()
	return listTools(ctx, endpoint, client)
}

func mcpHTTPClient(policy mcpendpoint.Policy, content json.RawMessage) (string, *http.Client, func(), error) {
	var definition struct {
		Servers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(content, &definition) != nil || len(definition.Servers) != 1 {
		return "", nil, nil, ErrDiscovery
	}
	for _, server := range definition.Servers {
		endpoint, err := policy.Check(server.URL)
		if err != nil {
			return "", nil, nil, discoveryFailure("endpoint_rejected", 0, 0)
		}
		transport := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DialContext: pinnedDial(policy), ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 64 << 10}
		client := safehttp.NewWithTransport(headerTransport{base: transport, headers: server.Headers}, 15*time.Second, true)
		return endpoint.String(), client, transport.CloseIdleConnections, nil
	}
	return "", nil, nil, ErrDiscovery
}

func listTools(ctx context.Context, endpoint string, client *http.Client) ([]*mcp.Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	copyClient := *client
	tracker := &discoveryTransport{base: client.Transport}
	if tracker.base == nil {
		tracker.base = http.DefaultTransport
	}
	copyClient.Transport = tracker
	session, err := mcp.NewClient(&mcp.Implementation{Name: "fusion-catalog", Version: "1.0.0"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &copyClient, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		return nil, tracker.failure(err)
	}
	defer session.Close()
	return listToolPages(ctx, session, tracker)
}

func listToolPages(ctx context.Context, session *mcp.ClientSession, tracker *discoveryTransport) ([]*mcp.Tool, error) {
	tools := []*mcp.Tool{}
	cursor := ""
	seen := map[string]bool{}
	size := 0
	for page := 0; page < 32; page++ {
		tracker.reset()
		result, err := session.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, tracker.failure(err)
		}
		raw, err := json.Marshal(result.Tools)
		if err != nil {
			return nil, discoveryFailure("upstream_invalid_response", 0, 0)
		}
		size += len(raw)
		if len(tools)+len(result.Tools) > 1000 || size > 2<<20 {
			return nil, discoveryFailure("upstream_limit_exceeded", 0, 0)
		}
		tools = append(tools, result.Tools...)
		if result.NextCursor == "" {
			return tools, nil
		}
		if seen[result.NextCursor] {
			return nil, discoveryFailure("upstream_limit_exceeded", 0, 0)
		}
		seen[result.NextCursor] = true
		cursor = result.NextCursor
	}
	return nil, discoveryFailure("upstream_limit_exceeded", 0, 0)
}

type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (t headerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	copy := request.Clone(request.Context())
	copy.Header = request.Header.Clone()
	for name, value := range t.headers {
		copy.Header.Set(name, value)
	}
	response, err := t.base.RoundTrip(copy)
	if err == nil {
		response.Body = &boundedBody{ReadCloser: response.Body, remaining: 2 << 20}
	}
	return response, err
}

type boundedBody struct {
	io.ReadCloser
	remaining int
}

func (b *boundedBody) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		return 0, discoveryFailure("upstream_limit_exceeded", 0, 0)
	}
	if len(p) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= n
	return n, err
}

// 固定到经过验证的解析结果，禁止代理、重定向和 DNS 二次解析绕过。
// 关闭明文时，任一解析结果不是公网地址就拒绝连接。
func pinnedDial(policy mcpendpoint.Policy) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, discoveryFailure("endpoint_rejected", 0, 0)
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			network, timeout := errors.AsType[net.Error](err)
			if errors.Is(err, context.DeadlineExceeded) || (timeout && network.Timeout()) {
				return nil, discoveryFailure("upstream_timeout", 0, 0)
			}
			return nil, discoveryFailure("upstream_dns_error", 0, 0)
		}
		for _, ip := range ips {
			if !policy.AllowsAddress(ip) {
				return nil, discoveryFailure("endpoint_rejected", 0, 0)
			}
		}
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
	}
}
