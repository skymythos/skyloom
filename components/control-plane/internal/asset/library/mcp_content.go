package assetlibrary

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"

	gatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	artifacttemplate "github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifacttemplate"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

type mcpContent struct {
	Description string                     `json:"description,omitempty"`
	MCPServers  map[string]mcpRemoteServer `json:"mcpServers"`
}

type mcpRemoteServer = gatewayapi.Source

var mcpVariableNamePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)
var mcpHeaderNamePattern = regexp.MustCompile(`^[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+$`)
var mcpArtifactReferencePattern = regexp.MustCompile(`^\{\{artifact\.[A-Z][A-Z0-9_]{0,127}\}\}$`)

// validateMCPContent 检查 MCP 定义的形式，服务地址按平台策略检查。
func validateMCPContent(raw json.RawMessage, policy mcpendpoint.Policy) error {
	return validateMCPContentWithOptions(raw, policy, false)
}

func validateMCPContentWithOptions(raw json.RawMessage, policy mcpendpoint.Policy, allowEnterpriseConnector bool) error {
	var value mcpContent
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || len(value.MCPServers) != 1 {
		return ErrInvalid
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return ErrInvalid
	}
	if strings.Contains(value.Description, "{{") {
		return ErrInvalid
	}
	for name, server := range value.MCPServers {
		if err := validateMCPServerWithOptions(name, server, policy, allowEnterpriseConnector); err != nil {
			return err
		}
	}
	return nil
}

func validateMCPServerWithOptions(name string, server mcpRemoteServer, policy mcpendpoint.Policy, allowEnterpriseConnector bool) error {
	if !namePattern.MatchString(name) || len(server.Headers) > 64 {
		return ErrInvalid
	}
	projected, err := validateMCPBindings(name, server)
	if err != nil {
		return err
	}
	if err := validateMCPSourceWithOptions(projected, policy, allowEnterpriseConnector); err != nil {
		return err
	}
	seen := map[string]bool{}
	for header, template := range server.Headers {
		canonical := strings.ToLower(header)
		if seen[canonical] || !validHeaderTemplate(header, template) {
			return ErrInvalid
		}
		seen[canonical] = true
	}
	return validateMCPQueryTemplates(server.Query)
}

// validateMCPQueryTemplates 只接受完整的个人参数引用，避免明文凭据进入共享发布内容。
// 名称区分大小写且不能包含空白、控制字符或 URL 分隔符。
func validateMCPQueryTemplates(query map[string]string) error {
	if len(query) > 64 {
		return ErrInvalid
	}
	for name, value := range query {
		if !validMCPQueryName(name) || !mcpArtifactReferencePattern.MatchString(value) {
			return ErrInvalid
		}
	}
	return nil
}

func validMCPQueryName(name string) bool {
	if name == "" || len(name) > 128 || strings.ContainsAny(name, "{}&#=?") {
		return false
	}
	return strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
}

// MCPArtifactKeys returns the user-scoped values referenced by a validated
// Remote MCP definition. Such references are permitted only in headers and
// authentication query parameters.
// 版本在发布时已经按平台策略检查过地址；这里只检查形式，关闭明文开关后旧版本仍能解析。
func MCPArtifactKeys(raw json.RawMessage) ([]string, error) {
	if err := validateMCPContentWithOptions(raw, mcpendpoint.Policy{AllowPlaintext: true}, true); err != nil {
		return nil, err
	}
	var value mcpContent
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, ErrInvalid
	}
	servers, err := json.Marshal(value.MCPServers)
	if err != nil {
		return nil, ErrInvalid
	}
	refs, err := artifacttemplate.BindingReferencesJSON(servers)
	if err != nil {
		return nil, ErrInvalid
	}
	keys, seen := make([]string, 0, len(refs)), map[string]bool{}
	for _, ref := range refs {
		if !strings.HasPrefix(ref, "artifact.") {
			continue
		}
		key := strings.TrimPrefix(ref, "artifact.")
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys, nil
}

func validHeaderTemplate(name, value string) bool {
	if !mcpHeaderNamePattern.MatchString(name) || !validMCPTemplateValue(value) {
		return false
	}
	lower := strings.ToLower(name)
	sensitive := strings.Contains(lower, "authorization") || strings.Contains(lower, "cookie") || strings.Contains(lower, "token") || strings.Contains(lower, "key")
	if !sensitive {
		return true
	}
	refs := artifacttemplateRefs(value)
	if len(refs) != 1 {
		return false
	}
	placeholder := "{{" + refs[0] + "}}"
	if lower == "authorization" || lower == "proxy-authorization" {
		return value == placeholder || value == "Bearer "+placeholder || value == "Basic "+placeholder
	}
	return value == placeholder
}

func validMCPTemplateValue(value string) bool {
	if value == "" || len(value) > 8192 || strings.ContainsAny(value, "\r\n") {
		return false
	}
	refs := artifacttemplateRefs(value)
	for _, ref := range refs {
		if !strings.HasPrefix(ref, "artifact.") || !mcpVariableNamePattern.MatchString(strings.TrimPrefix(ref, "artifact.")) {
			return false
		}
	}
	return !strings.Contains(value, "{{") || len(refs) > 0
}

func artifacttemplateRefs(value string) []string {
	refs, err := artifacttemplate.ReferencesJSON([]byte(`{"value":` + string(mustJSON(value)) + `}`))
	if err != nil {
		return nil
	}
	return refs
}

func mustJSON(value string) []byte { encoded, _ := json.Marshal(value); return encoded }
