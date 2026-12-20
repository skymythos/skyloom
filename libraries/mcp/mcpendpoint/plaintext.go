package mcpendpoint

import (
	"net/url"
	"slices"
	"strings"
)

// credentialWords 是凭据请求头名字中的常见词，例如 Authorization、Cookie、X-Api-Key、X-Auth-Token、
// X-Client-Secret、Password 和 Signature。
var credentialWords = []string{"authorization", "cookie", "token", "key", "secret", "password", "passwd", "auth", "session", "signature", "credential"}

// IsCredentialHeader 报告请求头是否携带凭据：名字含 credentialWords 中任一词时按凭据处理。
func IsCredentialHeader(name string) bool {
	lower := strings.ToLower(name)
	for _, word := range credentialWords {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

// SendsCredentialsInPlaintext 报告一个 MCP 是否会通过 HTTP 发送凭据请求头。
// 只看地址的协议和请求头的名字，不看值，所以可以安全地用在事件和日志中。
func SendsCredentialsInPlaintext(rawURL string, headerNames []string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme != "http" {
		return false
	}
	return slices.ContainsFunc(headerNames, IsCredentialHeader)
}
