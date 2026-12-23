// Package keymanagement 对接网关原生密钥管理接口。
package keymanagement

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// Config 指定管理接口、凭据及其作用域。
type Config struct {
	Provider, BaseURL, Token, Scope, UserID, MemberID string
	Quota                                             int64
}

// Key 是密钥的远端标识、明文和状态。
type Key struct {
	ID, Secret string
	Enabled    bool
}

// Backend 管理远端密钥；标签须由调用方保证唯一。
type Backend interface {
	Check(context.Context) error
	Find(context.Context, string) (Key, error)
	Create(context.Context, string) (Key, error)
	SetEnabled(context.Context, string, bool) error
}

var (
	// ErrNotFound 表示未找到目标。
	ErrNotFound = errors.New("key not found")
	// ErrAmbiguous 表示多个对象匹配。
	ErrAmbiguous = errors.New("ambiguous key")
	// ErrUnauthenticated 表示认证或授权失败。
	ErrUnauthenticated = errors.New("gateway authentication failed")
	// ErrUnavailable 表示远端不可用或响应不完整。
	ErrUnavailable = errors.New("gateway unavailable")
	// ErrInvalid 表示请求或配置无效。
	ErrInvalid = errors.New("invalid gateway request")
	// ErrOutcomeUnknown 表示创建请求的远端结果不确定。
	ErrOutcomeUnknown = errors.New("gateway creation outcome unknown")
)

type client struct {
	config Config
	http   *http.Client
}

// New 验证配置并创建不跟随重定向的独立客户端。
func New(c Config) (Backend, error) {
	if !validConfigURL(c.BaseURL) || strings.TrimSpace(c.Token) == "" || !validProviderConfig(c) {
		return nil, ErrInvalid
	}
	return &client{c, safehttp.CloneWithTimeout(nil, 15*time.Second, true)}, nil
}
func validConfigURL(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(base, "#") || strings.HasSuffix(base, "/") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && isLocal(u.Hostname())
}
func validProviderConfig(c Config) bool {
	switch c.Provider {
	case "openrouter":
		return true
	case "llmgateway":
		return c.Scope != ""
	case "new-api", "one-api":
		return c.Quota > 0
	}
	return false
}
func isLocal(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
func (c *client) request(ctx context.Context, method, path string, body any, out any) error {
	req, err := c.newRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return requestFailure(method, path)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return responseFailure(resp.StatusCode, method, path)
	}
	if out != nil && json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out) != nil {
		return requestFailure(method, path)
	}
	return nil
}
func (c *client) newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, ErrInvalid
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.config.BaseURL+path, reader)
	if err != nil {
		return nil, ErrInvalid
	}
	req.Header.Set("Authorization", "Bearer "+c.config.Token)
	req.Header.Set("Content-Type", "application/json")
	if c.config.UserID != "" && c.config.Provider == "new-api" {
		req.Header.Set("New-Api-User", c.config.UserID)
	}
	return req, nil
}
func requestFailure(method, path string) error {
	if method == http.MethodPost && !strings.HasSuffix(path, "/key") {
		return ErrOutcomeUnknown
	}
	return ErrUnavailable
}
func responseFailure(status int, method, path string) error {
	switch status {
	case 401, 403:
		return ErrUnauthenticated
	case 404:
		return ErrNotFound
	case 400, 422:
		return ErrInvalid
	}
	if status >= 500 || status >= 300 && status < 400 {
		return requestFailure(method, path)
	}
	return ErrUnavailable
}
