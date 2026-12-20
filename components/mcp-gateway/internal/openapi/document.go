// Package openapi 将内联 OpenAPI 合同编译为固定上游地址的 MCP 工具。
package openapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"sort"
	"strconv"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

// Engine 拥有不可变的工具和校验器；网络权限与认证凭据由调用方管理。
type Engine struct {
	base       *url.URL
	operations map[string]*operation
	names      []string
	headers    map[string]string
	query      map[string]string
	toolBytes  int
}

type operation struct {
	tool         *mcp.Tool
	method, path string
	parameters   []parameter
	validator    *jsonschema.Schema
}

type parameter struct {
	name, location, style string
	explode               bool
	schema                any
	required              bool
}

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func str(v any) string            { s, _ := v.(string); return s }
func boolean(v any) bool          { b, _ := v.(bool); return b }

// Compile 不执行网络请求，只编译 Document。API base 必须由调用方提前完成网络策略验证。
// 例如 3.1 文档中的 getPet → 固定 GET 工具；空文档或外部 $ref → 错误，无副作用。
func Compile(source api.Source) (*Engine, error) {
	doc, err := parseDocument(source.Document)
	if err != nil {
		return nil, err
	}
	baseURL, err := sourceBaseURL(doc, source)
	if err != nil {
		return nil, err
	}
	base, err := parseBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	e := &Engine{base: base, operations: map[string]*operation{}, headers: maps.Clone(source.Headers), query: maps.Clone(source.Query)}
	paths := object(doc["paths"])
	for _, path := range sortedKeys(paths) {
		if err := e.compilePath(doc, path, paths[path], source.Auth.Type); err != nil {
			return nil, err
		}
	}
	if len(e.names) == 0 {
		return nil, fmt.Errorf("OpenAPI contains no operations")
	}
	sort.Strings(e.names)
	return e, nil
}

// parseBaseURL 允许基础地址携带非敏感查询参数（例如 units=metric），运行时会保留它们。
// 用户信息、片段和空查询标记仍被拒绝；认证查询参数只能来自独立的 Source.Query。
func parseBaseURL(raw string) (*url.URL, error) {
	base, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid API base URL")
	}
	if base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") || base.User != nil || base.ForceQuery || base.Fragment != "" {
		return nil, fmt.Errorf("invalid API base URL")
	}
	return base, nil
}

func parseDocument(raw string) (map[string]any, error) {
	if len(raw) > maxDocumentBytes {
		return nil, fmt.Errorf("OpenAPI document exceeds 2MiB")
	}
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("OpenAPI document is required")
	}
	value, err := decodeDocument(raw)
	if err != nil {
		return nil, err
	}
	doc := object(value)
	if doc == nil {
		return nil, fmt.Errorf("OpenAPI must be an object")
	}
	version := str(doc["openapi"])
	if !supportedVersion(version) {
		return nil, fmt.Errorf("unsupported OpenAPI version %q", version)
	}
	if err := checkReferences(doc, doc); err != nil {
		return nil, err
	}
	if err := validateOperationRoutes(doc); err != nil {
		return nil, err
	}
	return doc, nil
}

func decodeDocument(raw string) (any, error) {
	if json.Valid([]byte(raw)) {
		return jsonschema.UnmarshalJSON(strings.NewReader(raw))
	}
	var value any
	if err := yaml.Unmarshal([]byte(raw), &value); err != nil {
		return nil, fmt.Errorf("parse OpenAPI: %w", err)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("OpenAPI must use JSON compatible keys: %w", err)
	}
	return jsonschema.UnmarshalJSON(bytes.NewReader(data))
}

func supportedVersion(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 || parts[0] != "3" || (parts[1] != "0" && parts[1] != "1") {
		return false
	}
	patch, err := strconv.Atoi(parts[2])
	return err == nil && patch >= 0
}

func checkReferences(value any, doc map[string]any) error {
	switch v := value.(type) {
	case map[string]any:
		return checkReferenceObject(v, doc)
	case []any:
		for _, item := range v {
			if err := checkReferences(item, doc); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkReferenceObject(value, doc map[string]any) error {
	for key, item := range value {
		if err := checkReferenceKey(key, item, doc); err != nil {
			return err
		}
		if err := checkReferenceChild(key, item, doc); err != nil {
			return err
		}
	}
	return nil
}

func checkReferenceKey(key string, value any, doc map[string]any) error {
	if key == "$id" || key == "$dynamicRef" {
		return fmt.Errorf("unsupported schema keyword %s", key)
	}
	if key != "$ref" {
		return nil
	}
	ref, ok := value.(string)
	if !ok || !strings.HasPrefix(ref, "#/") {
		return fmt.Errorf("only local OpenAPI references are supported")
	}
	_, err := lookup(doc, ref)
	return err
}

func lookup(doc map[string]any, ref string) (any, error) {
	decoded, err := url.PathUnescape(strings.TrimPrefix(ref, "#/"))
	if err != nil {
		return nil, fmt.Errorf("invalid reference %q", ref)
	}
	var current any = doc
	for part := range strings.SplitSeq(decoded, "/") {
		key := strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		var found bool
		current, found = pointerValue(current, key)
		if !found {
			return nil, fmt.Errorf("unresolved reference %q", ref)
		}
	}
	return current, nil
}

func pointerValue(value any, key string) (any, bool) {
	if m, ok := value.(map[string]any); ok {
		result, exists := m[key]
		return result, exists
	}
	if list, ok := value.([]any); ok {
		index, err := strconv.Atoi(key)
		if err == nil && index >= 0 && index < len(list) {
			return list[index], true
		}
	}
	return nil, false
}

func resolve(doc map[string]any, value any) (map[string]any, error) {
	seen := map[string]bool{}
	for {
		m := object(value)
		if m == nil {
			return nil, fmt.Errorf("expected OpenAPI object")
		}
		ref := str(m["$ref"])
		if ref == "" {
			return m, nil
		}
		if seen[ref] {
			return nil, fmt.Errorf("cyclic non-schema reference %q", ref)
		}
		seen[ref] = true
		var err error
		value, err = lookup(doc, ref)
		if err != nil {
			return nil, err
		}
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Tools 返回独立副本，防止调用方改写内部的工具合同或校验规则。
func (e *Engine) Tools() []*mcp.Tool {
	tools := make([]*mcp.Tool, 0, len(e.names))
	for _, name := range e.names {
		data, _ := json.Marshal(e.operations[name].tool)
		var tool mcp.Tool
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		_ = decoder.Decode(&tool)
		tools = append(tools, &tool)
	}
	return tools
}
