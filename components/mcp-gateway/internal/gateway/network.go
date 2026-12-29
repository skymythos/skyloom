package gateway

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// HTTPClient 对 API、OAuth 发现和令牌端点执行相同出网策略。
// DNS 结果全部校验后按 IPv4 优先顺序逐个建连，禁用环境代理与重定向，防止绕过地址规则。
func HTTPClient(policy mcpendpoint.Policy) *http.Client {
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: 10 * time.Second, MaxResponseHeaderBytes: 64 << 10}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return dialValidatedAddress(ctx, policy, net.DefaultResolver.LookupNetIP, dialer.DialContext, network, address)
	}
	return safehttp.NewWithTransport(transport, 60*time.Second, true)
}

func dialValidatedAddress(
	ctx context.Context,
	policy mcpendpoint.Policy,
	lookup func(context.Context, string, string) ([]netip.Addr, error),
	dial func(context.Context, string, string) (net.Conn, error),
	network, address string,
) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, ErrInvalid
	}
	ips, err := lookup(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, &upstreamDiagnostic{code: "upstream_timeout"}
		}
		return nil, &upstreamDiagnostic{code: "upstream_dns_error"}
	}
	ordered, ok := validatedOrderedIPs(policy, ips)
	if !ok {
		return nil, ErrInvalid
	}
	var lastErr error
	for _, ip := range ordered {
		conn, dialErr := dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	return nil, lastErr
}

// validatedOrderedIPs 先校验全部解析地址均合规，再按 IPv4 优先、IPv6 兜底排序以降低双栈首包超时概率。
func validatedOrderedIPs(policy mcpendpoint.Policy, ips []netip.Addr) ([]netip.Addr, bool) {
	v4 := make([]netip.Addr, 0, len(ips))
	v6 := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if !policy.AllowsAddress(ip) {
			return nil, false
		}
		if ip.Is4() {
			v4 = append(v4, ip)
		} else {
			v6 = append(v6, ip)
		}
	}
	return append(v4, v6...), true
}

type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (t headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	copy := r.Clone(r.Context())
	copy.Header = r.Header.Clone()
	api.StripCallerIdentityHeaders(copy.Header)
	for key, value := range t.headers {
		copy.Header.Set(key, value)
	}
	response, err := t.base.RoundTrip(copy)
	if err == nil {
		response.Body = &limitedBody{ReadCloser: response.Body, remaining: 2 << 20}
	}
	return response, err
}

type limitedBody struct {
	io.ReadCloser
	remaining int
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		return 0, &upstreamDiagnostic{code: "upstream_limit_exceeded"}
	}
	if len(p) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= n
	return n, err
}
