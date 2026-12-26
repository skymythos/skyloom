// Package cliproxy 仅转发官方 CLI 的原生 OpenAPI 请求，不重写业务参数或结果。
package cliproxy

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	cliapi "github.com/SkyMythos-ai/fusion-harness/libraries/im/larkcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const MaxBody = 16 << 20

var ErrForbidden = cliapi.ErrForbidden
var ErrUnavailable = cliapi.ErrUnavailable

type Access = cliapi.Access
type Response = cliapi.Response
type Client struct{ HTTP *http.Client }

func NewClient(transport http.RoundTripper) *Client {
	client := safehttp.NewWithHeaderTimeout(30*time.Second, 30*time.Second, true)
	if transport != nil {
		client.Transport = transport
	}
	return &Client{HTTP: client}
}

// Do 固定供应商 HTTPS origin，并替换为控制面持有的本人 UAT。
// 上传/下载均有 16MiB 上限；只保留业务响应头，禁止重定向及凭据端点。
func (c *Client) Do(ctx context.Context, access Access, input *http.Request) (Response, error) {
	if c == nil || c.HTTP == nil {
		return Response{}, ErrForbidden
	}
	if !access.Shared && access.BoundChatID != "" {
		body, readErr := readBounded(input.Body)
		if readErr != nil {
			return Response{}, readErr
		}
		if err := c.checkBoundChatPreRequest(ctx, access, input, body); err != nil {
			return Response{}, err
		}
		input = input.Clone(ctx)
		input.Body = io.NopCloser(bytes.NewReader(body))
	}
	req, err := prepareRequest(ctx, access, input)
	if err != nil {
		return Response{}, err
	}
	response, err := c.perform(req)
	if err != nil {
		return Response{}, err
	}
	if access.Shared {
		response.Body, err = c.checkGroupResponse(ctx, access, input.URL.Path, response.Body)
	} else if access.BoundChatID != "" {
		response.Body, err = c.checkBoundChatResponse(ctx, access, input.URL.Path, response.Body)
	}
	return response, err
}

func prepareRequest(ctx context.Context, access Access, input *http.Request) (*http.Request, error) {
	if access.Token == "" || !validRequest(input) {
		return nil, ErrForbidden
	}
	body, err := readBounded(input.Body)
	if err != nil {
		return nil, err
	}
	if access.Shared && !groupRequest(input, body, access.GroupChatID) {
		return nil, ErrForbidden
	}
	req, err := providerRequest(ctx, access.Provider, input.Method, body)
	if err != nil {
		return nil, err
	}
	// origin 由程序固定；请求只能贡献 path/query，不能覆盖 scheme/host/user。
	req.URL.Path = input.URL.Path
	req.URL.RawQuery = input.URL.RawQuery
	req.Header.Set("Authorization", "Bearer "+access.Token)
	for _, key := range []string{"Content-Type", "Accept", "Content-Disposition"} {
		if value := input.Header.Get(key); value != "" {
			req.Header.Set(key, value)
		}
	}
	return req, nil
}

func providerRequest(ctx context.Context, provider, method string, body []byte) (*http.Request, error) {
	switch provider {
	case "lark":
		return http.NewRequestWithContext(ctx, method, "https://open.larksuite.com", bytes.NewReader(body))
	case "feishu":
		return http.NewRequestWithContext(ctx, method, "https://open.feishu.cn", bytes.NewReader(body))
	default:
		return nil, ErrForbidden
	}
}

func (c *Client) perform(req *http.Request) (Response, error) {
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Response{}, ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return Response{}, ErrForbidden
	}
	data, err := readBounded(resp.Body)
	if err != nil {
		return Response{}, err
	}
	headers := make(http.Header)
	for _, key := range []string{"Content-Type", "Content-Disposition", "X-Request-Id", "X-Tt-Logid"} {
		if value := resp.Header.Get(key); value != "" {
			headers.Set(key, value)
		}
	}
	return Response{Status: resp.StatusCode, Header: headers, Body: data}, nil
}

func validRequest(r *http.Request) bool {
	if r == nil || !validURLPath(r.URL) {
		return false
	}
	switch r.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD":
	default:
		return false
	}
	if r.URL.Path == "/open-apis/authen/v1/user_info" {
		return r.Method == http.MethodGet
	}
	for _, prefix := range []string{"/open-apis/auth/", "/open-apis/authen/", "/open-apis/oauth/", "/open-apis/oauth2/"} {
		if strings.HasPrefix(r.URL.Path, prefix) {
			return false
		}
	}
	return true
}
func validURLPath(u *url.URL) bool {
	if u == nil || !strings.HasPrefix(u.Path, "/open-apis/") || u.User != nil || u.Fragment != "" {
		return false
	}
	return safeSegments(u.Path)
}
func safeSegments(path string) bool {
	if strings.ContainsAny(path, "\\\x00\r\n") {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}
func readBounded(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	body, err := safeio.ReadAllLimit(r, MaxBody)
	if err != nil {
		return nil, ErrUnavailable
	}
	return body, nil
}
