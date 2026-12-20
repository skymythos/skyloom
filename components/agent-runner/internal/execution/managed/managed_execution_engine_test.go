package managed

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	taskruntime "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/runtime"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func testManagedPollUntil(t *testing.T, timeout, interval time.Duration, check func() bool, onTimeout func()) {
	t.Helper()
	if check() {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if check() {
				return
			}
		case <-timer.C:
			if check() {
				return
			}
			onTimeout()
			return
		}
	}
}

func TestSupervisorManagedEngineRunsSingleWorkNodeInConversationWorkspace(t *testing.T) {
	workspace := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.Walk(workspace, func(path string, info os.FileInfo, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	engine := NewSupervisorManagedEngine("user-1", t.TempDir(), nil)
	request := managedEngineTestRequest()
	started, err := engine.Start(t.Context(), request, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if started.State != managedrole.StateWorking {
		t.Fatalf("start state = %q", started.State)
	}

	var completed managedrole.Execution
	testManagedPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		completed, err = engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: started.ExecutionID})
		if err != nil {
			t.Fatal(err)
		}
		return completed.State == managedrole.StateCompleted
	}, func() {})
	if completed.State != managedrole.StateCompleted || completed.Text == "" {
		t.Fatalf("execution = %#v", completed)
	}
	if _, err := os.Stat(filepath.Join(workspace, ".fusion", "managed-executions", started.ExecutionID, "state.json")); err != nil {
		t.Fatalf("durable managed execution state missing: %v", err)
	}
	for _, name := range []string{"agent-execution-manifest.yaml", "profile.json", "mcp.json"} {
		if _, err := os.Stat(filepath.Join(workspace, name)); !os.IsNotExist(err) {
			t.Fatalf("control file leaked into Conversation root: %s", name)
		}
	}
}

func TestSupervisorManagedEngineRunsThroughACPProtocol(t *testing.T) {
	workspace := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.Walk(workspace, func(path string, info os.FileInfo, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	helper := filepath.Join(t.TempDir(), "fake-acp")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nGO_WANT_MANAGED_ACP_HELPER=1 exec \""+os.Args[0]+"\" -test.run=TestManagedACPHelper -- \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	engine := NewSupervisorManagedEngine("user-1", t.TempDir(), ProductionManagedRuntimeFactory(taskruntime.ACPConfig{AgentBridge: helper, NativeCommands: map[string]string{"codex": helper, "claude": helper}, Commands: map[string][]string{"codex": agentruntime.CommandOverride("codex", helper), "claude": agentruntime.CommandOverride("claude", helper)}}))
	request := managedEngineTestRequest()
	started, err := engine.Start(t.Context(), request, workspace)
	if err != nil {
		t.Fatal(err)
	}
	var result managedrole.Execution
	testManagedPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		result, err = engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: started.ExecutionID})
		if err != nil {
			t.Fatal(err)
		}
		return result.State != managedrole.StateWorking
	}, func() {})
	if result.State != managedrole.StateCompleted || !strings.Contains(result.Text, "ACP managed role result") {
		t.Fatalf("execution = %#v", result)
	}
}

func TestSupervisorManagedEngineLoadsPinnedSkillIntoACPHome(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	file, _ := writer.Create("SKILL.md")
	_, _ = file.Write([]byte("---\nname: reviewer\ndescription: Review the current workspace.\nversion: 1.0.0\n---\n\n# reviewer\n"))
	_ = writer.Close()
	digest := sha256.Sum256(archive.Bytes())
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer download-token" {
			http.Error(w, "forbidden", 403)
			return
		}
		_, _ = w.Write(archive.Bytes())
	}))
	defer registry.Close()
	workspace := t.TempDir()
	helper := filepath.Join(t.TempDir(), "fake-acp")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nGO_WANT_MANAGED_ACP_HELPER=1 GO_EXPECT_MANAGED_SKILL=1 exec \""+os.Args[0]+"\" -test.run=TestManagedACPHelper -- \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	engine := NewSupervisorManagedEngine("user-1", t.TempDir(), ProductionManagedRuntimeFactory(taskruntime.ACPConfig{AgentBridge: helper, NativeCommands: map[string]string{"codex": helper, "claude": helper}, Commands: map[string][]string{"codex": agentruntime.CommandOverride("codex", helper), "claude": agentruntime.CommandOverride("claude", helper)}}))
	request := managedEngineTestRequest()
	request.Capabilities = runnerv1.CapabilityLock{Version: runnerv1.CapabilityLockVersion, Skills: []runnerv1.SkillBundleLock{{ID: "reviewer", SkillName: "reviewer", Version: "1.0.0", Digest: "sha256:" + hex.EncodeToString(digest[:]), DownloadURL: registry.URL, EntryPoint: "SKILL.md", Required: true}}, StageProfiles: []runnerv1.StageCapabilityProfile{{WorkNodeID: managedWorkNodeID, Skills: []string{"reviewer"}}}}
	request.CapabilityDownloadToken = "download-token"
	started, err := engine.Start(t.Context(), request, workspace)
	if err != nil {
		t.Fatal(err)
	}
	done := false
	testManagedPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		result, getErr := engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: started.ExecutionID})
		if getErr != nil {
			t.Fatal(getErr)
		}
		if result.State == managedrole.StateCompleted {
			done = true
			return true
		}
		if result.State == managedrole.StateFailed {
			t.Fatalf("execution failed: %#v", result)
		}
		return false
	}, func() {
		t.Fatal("ACP execution did not complete")
	})
	if done {
		return
	}
}

func TestManagedSkillMaterializationRecoversAfterLaterSkillFailure(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	file, _ := writer.Create("SKILL.md")
	_, _ = file.Write([]byte("---\nname: reviewer\ndescription: Review workspace.\nversion: 1.0.0\n---\n\n# reviewer\n"))
	_ = writer.Close()
	digest := sha256.Sum256(archive.Bytes())
	secondReady := false
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/two" && !secondReady {
			http.Error(w, "later bundle unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(archive.Bytes())
	}))
	defer registry.Close()
	request := managedEngineTestRequest()
	request.CapabilityDownloadToken = "token"
	request.Capabilities.Skills = []runnerv1.SkillBundleLock{{ID: "one", SkillName: "one", Version: "1.0.0", Digest: "sha256:" + hex.EncodeToString(digest[:]), DownloadURL: registry.URL + "/one", EntryPoint: "SKILL.md", Required: true}, {ID: "two", SkillName: "two", Version: "1.0.0", Digest: "sha256:" + hex.EncodeToString(digest[:]), DownloadURL: registry.URL + "/two", EntryPoint: "SKILL.md", Required: true}}
	engine, runtimeRoot := NewSupervisorManagedEngine("user-1", t.TempDir(), nil), t.TempDir()
	if err := engine.materializeSkills(t.Context(), runtimeRoot, request); err == nil {
		t.Fatal("later Skill failure was not reported")
	}
	secondReady = true
	if err := engine.materializeSkills(t.Context(), runtimeRoot, request); err != nil {
		t.Fatalf("retry did not reuse verified first Skill: %v", err)
	}
	for _, skill := range []string{"one", "two"} {
		for _, home := range []string{".codex", ".claude", filepath.Join(".pi", "agent")} {
			link := filepath.Join(runtimeRoot, "worknodes", managedWorkNodeID, "agent-home", home, "skills", skill)
			if target, err := os.Readlink(link); err != nil || !strings.HasSuffix(target, filepath.Join("skills", skill)) {
				t.Fatalf("link %s = %q, %v", link, target, err)
			}
		}
	}
}

func TestSupervisorManagedEnginePassesTwoIsolatedRemoteMCPsToACP(t *testing.T) {
	workspace, tools := t.TempDir(), t.TempDir()
	acpHelper, proxyHelper := filepath.Join(tools, "fake-acp"), filepath.Join(tools, "fake-mcp-proxy")
	_ = os.WriteFile(acpHelper, []byte("#!/bin/sh\nGO_WANT_MANAGED_ACP_HELPER=1 GO_EXPECT_TWO_MCP=1 exec \""+os.Args[0]+"\" -test.run=TestManagedACPHelper -- \"$@\"\n"), 0o700)
	_ = os.WriteFile(proxyHelper, []byte("#!/bin/sh\nGO_WANT_MANAGED_MCP_PROXY=1 exec \""+os.Args[0]+"\" -test.run=TestManagedMCPProxyHelper -- \"$@\"\n"), 0o700)
	engine := NewSupervisorManagedEngine("user-1", t.TempDir(), ProductionManagedRuntimeFactory(taskruntime.ACPConfig{AgentBridge: acpHelper, NativeCommands: map[string]string{"codex": acpHelper, "claude": acpHelper}, Commands: map[string][]string{"codex": agentruntime.CommandOverride("codex", acpHelper), "claude": agentruntime.CommandOverride("claude", acpHelper)}}))
	t.Cleanup(engine.Close)
	setTestMCPProxyCommand(engine, proxyHelper)
	request := managedEngineTestRequest()
	request.Capabilities = runnerv1.CapabilityLock{Version: runnerv1.CapabilityLockVersion, RemoteMCP: []runnerv1.RemoteMCPLock{{ID: "one", ServerName: "one", Version: "1.0.0", URL: "https://one.example", Transport: "streamable-http", EndpointPath: "/mcp", HealthPath: "/healthz", EgressProxyURL: "http://proxy.internal", EgressProxyTaskID: "lease-one", EgressProxyTokenEnv: "TOKEN_ONE"}, {ID: "two", ServerName: "two", Version: "1.0.0", URL: "https://two.example", Transport: "sse", EndpointPath: "/sse", HealthPath: "/healthz", EgressProxyURL: "http://proxy.internal", EgressProxyTaskID: "lease-two", EgressProxyTokenEnv: "TOKEN_TWO"}}, StageProfiles: []runnerv1.StageCapabilityProfile{{WorkNodeID: managedWorkNodeID, MCP: []string{"one", "two"}}}}
	request.MCPSecrets = map[string]map[string]string{"one": {"TOKEN_ONE": "secret-one"}, "two": {"TOKEN_TWO": "secret-two"}}
	started, err := engine.Start(t.Context(), request, workspace)
	if err != nil {
		t.Fatal(err)
	}
	done := false
	testManagedPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		result, getErr := engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: started.ExecutionID})
		if getErr != nil {
			t.Fatal(getErr)
		}
		if result.State == managedrole.StateCompleted {
			done = true
			return true
		}
		if result.State == managedrole.StateFailed {
			t.Fatalf("execution failed")
		}
		return false
	}, func() {
		t.Fatal("execution did not complete")
	})
	if done {
		return
	}
}

// startMCPProxies 必须把 Gateway 来源传给代理；普通远端没有出口代理，不能注入来源。
func TestStartMCPProxiesInjectsGatewayOriginOnlyForGatewayBindings(t *testing.T) {
	for _, test := range []struct {
		name    string
		gateway bool
		want    string
	}{
		{name: "gateway", gateway: true, want: "http://gateway.internal:8093"},
		{name: "ordinary", gateway: false, want: ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			tools := t.TempDir()
			originFile := filepath.Join(tools, "origin")
			proxyHelper := filepath.Join(tools, "fake-mcp-proxy")
			script := "#!/bin/sh\nprintf '%s' \"$FUSION_MCP_PROXY_GATEWAY_ORIGIN\" > \"" + originFile + "\"\nGO_WANT_MANAGED_MCP_PROXY=1 exec \"" + os.Args[0] + "\" -test.run=TestManagedMCPProxyHelper -- \"$@\"\n"
			if err := os.WriteFile(proxyHelper, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			engine := NewSupervisorManagedEngine("user-1", t.TempDir(), nil)
			t.Cleanup(engine.Close)
			setTestMCPProxyCommand(engine, proxyHelper)
			request := managedEngineTestRequest()
			request.Capabilities = runnerv1.CapabilityLock{Version: runnerv1.CapabilityLockVersion, RemoteMCP: []runnerv1.RemoteMCPLock{{
				ID: "asset", ServerName: "asset", Version: "0.0.0-save.1", URL: "http://gateway.internal:8093/mcp/" + strings.Repeat("a", 64),
				Transport: "streamable-http", EndpointPath: "/mcp", HealthPath: "/healthz", MCPGateway: test.gateway,
				CredentialHeaders: map[string]string{"Authorization": "LEASE"}, EgressProxyURL: "http://proxy.internal", EgressProxyTaskID: "task", EgressProxyTokenEnv: "EGRESS_TOKEN",
			}}, StageProfiles: []runnerv1.StageCapabilityProfile{{WorkNodeID: managedWorkNodeID, MCP: []string{"asset"}}}}
			request.MCPSecrets = map[string]map[string]string{"asset": {"LEASE": "Bearer lease", "EGRESS_TOKEN": "egress"}}
			ctx, cancel := context.WithCancel(t.Context())
			addresses, wait, err := engine.startMCPProxies(ctx, request)
			if err != nil {
				cancel()
				t.Fatal(err)
			}
			if got := addresses["asset"]; !strings.HasPrefix(got, "http://127.0.0.1:") || !strings.HasSuffix(got, "/mcp") {
				t.Fatalf("proxy address = %q", got)
			}
			observed, err := os.ReadFile(originFile)
			if err != nil {
				t.Fatalf("read proxy origin: %v", err)
			}
			if string(observed) != test.want {
				t.Fatalf("proxy origin = %q, want %q", observed, test.want)
			}
			cancel()
			wait()
		})
	}
}

func TestRemoteMCPProxyEnvironmentRejectsInvalidGatewayBinding(t *testing.T) {
	if _, err := remoteMCPProxyEnvironment("127.0.0.1:1", runnerv1.RemoteMCPLock{ID: "asset", MCPGateway: true, URL: "not-a-url"}, nil); err == nil {
		t.Fatal("invalid Gateway binding was accepted")
	}
}

func TestManagedMCPProxyHelper(t *testing.T) {
	if os.Getenv("GO_WANT_MANAGED_MCP_PROXY") != "1" {
		return
	}
	server := &http.Server{Addr: os.Getenv("FUSION_MCP_PROXY_LISTEN"), Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })}
	if err := server.ListenAndServe(); err != nil {
		os.Exit(2)
	}
}

func TestSupervisorManagedEngineRestartReadsDurableTerminalBeforeProvisioning(t *testing.T) {
	workspace := t.TempDir()
	request := managedEngineTestRequest()
	first := NewSupervisorManagedEngine("user-1", t.TempDir(), nil)
	t.Cleanup(first.Close)
	started, err := first.Start(t.Context(), request, workspace)
	if err != nil {
		t.Fatal(err)
	}
	testManagedPollUntil(t, 10*time.Second, 10*time.Millisecond, func() bool {
		result, getErr := first.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: started.ExecutionID})
		if getErr != nil {
			t.Fatal(getErr)
		}
		return result.State == managedrole.StateCompleted
	}, func() {
		t.Fatal("first execution did not complete")
	})
	request.Capabilities = runnerv1.CapabilityLock{Version: runnerv1.CapabilityLockVersion, Skills: []runnerv1.SkillBundleLock{{ID: "offline", SkillName: "offline", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("0", 64), DownloadURL: "http://127.0.0.1:1/offline", EntryPoint: "SKILL.md", Required: true}}, StageProfiles: []runnerv1.StageCapabilityProfile{{WorkNodeID: managedWorkNodeID, Skills: []string{"offline"}}}}
	request.CapabilityDownloadToken = "expired"
	second := NewSupervisorManagedEngine("user-1", t.TempDir(), nil)
	t.Cleanup(second.Close)
	recovered, err := second.Start(t.Context(), request, workspace)
	if err != nil || recovered.State != managedrole.StateCompleted {
		t.Fatalf("recovered = %#v, %v", recovered, err)
	}
}

func TestManagedACPHelper(t *testing.T) {
	if os.Getenv("GO_WANT_MANAGED_ACP_HELPER") != "1" {
		return
	}
	decoder, encoder := bufio.NewScanner(os.Stdin), json.NewEncoder(os.Stdout)
	if os.Getenv("GO_EXPECT_MANAGED_SKILL") == "1" {
		if raw, err := os.ReadFile(filepath.Join(os.Getenv("CODEX_HOME"), "skills", "reviewer", "SKILL.md")); err != nil || !strings.Contains(string(raw), "reviewer") {
			os.Exit(9)
		}
	}
	workDir := ""
	for decoder.Scan() {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(decoder.Bytes(), &request) != nil {
			os.Exit(2)
		}
		switch request.Method {
		case "initialize":
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{}, "authMethods": []any{}}})
		case "authenticate":
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{}})
		case "session/new":
			var params struct {
				Cwd        string            `json:"cwd"`
				MCPServers []json.RawMessage `json:"mcpServers"`
			}
			_ = json.Unmarshal(request.Params, &params)
			workDir = params.Cwd
			if os.Getenv("GO_EXPECT_TWO_MCP") == "1" {
				if len(params.MCPServers) != 2 {
					os.Exit(10)
				}
				for _, raw := range params.MCPServers {
					var server map[string]any
					_ = json.Unmarshal(raw, &server)
					address, _ := server["url"].(string)
					response, err := http.Get(address)
					if err != nil || response.StatusCode != 200 {
						os.Exit(11)
					}
					_ = response.Body.Close()
				}
			}
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"sessionId": "managed-test"}})
		case "session/prompt":
			attempt := filepath.Dir(os.Getenv("FUSION_STAGE_CONTEXT_FILE"))
			if attempt == "." || workDir == "" {
				os.Exit(3)
			}
			result := "# Stage Summary\n\n## 结果 / Outcome\n\nACP managed role result\n\n## 文件 / Files\n\n- `managed-role-result.md`\n\n## 链接 / Links\n\n- 无 / None\n\n## 验证 / Verification\n\n- ACP protocol completed.\n\n## 风险与后续 / Risks and follow-ups\n\n- 无 / None\n"
			_ = os.WriteFile(filepath.Join(attempt, "result.md"), []byte(result), 0o600)
			_ = os.MkdirAll(filepath.Join(attempt, "outputs"), 0o700)
			_ = os.WriteFile(filepath.Join(attempt, "outputs", "managed-role-result.md"), []byte("ACP managed role result"), 0o600)
			_ = os.WriteFile(filepath.Join(attempt, "artifacts.json"), []byte(`{"artifacts":[{"name":"managed-role-result.md","path":"managed-role-result.md"}]}`), 0o600)
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"stopReason": "end_turn"}})
		default:
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32601, "message": "unknown"}})
		}
	}
	os.Exit(0)
}

func TestSupervisorManagedEngineRejectsLocalMCP(t *testing.T) {
	request := managedEngineTestRequest()
	request.Capabilities = runnerv1.CapabilityLock{Version: runnerv1.CapabilityLockVersion, LocalMCP: []runnerv1.LocalMCPLock{{ID: "local/tool", ServerName: "tool", Version: "1.0.0"}}}
	if _, err := NewSupervisorManagedEngine("user-1", t.TempDir(), nil).Start(t.Context(), request, t.TempDir()); err == nil {
		t.Fatal("Local MCP was accepted")
	}
}

func TestNonSecretRequestDigestIgnoresTransientGitCredentials(t *testing.T) {
	request := managedEngineTestRequest()
	request.GitCredentials = []agentbotv1.GitCredential{{ScopeURL: "https://git.example/team/repository", Username: "octo", Token: "first-token", Identity: "credential-revision-1"}}
	first := nonSecretRequestDigest(request)
	request.GitCredentials[0].Token = "rotated-token"
	if got := nonSecretRequestDigest(request); got != first {
		t.Fatalf("token rotation changed retry digest: %q != %q", got, first)
	}
	request.GitCredentials[0].Identity = "credential-revision-2"
	if got := nonSecretRequestDigest(request); got != first {
		t.Fatalf("credential identity change changed retry digest: %q != %q", got, first)
	}
	request.GitCredentials = nil
	if got := nonSecretRequestDigest(request); got != first {
		t.Fatalf("credential revocation changed retry digest: %q != %q", got, first)
	}
}

func setTestMCPProxyCommand(engine *supervisorManagedEngine, binary string) {
	engine.newMCPProxyCommand = func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, binary)
	}
}

func managedEngineTestRequest() managedrole.StartRequest {
	return managedrole.StartRequest{InvocationID: "invocation-1", WorkspaceID: "workspace-1", ConversationID: "conversation-1", SessionID: "session-1", TurnID: "turn-1", ReleaseID: "release-1", ReleaseDigest: "sha256:test", RolePrompt: "你是代码审查员。", Instruction: "检查当前工作区并给出结论。", Model: managedrole.Model{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, ProviderID: "openai", ModelID: "gpt-test", Protocol: string(runnerv1.ModelProtocolOpenAIResponses), BaseURL: "https://gateway.example/v1", APIKey: "secret"}}
}
