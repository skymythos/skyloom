package smartapproval

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
)

// SessionCache stores low-risk, workspace-scoped approval signatures for one live agent session
// after deterministic redline checks pass. Protected paths and dangerous commands are never cached.
type SessionCache struct {
	mu           sync.RWMutex
	allowed      map[string]struct{}
	humanAllowed map[string]struct{}
}

// NewSessionCache constructs an empty session-local approval cache.
func NewSessionCache() *SessionCache {
	return &SessionCache{
		allowed:      make(map[string]struct{}),
		humanAllowed: make(map[string]struct{}),
	}
}

// Matches reports whether req matches a previously approved safe operation in this session.
func (c *SessionCache) Matches(req Request) bool {
	if c == nil {
		return false
	}
	key, ok := allowKey(req)
	if !ok {
		return false
	}
	c.mu.RLock()
	_, found := c.allowed[key]
	c.mu.RUnlock()
	return found
}

// RememberAllowed caches req if it satisfies the strict workspace-local safety rules.
func (c *SessionCache) RememberAllowed(req Request) bool {
	if c == nil {
		return false
	}
	key, ok := allowKey(req)
	if !ok {
		return false
	}
	c.mu.Lock()
	c.allowed[key] = struct{}{}
	c.mu.Unlock()
	return true
}

// MatchesHumanAllowed reports whether req matches an operation explicitly approved by the user in this session.
func (c *SessionCache) MatchesHumanAllowed(req Request) bool {
	if c == nil {
		return false
	}
	key, ok := humanAllowKey(req)
	if !ok {
		return false
	}
	c.mu.RLock()
	_, found := c.humanAllowed[key]
	c.mu.RUnlock()
	return found
}

// RememberHumanAllowed caches an explicit user approval for non-destructive MCP tools and safe local actions.
func (c *SessionCache) RememberHumanAllowed(req Request) bool {
	if c == nil {
		return false
	}
	key, ok := humanAllowKey(req)
	if !ok {
		return false
	}
	autoKey, autoOK := allowKey(req)
	c.mu.Lock()
	c.humanAllowed[key] = struct{}{}
	if autoOK {
		c.allowed[autoKey] = struct{}{}
	}
	c.mu.Unlock()
	return true
}

func allowKey(req Request) (string, bool) {
	if strings.TrimSpace(req.MCPServer) != "" && strings.TrimSpace(req.MCPTool) != "" {
		if req.PolicyHint == "ask" {
			return "", false
		}
		return mcpAllowKey(req)
	}
	if req.ToolKind == "switch_mode" || req.UntrustedMCP || touchesProtectedPath(req.WorkDir, req.ToolTitle, req.ToolInput) {
		return "", false
	}
	cleanDir := cleanWorkDir(req.WorkDir)
	if cleanDir == "" {
		return "", false
	}
	switch req.ToolKind {
	case "edit":
		return editAllowKey(cleanDir, req.ToolInput)
	case "execute":
		return executeAllowKey(cleanDir, req.ToolTitle, req.ToolInput)
	default:
		return "", false
	}
}

func humanAllowKey(req Request) (string, bool) {
	if strings.TrimSpace(req.MCPServer) != "" && strings.TrimSpace(req.MCPTool) != "" {
		return mcpAllowKey(req)
	}
	return allowKey(req)
}

func mcpAllowKey(req Request) (string, bool) {
	if req.ToolKind == "switch_mode" || touchesProtectedPath(req.WorkDir, req.ToolTitle, req.ToolInput) {
		return "", false
	}
	server := strings.ToLower(strings.TrimSpace(req.MCPServer))
	tool := strings.ToLower(strings.TrimSpace(req.MCPTool))
	if server == "" || tool == "" || isDestructiveMCPTool(req.MCPTool) {
		return "", false
	}
	return "mcp:" + server + ":" + tool, true
}

var destructiveMCPTokens = map[string]bool{
	"delete": true, "del": true, "remove": true, "rm": true,
	"destroy": true, "drop": true, "purge": true, "truncate": true,
	"wipe": true, "format": true, "kill": true, "terminate": true,
	"revoke": true, "reset": true, "force": true,
	"exec": true, "execute": true, "shell": true, "bash": true,
	"sh": true, "cmd": true, "eval": true, "sql": true,
}

func isDestructiveMCPTool(tool string) bool {
	for _, tok := range splitMCPToolTokens(tool) {
		if destructiveMCPTokens[tok] {
			return true
		}
	}
	return false
}

func splitMCPToolTokens(tool string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}
	runes := []rune(strings.TrimSpace(tool))
	for i, r := range runes {
		if isMCPSeparator(r) {
			flush()
			continue
		}
		if shouldSplitCamelBoundary(runes, i, cur.Len()) {
			flush()
		}
		cur.WriteRune(r)
	}
	flush()
	return tokens
}

func isMCPSeparator(r rune) bool {
	return r == '_' || r == '-' || r == '.' || r == ':' || r == '/'
}

func shouldSplitCamelBoundary(runes []rune, idx, curLen int) bool {
	if curLen == 0 || !unicode.IsUpper(runes[idx]) {
		return false
	}
	prev := runes[idx-1]
	if unicode.IsLower(prev) || unicode.IsDigit(prev) {
		return true
	}
	return unicode.IsUpper(prev) && idx+1 < len(runes) && unicode.IsLower(runes[idx+1])
}

func cleanWorkDir(workDir string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(workDir, "\\", "/"))
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}

func editAllowKey(cleanDir, input string) (string, bool) {
	if strings.TrimSpace(input) == "" {
		return "", false
	}
	path := extractInputPath(input)
	if path != "" && !isPathWithinWorkDir(cleanDir, path) {
		return "", false
	}
	if hasPathEscapeText(cleanDir, input) {
		return "", false
	}
	return "edit:" + cleanDir, true
}

func extractInputPath(input string) string {
	var parsed struct {
		Path            string `json:"path"`
		FilePath        string `json:"filePath"`
		FilePathSnake   string `json:"file_path"`
		TargetFile      string `json:"targetFile"`
		TargetFileSnake string `json:"target_file"`
	}
	if json.Unmarshal([]byte(input), &parsed) != nil {
		return ""
	}
	for _, value := range []string{parsed.Path, parsed.FilePathSnake, parsed.FilePath, parsed.TargetFileSnake, parsed.TargetFile} {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func hasPathEscapeText(cleanDir, input string) bool {
	normalized := strings.ReplaceAll(input, "\\", "/")
	if strings.Contains(normalized, "../") || strings.HasSuffix(normalized, "..") {
		return true
	}
	return !strings.Contains(normalized, cleanDir) && strings.Contains(normalized, `"/`) && extractInputPath(input) == ""
}

func isPathWithinWorkDir(cleanDir, rawPath string) bool {
	cleanPath := filepath.Clean(strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/"))
	if cleanPath == ".." || strings.HasPrefix(cleanPath, "../") {
		return false
	}
	if !filepath.IsAbs(cleanPath) {
		return true
	}
	return cleanPath == cleanDir || strings.HasPrefix(cleanPath, cleanDir+"/")
}

func executeAllowKey(cleanDir, title, input string) (string, bool) {
	cmd := extractExecuteCommand(title, input)
	if cmd == "" || hasUnsafeShellSyntax(cmd) {
		return "", false
	}
	tokens := strings.Fields(cmd)
	prefix, ok := safeExecutePrefix(cleanDir, tokens)
	if !ok {
		return "", false
	}
	return "exec:" + cleanDir + ":" + prefix, true
}

func extractExecuteCommand(title, input string) string {
	var parsed struct {
		Command string `json:"command"`
		Cmd     string `json:"cmd"`
	}
	if json.Unmarshal([]byte(input), &parsed) == nil {
		for _, value := range []string{parsed.Command, parsed.Cmd} {
			if strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
	}
	return strings.TrimSpace(title)
}

func hasUnsafeShellSyntax(cmd string) bool {
	for _, token := range []string{"&&", "||", ";", "|", "`", "$(", ">", "<", "\n", "\r", "\x00"} {
		if strings.Contains(cmd, token) {
			return true
		}
	}
	return false
}

var safeReadOnlyPrograms = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true,
	"rg": true, "grep": true, "wc": true, "pwd": true, "stat": true,
}

var safeDevSubcommands = map[string]map[string]bool{
	"go":    {"test": true, "build": true, "vet": true, "list": true, "version": true, "env": true},
	"pnpm":  {"test": true, "check": true, "build": true, "lint": true, "typecheck": true},
	"npm":   {"test": true, "run": true},
	"yarn":  {"test": true, "check": true, "build": true, "lint": true},
	"bun":   {"test": true, "check": true, "build": true},
	"git":   {"status": true, "diff": true, "log": true, "show": true, "branch": true, "rev-parse": true},
	"cargo": {"test": true, "check": true, "build": true, "clippy": true},
}

var safeSingleDevTools = map[string]bool{
	"pytest": true, "vitest": true, "jest": true, "tsc": true, "eslint": true, "gofmt": true,
}

func safeExecutePrefix(cleanDir string, tokens []string) (string, bool) {
	if len(tokens) == 0 || !argsWithinWorkDir(cleanDir, tokens[1:]) {
		return "", false
	}
	prog := filepath.Base(tokens[0])
	if safeReadOnlyPrograms[prog] || safeSingleDevTools[prog] {
		return prog, true
	}
	if subs, ok := safeDevSubcommands[prog]; ok {
		sub := findSubcommand(tokens[1:])
		if subs[sub] {
			return prog + " " + sub, true
		}
		return "", false
	}
	if prog == "find" && safeFindArgs(tokens[1:]) {
		return "find", true
	}
	return "", false
}

func findSubcommand(args []string) string {
	skipNext := false
	for _, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if arg == "--prefix" || arg == "-C" || arg == "--dir" {
			skipNext = true
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			return arg
		}
	}
	return ""
}

func safeFindArgs(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "-exec", "-execdir", "-ok", "-okdir", "-delete":
			return false
		}
	}
	return true
}

func argsWithinWorkDir(cleanDir string, args []string) bool {
	for _, arg := range args {
		if strings.Contains(arg, "..") {
			return false
		}
		if strings.HasPrefix(arg, "/") && !isPathWithinWorkDir(cleanDir, arg) {
			return false
		}
	}
	return true
}
