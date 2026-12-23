// Package mcpendpoint 是 MCP 服务地址的唯一检查规则。Marketplace、环境渲染、工具发现和 Worker 都使用它。
//
// 默认允许 HTTP 和内网地址，所以没有内部 CA 的自建集群可以直接接入 MCP。
// 平台把 FUSION_MCP_ALLOW_PLAINTEXT 设为 false 后，只允许 HTTPS 公网地址。
package mcpendpoint

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// EnvAllowPlaintext 是平台开关的环境变量。未设置时允许 HTTP 和内网地址。
const EnvAllowPlaintext = "FUSION_MCP_ALLOW_PLAINTEXT"

// maxURLLength 是 MCP 地址的最大长度。
const maxURLLength = 2048

// ErrRejected 表示地址不符合当前规则。
var ErrRejected = errors.New("MCP endpoint is not allowed")

// Policy 是一个平台的 MCP 地址规则。
type Policy struct {
	// AllowPlaintext 为 true 时允许 HTTP 地址和内网地址。
	AllowPlaintext bool
}

// FromEnv 读取平台开关。值不是布尔值时返回错误，避免拼写错误悄悄放宽或收紧规则。
func FromEnv(lookup func(string) (string, bool)) (Policy, error) {
	raw, ok := lookup(EnvAllowPlaintext)
	if !ok || strings.TrimSpace(raw) == "" {
		return Policy{AllowPlaintext: true}, nil
	}
	allow, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return Policy{}, fmt.Errorf("%s must be true or false", EnvAllowPlaintext)
	}
	return Policy{AllowPlaintext: allow}, nil
}

// Check 检查一个 MCP 地址。地址必须是绝对的 http 或 https 地址，不带用户信息、片段和模板占位符。
// 关闭明文时只允许 https，并且字面 IP 必须是公网地址。
func (p Policy) Check(raw string) (*url.URL, error) {
	parsed, err := parse(raw)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme == "http" && !p.AllowPlaintext {
		return nil, fmt.Errorf("%w: HTTP is turned off by %s", ErrRejected, EnvAllowPlaintext)
	}
	if ip, err := netip.ParseAddr(strings.Trim(parsed.Hostname(), "[]")); err == nil && !p.AllowsAddress(ip) {
		return nil, fmt.Errorf("%w: private address is turned off by %s", ErrRejected, EnvAllowPlaintext)
	}
	return parsed, nil
}

// parse 只检查地址的形式，与平台开关无关。
func parse(raw string) (*url.URL, error) {
	if len(raw) > maxURLLength || strings.Contains(raw, "{{") || strings.Contains(raw, "#") {
		return nil, ErrRejected
	}
	parsed, err := url.ParseRequestURI(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, ErrRejected
	}
	return parsed, nil
}

// reserved 是不属于公网的特殊用途网段。
var reserved = func() []netip.Prefix {
	var prefixes []netip.Prefix
	for _, raw := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "2001::/32", "2002::/16", "64:ff9b::/96"} {
		prefixes = append(prefixes, netip.MustParsePrefix(raw))
	}
	return prefixes
}()

// AllowsAddress 报告能否连接这个 IP。开关打开时允许内网地址，但回环、链路本地（含云元数据地址
// 169.254.169.254）、未指定和组播地址始终拒绝：自建 MCP 不需要它们，允许它们会让工具发现成为 SSRF。
// 开关关闭时只允许公网单播地址。
func (p Policy) AllowsAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if neverAllowed(ip) {
		return false
	}
	return p.AllowPlaintext || public(ip)
}

// neverAllowed 报告地址是否在任何规则下都不能连接：回环、链路本地、未指定、组播和带区域的地址。
func neverAllowed(ip netip.Addr) bool {
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || ip.Zone() != ""
}

// public 报告地址是否是公网单播地址。
func public(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, prefix := range reserved {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
