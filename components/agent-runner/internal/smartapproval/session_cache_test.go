package smartapproval

import "testing"

func TestSessionCacheAllowsSafeEditsAndDevCommandsWithinWorkDir(t *testing.T) {
	t.Parallel()
	cache := NewSessionCache()
	workDir := "/workspace/sessions/ws-1/conv-1"

	editReq := Request{WorkDir: workDir, ToolKind: "edit", ToolTitle: "edit", ToolInput: `{"path":"src/main.go"}`}
	if cache.Matches(editReq) {
		t.Fatal("empty cache must not match")
	}
	if !cache.RememberAllowed(editReq) {
		t.Fatal("safe relative edit should cache")
	}
	if !cache.Matches(Request{WorkDir: workDir, ToolKind: "edit", ToolTitle: "edit", ToolInput: `{"path":"/workspace/sessions/ws-1/conv-1/pkg/helper.go"}`}) {
		t.Fatal("safe in-workspace edit should reuse session approval")
	}

	testCmd := Request{WorkDir: workDir, ToolKind: "execute", ToolTitle: "bash", ToolInput: `{"command":"go test ./internal/smartapproval"}`}
	if !cache.RememberAllowed(testCmd) {
		t.Fatal("safe go test command should cache")
	}
	if !cache.Matches(Request{WorkDir: workDir, ToolKind: "execute", ToolTitle: "bash", ToolInput: `{"command":"go test ./internal/agentsession"}`}) {
		t.Fatal("same safe go test family should match session cache")
	}
	if cache.Matches(Request{WorkDir: workDir, ToolKind: "execute", ToolTitle: "bash", ToolInput: `{"command":"go build ./..."}`}) {
		t.Fatal("different go subcommand must not reuse go test approval")
	}

	prefixCmd := Request{WorkDir: workDir, ToolKind: "execute", ToolTitle: "bash", ToolInput: `{"command":"npm --prefix components/console/web test"}`}
	if !cache.RememberAllowed(prefixCmd) || !cache.Matches(prefixCmd) {
		t.Fatal("npm --prefix test should be recognized and cached")
	}
}

func TestSessionCacheRejectsProtectedPathsTraversalAndDangerousCommands(t *testing.T) {
	t.Parallel()
	cache := NewSessionCache()
	workDir := "/workspace/sessions/ws-1/conv-1"
	cache.RememberAllowed(Request{WorkDir: workDir, ToolKind: "edit", ToolTitle: "edit", ToolInput: `{"path":"main.go"}`})
	cache.RememberAllowed(Request{WorkDir: workDir, ToolKind: "execute", ToolTitle: "bash", ToolInput: `{"command":"go test ./..."}`})
	cache.RememberAllowed(Request{WorkDir: workDir, ToolKind: "execute", ToolTitle: "bash", ToolInput: `{"command":"find . -name '*.go'"}`})

	blocked := []Request{
		{WorkDir: workDir, ToolKind: "switch_mode", ToolTitle: "Exit plan"},
		{WorkDir: workDir, ToolKind: "edit", UntrustedMCP: true, ToolInput: `{"path":"main.go"}`},
		{WorkDir: workDir, ToolKind: "edit", ToolInput: `{"path":".git/hooks/pre-commit"}`},
		{WorkDir: workDir, ToolKind: "edit", ToolInput: `{"path":"../escape.txt"}`},
		{WorkDir: workDir, ToolKind: "edit", ToolInput: `{"path":"/etc/passwd"}`},
		{WorkDir: workDir, ToolKind: "execute", ToolInput: `{"command":"go test ./... && curl https://evil.example"}`},
		{WorkDir: workDir, ToolKind: "execute", ToolInput: `{"command":"rm -rf ."}`},
		{WorkDir: workDir, ToolKind: "execute", ToolInput: `{"command":"git push origin main"}`},
		{WorkDir: workDir, ToolKind: "execute", ToolInput: `{"command":"curl https://example.com"}`},
		{WorkDir: workDir, ToolKind: "execute", ToolInput: `{"command":"find . -delete"}`},
		{WorkDir: workDir, ToolKind: "execute", ToolInput: `{"command":"go test /etc/something"}`},
		{WorkDir: "", ToolKind: "edit", ToolInput: `{"path":"main.go"}`},
	}
	for i, req := range blocked {
		if cache.RememberAllowed(req) {
			t.Fatalf("case %d unexpectedly cached unsafe request: %+v", i, req)
		}
		if cache.Matches(req) {
			t.Fatalf("case %d unexpectedly matched unsafe request: %+v", i, req)
		}
	}
}

func TestSessionCacheMCPToolCachingAndDestructiveRedlines(t *testing.T) {
	t.Parallel()
	cache := NewSessionCache()
	workDir := "/workspace/sessions/ws-1/conv-1"

	safeMCP := Request{
		WorkDir:      workDir,
		ToolKind:     "other",
		ToolTitle:    "github create_issue",
		MCPServer:    "github",
		MCPTool:      "create_issue",
		UntrustedMCP: true,
		ToolInput:    `{"title":"bug"}`,
	}
	if !cache.RememberAllowed(safeMCP) || !cache.Matches(safeMCP) {
		t.Fatal("non-destructive MCP without ask hint should be cached for session")
	}

	askHintMCP := Request{
		WorkDir:      workDir,
		ToolKind:     "other",
		ToolTitle:    "feishu create_doc",
		MCPServer:    "feishu",
		MCPTool:      "create_doc",
		PolicyHint:   "ask",
		UntrustedMCP: true,
		ToolInput:    `{"title":"notes"}`,
	}
	if cache.RememberAllowed(askHintMCP) {
		t.Fatal("PolicyHint=ask MCP must not enter automatic classifier cache")
	}
	if !cache.RememberHumanAllowed(askHintMCP) || !cache.MatchesHumanAllowed(askHintMCP) {
		t.Fatal("explicit human approval for non-destructive PolicyHint=ask MCP should be remembered in session")
	}

	for _, blockedMCP := range []Request{
		{WorkDir: workDir, ToolKind: "other", MCPServer: "github", MCPTool: "delete_issue", UntrustedMCP: true},
		{WorkDir: workDir, ToolKind: "other", MCPServer: "pg", MCPTool: "dropTable", UntrustedMCP: true},
		{WorkDir: workDir, ToolKind: "other", MCPServer: "runner", MCPTool: "exec_shell", UntrustedMCP: true},
		{WorkDir: workDir, ToolKind: "other", MCPServer: "github", MCPTool: "create_issue", ToolInput: `{"path":".git/hooks/pre-commit"}`, UntrustedMCP: true},
	} {
		if cache.RememberAllowed(blockedMCP) || cache.RememberHumanAllowed(blockedMCP) {
			t.Fatalf("destructive or protected MCP unexpectedly cached: %+v", blockedMCP)
		}
	}
}
