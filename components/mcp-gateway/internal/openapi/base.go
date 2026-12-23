package openapi

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

const (
	maxDocumentBytes = 2 << 20
	maxOperations    = 1000
)

var serverVariable = regexp.MustCompile(`\{([^{}]+)\}`)

// ResolveSource 把选中的文档 server 固定到 Source.URL；调用方仍须执行网络地址策略。
// 显式 URL 优先；无显式值时使用第一个 server 和变量 default，缺少依据时拒绝推测目标。
func ResolveSource(source api.Source) (api.Source, error) {
	doc, err := parseDocument(source.Document)
	if err != nil {
		return source, err
	}
	source.URL, err = sourceBaseURL(doc, source)
	if err != nil {
		return source, err
	}
	_, err = parseBaseURL(source.URL)
	return source, err
}

func sourceBaseURL(doc map[string]any, source api.Source) (string, error) {
	if source.URL != "" {
		return source.URL, nil
	}
	servers, _ := doc["servers"].([]any)
	if len(servers) == 0 {
		return "", fmt.Errorf("an explicit API base URL or servers entry is required")
	}
	target, err := expandServer(object(servers[0]))
	if err != nil {
		return "", err
	}
	u, err := url.Parse(target)
	if err != nil {
		return "", fmt.Errorf("invalid server URL")
	}
	if u.IsAbs() {
		return u.String(), nil
	}
	return relativeBase(u, source.DocumentURL)
}

// expandServer 只替换原始模板，防止变量默认值中的花括号触发顺序相关的二次展开。
func expandServer(server map[string]any) (string, error) {
	defaults := map[string]string{}
	for name, value := range object(server["variables"]) {
		defaultValue, ok := object(value)["default"].(string)
		if !ok {
			return "", fmt.Errorf("server variable %q requires a string default", name)
		}
		defaults[name] = defaultValue
	}
	target := serverVariable.ReplaceAllStringFunc(str(server["url"]), func(token string) string {
		name := strings.TrimSuffix(strings.TrimPrefix(token, "{"), "}")
		if value, exists := defaults[name]; exists {
			return value
		}
		return token
	})
	if target == "" || strings.ContainsAny(target, "{}") {
		return "", fmt.Errorf("invalid or unresolved server URL")
	}
	return target, nil
}

func relativeBase(relative *url.URL, documentURL string) (string, error) {
	document, err := url.Parse(documentURL)
	if err != nil || document.Host == "" {
		return "", fmt.Errorf("relative server URL requires a document URL or explicit API base")
	}
	return document.ResolveReference(relative).String(), nil
}

// validateOperationRoutes 在校验器编译前计数并拒绝未实现的局部 server 覆盖。
// 同一路径项被多个 path 引用时分别计数，因为它们会产生不同的工具。
func validateOperationRoutes(doc map[string]any) error {
	count := 0
	for path, value := range object(doc["paths"]) {
		item, err := resolve(doc, value)
		if err != nil {
			return err
		}
		if _, exists := item["servers"]; exists {
			return fmt.Errorf("path %s: servers override is unsupported", path)
		}
		operations, err := pathOperationCount(doc, path, item)
		if err != nil {
			return err
		}
		count += operations
		if count > maxOperations {
			return fmt.Errorf("OpenAPI exceeds %d operations", maxOperations)
		}
	}
	return nil
}

func pathOperationCount(doc map[string]any, path string, item map[string]any) (int, error) {
	count := 0
	for method := range strings.FieldsSeq("get put post delete options head patch trace") {
		value, exists := item[method]
		if !exists {
			continue
		}
		op, err := resolve(doc, value)
		if err != nil {
			return 0, err
		}
		if _, exists := op["servers"]; exists {
			return 0, fmt.Errorf("%s %s: servers override is unsupported", method, path)
		}
		count++
	}
	return count, nil
}
