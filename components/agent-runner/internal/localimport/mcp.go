package localimport

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

var namePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,127}$`)
var packagePattern = regexp.MustCompile(`^(@[a-z0-9._-]+/)?[a-z0-9][a-z0-9._-]*$`)

func isMissing(err error) bool { return os.IsNotExist(err) }
func names(v any) []string {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	for k := range m {
		if namePattern.MatchString(k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
func mergeNames(groups ...[]string) []string {
	seen := map[string]bool{}
	var merged []string
	for _, group := range groups {
		for _, name := range group {
			key := strings.ToLower(name)
			if !seen[key] {
				seen[key] = true
				merged = append(merged, name)
			}
		}
	}
	sort.Strings(merged)
	return merged
}
func stringValue(v any) string { s, _ := v.(string); return s }
func scanMCP(p Paths, m *Manifest, add func(Item, []byte), stop func() bool) {
	for _, spec := range []struct {
		path, source string
		toml         bool
	}{{filepath.Join(p.Codex, "config.toml"), "codex", true}, {filepath.Join(p.Home, ".claude.json"), "claude", false}, {filepath.Join(p.Claude, ".claude.json"), "claude", false}} {
		if stop() {
			return
		}
		scanMCPFile(spec.path, spec.source, spec.toml, m, add, stop)
	}
}
func scanMCPFile(path, source string, isTOML bool, m *Manifest, add func(Item, []byte), stop func() bool) {
	b, err := readFile(path)
	if err != nil {
		if !isMissing(err) {
			m.Warnings = append(m.Warnings, "无法读取 MCP 配置")
		}
		return
	}
	scanMCPBytes(b, isTOML, Item{Source: source, Scope: ScopeGlobal}, m, add, stop)
}
func scanMCPBytes(b []byte, isTOML bool, base Item, m *Manifest, add func(Item, []byte), stop func() bool) {
	var root map[string]any
	var err error
	if isTOML {
		err = toml.Unmarshal(b, &root)
	} else {
		err = json.Unmarshal(b, &root)
	}
	if err != nil {
		m.Warnings = append(m.Warnings, "无法解析 MCP 配置")
		return
	}
	key := "mcpServers"
	if isTOML {
		key = "mcp_servers"
	}
	servers, _ := root[key].(map[string]any)
	keys := make([]string, 0, len(servers))
	for k := range servers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	scanMCPServers(keys, servers, base, m, add, stop)
}
func scanMCPServers(keys []string, servers map[string]any, base Item, m *Manifest, add func(Item, []byte), stop func() bool) {
	for _, name := range keys {
		if stop() {
			return
		}
		config, ok := servers[name].(map[string]any)
		if !ok || !namePattern.MatchString(name) {
			continue
		}
		result := sanitizeMCP(config)
		encoded, _ := json.Marshal(result)
		item := base
		item.Kind = "mcp"
		item.Name = name
		item.MCP = &result
		add(item, append([]byte(name+"\x00"), encoded...))
	}
}

func sanitizeMCP(c map[string]any) MCP {
	result := MCP{Transport: "stdio", EnvNames: names(c["env"]), Issue: "请复核并补充连接配置"}
	if raw := stringValue(c["url"]); raw != "" {
		result.Transport = "http"
		if stringValue(c["type"]) == "sse" {
			result.Transport = "sse"
		}
		sanitizeURL(&result, raw)
		sanitizeHeaders(&result, c)
	} else {
		sanitizeStdio(&result, c)
	}
	return result
}
func sanitizeURL(result *MCP, raw string) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return
	}
	for k := range u.Query() {
		if namePattern.MatchString(k) {
			result.QueryNames = append(result.QueryNames, k)
		}
	}
	sort.Strings(result.QueryNames)
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	if !allowedMCPPath(u.Path) {
		u.Path = ""
		u.RawPath = ""
	}
	result.URL = u.String()
}
func allowedMCPPath(path string) bool {
	switch path {
	case "", "/", "/mcp", "/sse":
		return true
	}
	return false
}

func sanitizeHeaders(result *MCP, c map[string]any) {
	headers := c["headers"]
	if headers == nil {
		headers = c["http_headers"]
	}
	literalNames := names(headers)
	result.HeaderNames = mergeNames(literalNames, names(c["env_http_headers"]))
	if h, ok := headers.(map[string]any); ok {
		for _, n := range literalNames {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(stringValue(h[n]))), "bearer ") {
				result.BearerHeaderNames = append(result.BearerHeaderNames, n)
			}
		}
	}
	if stringValue(c["bearer_token_env_var"]) != "" {
		result.HeaderNames = mergeNames(result.HeaderNames, []string{"Authorization"})
		result.BearerHeaderNames = mergeNames(result.BearerHeaderNames, []string{"Authorization"})
	}
}
func sanitizeStdio(result *MCP, c map[string]any) {
	cmd := stringValue(c["command"])
	args, ok := c["args"].([]any)
	if !ok && c["args"] != nil {
		return
	}
	if cmd != "npx" && cmd != "uvx" {
		return
	}
	if validNpxArgs(cmd, args) {
		result.Command = cmd
		result.Args = []string{stringValue(args[0]), stringValue(args[1])}
		return
	}
	if len(args) != 1 {
		return
	}
	pkg := stringValue(args[0])
	if !packagePattern.MatchString(pkg) {
		return
	}
	result.Command = cmd
	result.Args = []string{pkg}
}

func validNpxArgs(cmd string, args []any) bool {
	return cmd == "npx" && len(args) == 2 && (args[0] == "-y" || args[0] == "--yes") && packagePattern.MatchString(stringValue(args[1]))
}
