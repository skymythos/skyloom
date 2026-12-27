package notificationconnection

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// Credentials 将完整 URL（包括路径和查询中的 token）与鉴权秘密一起加密。
type Credentials struct {
	URL    string `json:"-"`
	Secret string `json:"-"`
}

func normalize(c *Connection) {
	if c.AuthType == "" {
		c.AuthType = "hmac"
	}
	if c.ResponseType == "" {
		c.ResponseType = "http"
	}
	if c.MessageFormat == "" {
		c.MessageFormat = "event"
	}
	switch c.MessageFormat {
	case "slack_webhook", "slack_api":
		c.ResponseType = "slack"
	case "lark_webhook", "lark_api":
		c.ResponseType = "lark"
	case "dingtalk_webhook":
		c.ResponseType = "dingtalk"
	case "wecom_webhook":
		c.ResponseType = "wecom"
	}
}

func publicConnection(c Connection) Connection {
	normalize(&c)
	c.URLConfigured = c.URLConfigured || c.URL != ""
	c.URL = ""
	return c
}

func readCredentials(ctx context.Context, cipher Cipher, record Record) (Credentials, error) {
	raw, err := cipher.Unwrap(ctx, record.KeyVersion, record.Ciphertext, aad(record.Connection))
	if err != nil {
		return Credentials{}, ErrUnavailable
	}
	// 旧版本密文只保存签名密钥；迁移前仍能恢复原地址，不改变固定版本的含义。
	if record.URL != "" {
		return Credentials{URL: record.URL, Secret: string(raw)}, nil
	}
	address, secret, found := strings.Cut(string(raw), "\n")
	if !found || !validTarget(address) {
		return Credentials{}, ErrUnavailable
	}
	return Credentials{URL: address, Secret: secret}, nil
}

func validAuthentication(c Connection, secret string) bool {
	if !validAuthMetadata(c, secret) {
		return false
	}
	switch c.AuthType {
	case "none":
		return secret == ""
	case "oauth2":
		return validOAuthAuthentication(c, secret)
	case "lark_signature":
		return validLarkSignature(c, secret)
	case "dingtalk_signature":
		return secret != "" && c.MessageFormat == "dingtalk_webhook"
	case "hmac":
		return len(secret) >= 32
	case "bearer":
		return validBearer(secret)
	case "header":
		return validAPIKey(c.HeaderName, secret)
	case "basic":
		return secret != "" && validUsername(c.Username)
	}
	return false
}

func validAuthMetadata(c Connection, secret string) bool {
	return len(secret) <= 16<<10 && !strings.ContainsAny(secret, "\x00\r\n") && slices.Contains([]string{"http", "slack", "lark", "dingtalk", "wecom"}, c.ResponseType) &&
		(c.AuthType == "header" || c.HeaderName == "") && (c.AuthType == "basic" || c.Username == "") &&
		(c.AuthType == "oauth2" || c.OAuthConnectorID == "")
}

func validOAuthAuthentication(c Connection, secret string) bool {
	return secret == "" && c.Scope == "workspace" && c.OAuthConnectorID != ""
}

func validLarkSignature(c Connection, secret string) bool {
	return secret != "" && c.MessageFormat == "lark_webhook"
}

func validBearer(secret string) bool {
	return secret != "" && !strings.ContainsAny(secret, " \t") && httpguts.ValidHeaderFieldValue(secret)
}

func validAPIKey(name, secret string) bool {
	return secret != "" && httpguts.ValidHeaderFieldValue(secret) && validHeaderName(name)
}

func validUsername(username string) bool {
	return username != "" && len(username) <= 200 && !strings.ContainsAny(username, ":\x00\r\n")
}

func validHeaderName(name string) bool {
	if !httpguts.ValidHeaderFieldName(name) || len(name) > 100 {
		return false
	}
	name = http.CanonicalHeaderKey(name)
	return !slices.Contains([]string{"Authorization", "Host", "Connection", "Content-Length", "Content-Type", "Transfer-Encoding", "Trailer", "Upgrade", "Proxy-Authorization", "Proxy-Connection", "Cookie", "Set-Cookie", "Te"}, name) && !strings.HasPrefix(name, "X-Cowork-") && !strings.HasPrefix(name, "Sec-")
}
