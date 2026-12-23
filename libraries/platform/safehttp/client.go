// Package safehttp 提供带连接、TLS、响应头与请求总超时上限的出站 HTTP 客户端构造方法。
package safehttp

import (
	"context"
	"net"
	"net/http"
	"time"
)

// DefaultTimeout 是普通控制面与内部 RPC 出站请求使用的默认超时上限。
const DefaultTimeout = 30 * time.Second

func noRedirectPolicy(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func newTransport(responseHeaderTimeout time.Duration) *http.Transport {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tr.DialContext = dialer.DialContext
	tr.TLSHandshakeTimeout = 10 * time.Second
	tr.ResponseHeaderTimeout = responseHeaderTimeout
	tr.IdleConnTimeout = 90 * time.Second
	tr.MaxIdleConns = 100
	tr.MaxIdleConnsPerHost = 16
	return tr
}

// New 构造带总超时与连接/握手/响应头边界的出站 HTTP 客户端。
func New(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: newTransport(min(timeout, DefaultTimeout)),
	}
}

// NewWithHeaderTimeout 构造显式指定总超时与响应头超时的出站 HTTP 客户端（适用于耗时超过 30 秒的模型桥与 A2A 长请求）。
func NewWithHeaderTimeout(timeout, headerTimeout time.Duration, noRedirect bool) *http.Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if headerTimeout <= 0 {
		headerTimeout = min(timeout, DefaultTimeout)
	}
	client := &http.Client{
		Timeout:   timeout,
		Transport: newTransport(headerTimeout),
	}
	if noRedirect {
		client.CheckRedirect = noRedirectPolicy
	}
	return client
}

// NewStreaming 构造用于 SSE 等长流的客户端，不设总超时但保留拨号、TLS 与首包响应头边界。
func NewStreaming() *http.Client {
	return &http.Client{
		Transport: newTransport(DefaultTimeout),
	}
}

// NewDirect 构造直连出站客户端（禁用代理并禁止自动跟踪重定向），用于 Pod IP 与本地回环调用。
func NewDirect(timeout time.Duration) *http.Client {
	client := New(timeout)
	if tr, ok := client.Transport.(*http.Transport); ok {
		tr.Proxy = nil
	}
	client.CheckRedirect = noRedirectPolicy
	return client
}

// NewUnix 构造通过 Unix Domain Socket 通信的出站客户端。
func NewUnix(socketPath string, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	dialTimeout := min(timeout, 10*time.Second)
	dialer := &net.Dialer{Timeout: dialTimeout}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socketPath)
			},
		},
	}
}

// CloneWithTimeout 复制已有客户端（nil 时回退到 New），将总超时收紧至 maxTimeout 并按需禁用重定向。
func CloneWithTimeout(source *http.Client, maxTimeout time.Duration, noRedirect bool) *http.Client {
	if maxTimeout <= 0 {
		maxTimeout = DefaultTimeout
	}
	if source == nil {
		client := New(maxTimeout)
		if noRedirect {
			client.CheckRedirect = noRedirectPolicy
		}
		return client
	}
	clone := *source
	if clone.Timeout <= 0 || clone.Timeout > maxTimeout {
		clone.Timeout = maxTimeout
	}
	if clone.Transport == nil {
		clone.Transport = newTransport(min(clone.Timeout, DefaultTimeout))
	}
	if noRedirect {
		clone.CheckRedirect = noRedirectPolicy
	}
	return &clone
}

// NewWithTransport 构造绑定自定义 Transport 的受边界 HTTP 客户端；transport 为 nil 时回退默认传输器，timeout<=0 时使用 DefaultTimeout。
func NewWithTransport(transport http.RoundTripper, timeout time.Duration, noRedirect bool) *http.Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if transport == nil {
		transport = newTransport(min(timeout, DefaultTimeout))
	}
	client := &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}
	if noRedirect {
		client.CheckRedirect = noRedirectPolicy
	}
	return client
}

// NewStreamingWithTransport 构造绑定自定义 Transport 的无总超时客户端，用于 WebSocket 握手与 SSE 长流。
func NewStreamingWithTransport(transport http.RoundTripper) *http.Client {
	if transport == nil {
		transport = newTransport(DefaultTimeout)
	}
	return &http.Client{
		Transport: transport,
	}
}
