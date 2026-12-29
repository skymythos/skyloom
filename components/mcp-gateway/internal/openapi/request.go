package openapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const maxResponseBytes = 2 << 20

// Call 校验模型输入后执行一次 HTTP 请求，不重试；认证头由可信配置与 headers 注入。
// 例如 {path:{id:1}} → GET /pets/1；非法输入在发请求前失败，HTTP 404 返回 IsError。
// 网络失败或响应超过 2MiB 返回 error，可能已产生远端副作用。
func (e *Engine) Call(ctx context.Context, client *http.Client, headers map[string]string, name string, args json.RawMessage) (*mcp.CallToolResult, error) {
	return e.CallAuthorized(ctx, client, headers, name, args, nil)
}

func (e *Engine) CallAuthorized(ctx context.Context, client *http.Client, headers map[string]string, name string, args json.RawMessage, authorize func(context.Context) error) (*mcp.CallToolResult, error) {
	op := e.operations[name]
	if op == nil {
		return nil, fmt.Errorf("unknown OpenAPI tool %q", name)
	}
	if client == nil {
		return nil, fmt.Errorf("HTTP client is required")
	}
	input, err := decodeInput(args)
	if err != nil {
		return nil, err
	}
	if err := op.validator.Validate(input); err != nil {
		return nil, fmt.Errorf("invalid tool arguments: %w", err)
	}
	req, err := e.request(ctx, op, input)
	if err != nil {
		return nil, err
	}
	if err := injectHeaders(req, e.headers); err != nil {
		return nil, err
	}
	api.StripCallerIdentityHeaders(req.Header)
	if err := injectHeaders(req, headers); err != nil {
		return nil, err
	}
	return sendAuthorizedRequest(ctx, client, req, authorize)
}

func sendAuthorizedRequest(ctx context.Context, client *http.Client, req *http.Request, authorize func(context.Context) error) (*mcp.CallToolResult, error) {
	if authorize != nil {
		if err := authorize(ctx); err != nil {
			return nil, err
		}
	}
	response, err := client.Do(req)
	if err != nil {
		// 认证查询参数位于请求地址中；不把 *url.Error 原样返回，避免错误文本带出凭据。
		return nil, fmt.Errorf("upstream request: %w", withoutURL(err))
	}
	// 已完整读取或明确丢弃响应，关闭错误不会改变远端调用结果。
	defer func() { _ = response.Body.Close() }()
	return readResponse(response)
}

func decodeInput(args json.RawMessage) (map[string]any, error) {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(args))
	if err != nil {
		return nil, fmt.Errorf("invalid tool arguments: %w", err)
	}
	input := object(value)
	if input == nil {
		return nil, fmt.Errorf("tool arguments must be an object")
	}
	return input, nil
}

func (e *Engine) request(ctx context.Context, op *operation, input map[string]any) (*http.Request, error) {
	path, query, headers, err := serializeParameters(op, input)
	if err != nil {
		return nil, err
	}
	target := *e.base
	target.RawPath = strings.TrimSuffix(e.base.EscapedPath(), "/") + path
	target.Path, err = url.PathUnescape(target.RawPath)
	if err != nil {
		return nil, err
	}
	// 基础地址已有的查询参数先保留，工具业务参数按名称覆盖同项，认证查询参数最后写入，
	// 因此凭据优先于工具输入，同时不会丢失 units=metric 这类非敏感业务参数。
	target.RawQuery = ""
	values := e.base.Query()
	for name, items := range query {
		values.Del(name)
		for _, item := range items {
			values.Add(name, item)
		}
	}
	for name, value := range e.query {
		values.Set(name, value)
	}
	target.RawQuery = values.Encode()
	var body io.Reader
	if value, exists := input["body"]; exists {
		data, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
		headers.Set("Content-Type", "application/json")
	}
	req, err := http.NewRequestWithContext(ctx, op.method, target.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header = headers
	return req, nil
}

func serializeParameters(op *operation, input map[string]any) (string, url.Values, http.Header, error) {
	path := op.path
	query := url.Values{}
	headers := http.Header{}
	for _, p := range op.parameters {
		group := p.location
		if group == "header" {
			group = "headers"
		}
		value, exists := object(input[group])[p.name]
		if !exists {
			continue
		}
		var err error
		path, err = placeParameter(path, query, headers, p, value)
		if err != nil {
			return "", nil, nil, err
		}
	}
	if strings.ContainsAny(path, "{}") {
		return "", nil, nil, fmt.Errorf("unbound path template")
	}
	return path, query, headers, nil
}

func placeParameter(path string, query url.Values, headers http.Header, p parameter, value any) (string, error) {
	if p.location == "query" {
		return path, serializeQuery(query, p, value)
	}
	serialized, err := serializeSimple(value, p.explode, p.location == "path")
	if err != nil {
		return "", err
	}
	if p.location == "path" {
		return strings.ReplaceAll(path, "{"+p.name+"}", serialized), nil
	}
	headers.Set(p.name, serialized)
	return path, nil
}

// withoutURL 去掉 net/http 包装的请求地址，防止查询参数中的凭据进入错误文本。
func withoutURL(err error) error {
	if urlError, ok := errors.AsType[*url.Error](err); ok {
		return urlError.Err
	}
	return err
}

func injectHeaders(req *http.Request, headers map[string]string) error {
	for key, value := range headers {
		if forbiddenCredentialHeader(key) && !strings.EqualFold(key, "Cookie") {
			return fmt.Errorf("unsafe injected header %q", key)
		}
		if strings.ContainsAny(key+value, "\r\n") {
			return fmt.Errorf("invalid injected header")
		}
		req.Header.Set(key, value)
	}
	return nil
}

func readResponse(response *http.Response) (*mcp.CallToolResult, error) {
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read upstream response: %w", err)
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("upstream response exceeds 2MiB")
	}
	var body any
	if len(bytes.TrimSpace(data)) > 0 {
		parsed, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			body = string(data)
		} else {
			body = parsed
		}
	}
	structured := map[string]any{"status": response.StatusCode, "body": body}
	text, err := json.Marshal(structured)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}, StructuredContent: structured, IsError: response.StatusCode < 200 || response.StatusCode >= 300}, nil
}

func scalar(value any) (string, error) {
	if value == nil {
		return "", nil
	}
	switch value.(type) {
	case string, bool, float64, json.Number:
		return fmt.Sprint(value), nil
	default:
		return "", fmt.Errorf("nested parameter values are unsupported")
	}
}

func parameterValue(value any, escape bool) (string, error) {
	text, err := scalar(value)
	if err != nil {
		return "", err
	}
	if escape {
		text = url.PathEscape(text)
		if text == "." || text == ".." {
			text = strings.ReplaceAll(text, ".", "%2E")
		}
	}
	return text, nil
}

func serializeSimple(value any, explode, escape bool) (string, error) {
	switch v := value.(type) {
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			part, err := parameterValue(item, escape)
			if err != nil {
				return "", err
			}
			parts = append(parts, part)
		}
		return strings.Join(parts, ","), nil
	case map[string]any:
		return simpleObject(v, explode, escape)
	default:
		return parameterValue(value, escape)
	}
}

func simpleObject(values map[string]any, explode, escape bool) (string, error) {
	parts := []string{}
	for _, key := range sortedKeys(values) {
		name, err := parameterValue(key, escape)
		if err != nil {
			return "", err
		}
		value, err := parameterValue(values[key], escape)
		if err != nil {
			return "", err
		}
		if explode {
			parts = append(parts, name+"="+value)
		} else {
			parts = append(parts, name, value)
		}
	}
	return strings.Join(parts, ","), nil
}

func serializeQuery(query url.Values, p parameter, value any) error {
	if p.style == "deepObject" {
		return deepObject(query, p.name, value)
	}
	if p.explode {
		switch v := value.(type) {
		case []any:
			return queryArray(query, p.name, v)
		case map[string]any:
			for _, key := range sortedKeys(v) {
				text, err := scalar(v[key])
				if err != nil {
					return err
				}
				query.Add(key, text)
			}
			return nil
		}
	}
	text, err := serializeSimple(value, false, false)
	if err != nil {
		return err
	}
	query.Add(p.name, text)
	return nil
}

func queryArray(query url.Values, name string, values []any) error {
	for _, value := range values {
		text, err := scalar(value)
		if err != nil {
			return err
		}
		query.Add(name, text)
	}
	return nil
}

func deepObject(query url.Values, name string, value any) error {
	values, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("deepObject requires an object")
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		text, err := scalar(values[key])
		if err != nil {
			return err
		}
		query.Add(name+"["+key+"]", text)
	}
	return nil
}
