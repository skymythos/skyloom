package trackerconnector

import (
	"net/url"
	"regexp"
	"strings"
)

// idPattern 与 git connector 一致：小写字母开头，最长 63 个字符。
var idPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

const (
	connectorNameLimit = 128
	credentialMaxBytes = 16 << 10
)

// canonicalConnector 校验并规范化管理员提交的部署级定义，避免未校验的值
// 进入持久化与凭据绑定。校验范围：ID/名称/provider 已注册、BaseURL 为
// canonical HTTPS（无 userinfo/query/fragment）、APIBaseURL 为 canonical
// HTTPS；空 BaseURL/APIBaseURL 分别回退到 provider 默认值（Linear 的 API
// 默认固定为 https://api.linear.app/graphql）。
//
// 输入：Connector{ID:"linear", Name:"Linear", Provider:linear,
// BaseURL:"", APIBaseURL:""} → 输出线性默认站点与 GraphQL 端点。
// 失败：任一字段非法返回 ErrInvalid，不写持久化。
func (r *Registry) canonicalConnector(value Connector) (Connector, error) {
	adapter, ok := r.providers[value.Provider]
	if !ok {
		return Connector{}, ErrInvalid
	}
	if !idPattern.MatchString(value.ID) || value.Name == "" || strings.TrimSpace(value.Name) != value.Name || len(value.Name) > connectorNameLimit {
		return Connector{}, ErrInvalid
	}
	baseRaw := value.BaseURL
	if baseRaw == "" {
		baseRaw = adapter.DefaultBaseURL()
	}
	base, err := canonicalHTTPSURL(baseRaw)
	if err != nil {
		return Connector{}, err
	}
	apiRaw := value.APIBaseURL
	if apiRaw == "" {
		apiRaw = adapter.DefaultAPIBaseURL()
	}
	api, err := canonicalHTTPSURL(apiRaw)
	if err != nil {
		return Connector{}, err
	}
	value.BaseURL = strings.TrimRight(base.String(), "/")
	value.APIBaseURL = strings.TrimRight(api.String(), "/")
	return value, nil
}

// canonicalHTTPSURL 只接受 https、非空 host、无 userinfo/query/fragment 的
// 绝对 URL，并把 host 统一为小写；其他形式返回 ErrInvalid。
func canonicalHTTPSURL(value string) (*url.URL, error) {
	if value == "" || strings.TrimSpace(value) != value {
		return nil, ErrInvalid
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, ErrInvalid
	}
	parsed.Host = strings.ToLower(parsed.Host)
	return parsed, nil
}

// validToken 校验个人 token：非空、首尾无空白（trim 后一致）、不超过 16KiB、
// 不含任何 Unicode 控制字符。控制字符检查避免把日志/协议注入带进请求头。
func validToken(value string) bool {
	if value == "" || strings.TrimSpace(value) != value || len(value) > credentialMaxBytes {
		return false
	}
	return !strings.ContainsFunc(value, isControlRune)
}

// isControlRune 报告 r 是否为控制字符；token 为 ASCII 可见字符时恒为 false。
func isControlRune(value rune) bool {
	return value < 0x20 || value == 0x7f || value >= 0x80 && value < 0xa0
}

// canonicalAuthority 返回 host:port；缺省端口按 443 归一，用于站点归属比较。
func canonicalAuthority(parsed *url.URL) string {
	if parsed.Port() != "" {
		return strings.ToLower(parsed.Host)
	}
	return strings.ToLower(parsed.Hostname()) + ":443"
}
