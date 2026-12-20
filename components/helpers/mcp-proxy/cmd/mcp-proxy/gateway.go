package main

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var gatewayPath = regexp.MustCompile(`^/mcp/[a-f0-9]{64}$`)

// proxyTransport 只对控制面冻结的同源 Gateway 绑定免外部 CONNECT 代理。
// 此配置不来自市场内容；普通远端 MCP 仍必须有完整的受控出网注入。
func proxyTransport(getenv func(string) string, upstream *url.URL) (*http.Transport, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if origin := getenv("FUSION_MCP_PROXY_GATEWAY_ORIGIN"); origin != "" {
		if err := validateGatewayOrigin(origin, upstream); err != nil {
			return nil, err
		}
		transport.Proxy = nil
		return transport, nil
	}
	egress, err := egressURL(getenv)
	if err != nil {
		return nil, err
	}
	if upstream.Scheme == "http" {
		transport.Proxy = nil
	} else {
		transport.Proxy = http.ProxyURL(egress)
	}
	return transport, nil
}

func validateGatewayOrigin(origin string, upstream *url.URL) error {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("invalid gateway origin injection")
	}
	if parsed.Scheme != upstream.Scheme || parsed.Host != upstream.Host || !gatewayPath.MatchString(upstream.Path) || upstream.RawPath != "" {
		return errors.New("gateway binding does not match frozen origin")
	}
	return nil
}

func egressURL(getenv func(string) string) (*url.URL, error) {
	proxy, err := url.Parse(strings.TrimSpace(getenv("FUSION_MCP_PROXY_EGRESS_URL")))
	task := strings.TrimSpace(getenv("FUSION_MCP_PROXY_EGRESS_TASK"))
	token := getenv(strings.TrimSpace(getenv("FUSION_MCP_PROXY_EGRESS_TOKEN_ENV")))
	if err != nil || !validEgressURL(proxy) {
		return nil, errors.New("incomplete controlled egress proxy injection")
	}
	if task == "" || token == "" || strings.ContainsAny(task+token, "\r\n") {
		return nil, errors.New("incomplete controlled egress proxy credentials")
	}
	proxy.User = url.UserPassword(task, token)
	return proxy, nil
}

func validEgressURL(proxy *url.URL) bool {
	return proxy.Scheme == "http" && proxy.Host != "" && proxy.User == nil && proxy.Path == "" && proxy.RawQuery == "" && proxy.Fragment == ""
}
