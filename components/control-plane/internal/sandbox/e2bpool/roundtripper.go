package e2bpool

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	// InternalSandboxHostSuffix 是通过统一 E2B RoundTripper 访问沙箱端口的逻辑主机名后缀：
	// <clusterID>~<sandboxID>.e2b.internal:<port>，用于彻底替代跨集群不可路由的 PodIP 直连。
	InternalSandboxHostSuffix = ".e2b.internal"
)

var (
	// ErrControlPortForbidden 表示预览或普通请求尝试访问沙箱控制面端口（envd:49983）。
	ErrControlPortForbidden = errors.New("e2bpool: access to sandbox envd control port is forbidden")
)

// SandboxRoundTripper 将针对 <clusterID>~<sandboxID>.e2b.internal:<port> 的 HTTP 请求
// 透明路由到对应 E2B 集群数据面代理并自动注入流量令牌，彻底解耦对 PodIP 的直接依赖。
type SandboxRoundTripper struct {
	Pool             *Pool
	AllowControlPort bool
}

// NewSandboxRoundTripper 构造绑定到多集群 E2B Pool 的逻辑沙箱传输层。
func NewSandboxRoundTripper(pool *Pool, allowControlPort bool) *SandboxRoundTripper {
	return &SandboxRoundTripper{Pool: pool, AllowControlPort: allowControlPort}
}

// BuildSandboxPortURL 构造通过 SandboxRoundTripper 访问目标沙箱指定端口的逻辑 URL（零 PodIP 依赖）。
func BuildSandboxPortURL(clusterID, sandboxID string, port int, rawPath string) string {
	p := rawPath
	if p == "" || !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return fmt.Sprintf("http://%s~%s%s:%d%s", strings.TrimSpace(clusterID), strings.TrimSpace(sandboxID), InternalSandboxHostSuffix, port, p)
}

// RoundTrip 解析逻辑主机名中的 (clusterID, sandboxID, port) 并通过 E2B DataTransport 转发请求。
func (rt *SandboxRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if rt == nil || rt.Pool == nil {
		return nil, ErrClusterNotFound
	}
	clusterID, sandboxID, port, err := parseLogicalSandboxHost(req.URL.Host)
	if err != nil {
		return nil, err
	}
	client, _, err := rt.Pool.Client(clusterID)
	if err != nil {
		return nil, err
	}
	if !rt.AllowControlPort && port == client.EnvdPort() {
		return nil, ErrControlPortForbidden
	}
	target := rt.Pool.ResolveEnvdTarget(req.Context(), clusterID, sandboxID)
	resolvedRaw, err := client.ResolvePortURL(target, port)
	if err != nil {
		return nil, err
	}
	resolvedURL, err := url.Parse(resolvedRaw)
	if err != nil {
		return nil, err
	}
	out := req.Clone(req.Context())
	out.URL.Scheme = resolvedURL.Scheme
	out.URL.Host = resolvedURL.Host
	out.Host = resolvedURL.Host
	client.ApplyTrafficHeaders(out, target, port)
	return client.DataTransport().RoundTrip(out)
}

func parseLogicalSandboxHost(hostport string) (clusterID, sandboxID string, port int, err error) {
	host, portStr, splitErr := net.SplitHostPort(strings.TrimSpace(hostport))
	if splitErr != nil {
		return "", "", 0, fmt.Errorf("%w: missing port in %q", ErrInvalidConfig, hostport)
	}
	parsedPort, convErr := strconv.Atoi(portStr)
	if convErr != nil || parsedPort < 1 || parsedPort > 65535 {
		return "", "", 0, fmt.Errorf("%w: invalid port %q", ErrInvalidConfig, portStr)
	}
	lower := strings.ToLower(host)
	if !strings.HasSuffix(lower, InternalSandboxHostSuffix) {
		return "", "", 0, fmt.Errorf("%w: host %q missing %s suffix", ErrInvalidConfig, host, InternalSandboxHostSuffix)
	}
	prefix := strings.TrimSuffix(lower, InternalSandboxHostSuffix)
	cID, sbID, ok := strings.Cut(prefix, "~")
	if !ok || strings.TrimSpace(cID) == "" || strings.TrimSpace(sbID) == "" {
		return "", "", 0, fmt.Errorf("%w: expected <cluster>~<sandbox>%s", ErrInvalidConfig, InternalSandboxHostSuffix)
	}
	return cID, sbID, parsedPort, nil
}
