package integrations

import (
	"net"
	"net/url"
	"strings"
)

// resolveS3UsePathStyle 决定 S3 客户端是否使用 Path-Style 寻址。
// 显式环境变量优先；未指定时对阿里云 OSS、AWS S3 与腾讯云 COS 默认采用 Virtual-Hosted-Style，
// 其余内网/兼容存储（如 Ministack）保持 Path-Style。
func ResolveS3UsePathStyle(explicitValue, rawEndpoint string) bool {
	if trimmed := strings.TrimSpace(explicitValue); trimmed != "" {
		return !strings.EqualFold(trimmed, "false") && trimmed != "0"
	}
	host := ExtractEndpointHostname(rawEndpoint)
	if host == "" {
		return true
	}
	return !IsVirtualHostedS3Host(host)
}

func ExtractEndpointHostname(rawEndpoint string) string {
	trimmed := strings.TrimSpace(rawEndpoint)
	if trimmed == "" {
		return ""
	}
	candidate := trimmed
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	if parsed, err := url.Parse(candidate); err == nil {
		if host := strings.ToLower(strings.TrimSpace(parsed.Hostname())); host != "" {
			return host
		}
	}
	host := strings.TrimSuffix(strings.SplitN(trimmed, "/", 2)[0], "/")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSpace(host))
}

func IsVirtualHostedS3Host(host string) bool {
	return host == "aliyuncs.com" ||
		strings.HasSuffix(host, ".aliyuncs.com") ||
		host == "amazonaws.com" ||
		strings.HasSuffix(host, ".amazonaws.com") ||
		host == "myqcloud.com" ||
		strings.HasSuffix(host, ".myqcloud.com")
}
