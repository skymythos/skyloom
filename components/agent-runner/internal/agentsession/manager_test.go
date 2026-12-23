package agentsession

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const fixture = `
import json, os, sys
count=0; authenticated=False; mode='agent'; collaboration='default'
if os.environ.get('FUSION_LLM_GATEWAY_API_KEY'): authenticated=True
def config_options():
  return [
    {'id':'mode','category':'mode','type':'select','currentValue':mode,'options':[{'value':'agent','name':'Agent'},{'value':'read-only','name':'Read-only'},{'value':'agent-full-access','name':'Full Access'},{'value':'default','name':'Default'},{'value':'plan','name':'Plan'},{'value':'bypassPermissions','name':'Bypass'}]},
    {'id':'collaboration_mode','category':'collaboration_mode','type':'select','currentValue':collaboration,'options':[{'value':'default','name':'Default'},{'value':'plan','name':'Plan'}]}
  ]
for line in sys.stdin:
  x=json.loads(line); method=x.get('method'); rid=x.get('id'); p=x.get('params',{})
  if method=='initialize':
    if os.environ.get('EXPECT_SESSION_FAILURE')=='1':
      air=p.get('clientCapabilities',{}).get('_meta',{}).get('jetbrains',{}).get('air',{})
      assert air.get('version')==1 and 'sessionFailure' in air.get('capabilities',[])
    result={'protocolVersion':1,'agentCapabilities':{'loadSession':True},'authMethods':[]}
  elif method=='authenticate': authenticated=True; result={}
  elif method=='session/new': assert authenticated; open(os.path.join(os.getcwd(),'new-sessions'),'a').write('new\n'); result={'sessionId':'native-1','configOptions':config_options(),'modes':{'currentModeId':'default','availableModes':[{'id':'default','name':'Default'},{'id':'plan','name':'Plan'}]}}
  elif method=='session/load': result={'configOptions':config_options()}
  elif method=='session/set_config_option':
    if p.get('configId')=='collaboration_mode': collaboration=p.get('value')
    else: mode=p.get('value')
    open(os.path.join(os.getcwd(),'modes'),'a').write(str(p.get('value'))+'\n'); result={'configOptions':config_options()}
  elif method=='session/prompt':
    count += 1
    text=p['prompt'][0]['text']
    open(os.path.join(os.getcwd(),'turn.txt'),'a').write(text+'\n')
    if text in ('permission','switch-permission'):
      kind='switch_mode' if text=='switch-permission' else 'edit'
      print(json.dumps({'jsonrpc':'2.0','id':99,'method':'session/request_permission','params':{'sessionId':'native-1','toolCall':{'toolCallId':'tool-1','title':'write file','kind':kind},'options':[{'optionId':'once','name':'Allow once','kind':'allow_once'},{'optionId':'always','name':'Always','kind':'allow_always'}]}}),flush=True)
      decision=json.loads(sys.stdin.readline())
      expected='always' if text=='switch-permission' else 'once'
      assert decision['result']['outcome']['optionId']==expected
    if text=='cancel':
      while True:
        cancelled=json.loads(sys.stdin.readline())
        if cancelled.get('method')=='session/cancel': break
      open(os.path.join(os.getcwd(),'cancelled'),'w').write('yes')
      continue
    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'reply-'+str(count)}}}}),flush=True)
    if 'typed-secret-failure' in text:
      result={'stopReason':'end_turn','_meta':{'jetbrains':{'air':{'version':1,'sessionFailure':{'id':'turn-error','revision':1,'phase':'active','category':'provider_error','source':'codex','safeMessage':'Provider rejected secret.','retryable':False}}}}}
    elif 'typed-failure' in text:
      result={'stopReason':'end_turn','_meta':{'jetbrains':{'air':{'version':1,'sessionFailure':{'id':'turn-error','revision':1,'phase':'active','category':'provider_error','source':'codex','safeMessage':'The model rejected a requested tool.','retryable':False}}}}}
    elif 'cleared-failure' in text:
      result={'stopReason':'end_turn','_meta':{'jetbrains':{'air':{'version':1,'sessionFailure':{'id':'turn-error','revision':2,'phase':'cleared','category':'provider_error','source':'codex','safeMessage':'Old failure.','retryable':False}}}}}
    else: result={'stopReason':'end_turn'}
  elif method=='session/cancel': continue
  else: result={}
  print(json.dumps({'jsonrpc':'2.0','id':rid,'result':result}),flush=True)
`

func TestNativeConfigurationDirectoriesExistBeforeAdapterStarts(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	preflight := "import os\nfor key in ('CODEX_HOME', 'CLAUDE_CONFIG_DIR'):\n assert os.path.isdir(os.environ[key]), key + ' must exist before adapter startup'\n for name in ('skymythos-codegraph', 'skymythos-kg-query'):\n  assert os.path.isfile(os.path.join(os.environ[key], 'skills', name, 'SKILL.md')), name + ' must exist before adapter startup'\n"
	if err := os.WriteFile(script, []byte(preflight+fixture), 0700); err != nil {
		t.Fatal(err)
	}
	config := Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}}
	m, err := newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	first := runRequest(t, m.Handler(), "turn-1", "one")
	m.Close()
	if !strings.Contains(first, "reply-1") {
		t.Fatalf("first startup failed: %s", first)
	}
	// 升级前已存在的会话也必须补齐目录，不能只在创建 Conversation 时处理。
	home := filepath.Join(root, "sessions", "ws-1", "conv-1", ".agent-home")
	for _, name := range []string{".codex", ".claude"} {
		info, err := os.Stat(filepath.Join(home, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0700 {
			t.Fatalf("%s permissions=%v", name, info.Mode())
		}
		if err := os.RemoveAll(filepath.Join(home, name)); err != nil {
			t.Fatal(err)
		}
	}
	restored, err := newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	second := runRequest(t, restored.Handler(), "turn-2", "two")
	if !strings.Contains(second, "reply-1") {
		t.Fatalf("restored startup failed: %s", second)
	}
}

func TestConversationKeepsNativeProcessAndReplaysCompletedTurn(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	h := m.Handler()
	first := runRequest(t, h, "turn-1", "one")
	second := runRequest(t, h, "turn-2", "two")
	if !strings.Contains(first, "reply-1") || !strings.Contains(second, "reply-2") {
		t.Fatalf("first=%s second=%s", first, second)
	}
	replayed := runRequest(t, h, "turn-1", "must-not-run")
	if replayed != first {
		t.Fatalf("replay changed\n%s\n%s", first, replayed)
	}
	raw, err := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "turn.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "one\ntwo\n" {
		t.Fatalf("executed prompts=%q", raw)
	}
	assertSequences(t, first)
	assertSequences(t, second)
}

func TestProjectConversationsRunConcurrentlyAndCancelIndependently(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "projects", "ws-1", "project-1")
	if err := os.MkdirAll(project, 0o750); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "fixture.py")
	source := strings.Replace(fixture, "if text=='cancel':", "if text=='hold':\n      open(os.path.join(os.getcwd(),'project-started'),'w').write('yes')\n      while True:\n        cancelled=json.loads(sys.stdin.readline())\n        if cancelled.get('method')=='session/cancel': break\n      continue\n    if text=='cancel':", 1)
	if err := os.WriteFile(script, []byte(source), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}, ResolveWorkingDirectory: func(_ context.Context, _, _ string) (string, error) { return project, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	run := func(ctx context.Context, conversationID, turnID, prompt string) string {
		input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: conversationID, TurnID: turnID, RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: prompt, ActionMode: "automatic"}
		body, _ := json.Marshal(input)
		request := httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(body)).WithContext(ctx)
		request.Header.Set("X-Forwarded-User", "user-1")
		request.Header.Set("X-Fusion-Runtime-Generation", "7")
		response := httptest.NewRecorder()
		m.Handler().ServeHTTP(response, request)
		return response.Body.String()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan string, 1)
	go func() { done <- run(ctx, "conversation-a", "turn-a", "hold") }()
	testSessionPollUntil(t, 2*time.Second, 10*time.Millisecond, func() bool {
		_, err := os.Stat(filepath.Join(project, "project-started"))
		return err == nil
	}, func() {
		t.Fatal("first Project conversation did not start")
	})
	if output := run(context.Background(), "conversation-b", "turn-b", "continue"); !strings.Contains(output, "completed") {
		t.Fatalf("second Project conversation did not run concurrently: %s", output)
	}
	cancel()
	if output := <-done; !strings.Contains(output, "cancelled") {
		t.Fatalf("cancelled first conversation: %s", output)
	}
	if _, err := os.Stat(filepath.Join(project, "turn.txt")); err != nil {
		t.Fatalf("shared project cwd was not used: %v", err)
	}
}

func TestActiveTracksRealTurnButNotRetainedIdleProcess(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	slowFixture := strings.Replace(fixture, "import json, os, sys", "import json, os, sys, time", 1)
	slowFixture = strings.Replace(slowFixture, "count += 1", "count += 1; time.sleep(0.4)", 1)
	if err := os.WriteFile(script, []byte(slowFixture), 0700); err != nil {
		t.Fatal(err)
	}
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	done := make(chan string, 1)
	go func() { done <- runRequest(t, m.Handler(), "turn-active", "one") }()
	testSessionPollUntil(t, 2*time.Second, 10*time.Millisecond, m.Active, func() {
		t.Fatal("real Turn was never reported active")
	})
	if result := <-done; !strings.Contains(result, "completed") {
		t.Fatalf("turn result = %s", result)
	}
	if m.Active() {
		t.Fatal("completed Turn remained active")
	}
	m.mu.Lock()
	retained := len(m.live)
	m.mu.Unlock()
	if retained != 1 {
		t.Fatalf("retained idle runtimes = %d, want one reusable process", retained)
	}
}

func TestStartupFailureReportsBoundedRedactedStage(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "failure.py")
	modelSecret, inheritedSecret, mcpSecret := "model-secret-value", "inherited-secret-value", "mcp-secret-value"
	t.Setenv("UNRELATED_SERVICE_TOKEN", inheritedSecret)
	source := `import os,sys
sys.stderr.write("Authorization: Bearer " + os.environ["ANTHROPIC_AUTH_TOKEN"] + " inherited=" + os.environ["UNRELATED_SERVICE_TOKEN"] + " token=" + "` + mcpSecret + `" + " Authorization: Bearer unknown-credential postgres://user:db-password@database/fusion " + "x"*5000)
sys.stderr.flush()
sys.exit(7)
`
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"claude": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "claude", RuntimeGeneration: 7,
		Model: agentbotv1.Model{Protocol: "anthropic-messages", BaseURL: "http://gateway", APIKey: modelSecret, ModelID: "m"}, Prompt: "one", ActionMode: "confirm_each",
		MCPServers: []agentbotv1.MCPServer{{Name: "platform", URL: "http://control-plane/mcp", Headers: []agentbotv1.HTTPHeader{{Name: "Authorization", Value: "Bearer " + mcpSecret}}}}}
	body, _ := json.Marshal(input)
	request := httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response := httptest.NewRecorder()
	m.Handler().ServeHTTP(response, request)
	var event agentbotv1.Event
	for scanner := bufio.NewScanner(response.Body); scanner.Scan(); {
		if err = json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
	}
	if event.ErrorCode != "session_start_initialize_failed" || !strings.Contains(event.Text, "initialize") || !strings.Contains(string(event.Data), `"stage":"initialize"`) {
		t.Fatalf("failure event=%+v", event)
	}
	encoded, _ := json.Marshal(event)
	for _, secret := range []string{modelSecret, inheritedSecret, mcpSecret} {
		if bytes.Contains(encoded, []byte(secret)) {
			t.Fatalf("failure leaked secret %q: %s", secret, encoded)
		}
	}
	if bytes.Contains(encoded, []byte("unknown-credential")) || bytes.Contains(encoded, []byte("db-password")) {
		t.Fatalf("failure leaked unknown bearer credential: %s", encoded)
	}
	if len(event.Data) > maxStartupDiagnosticBytes+128 || !strings.Contains(string(event.Data), "[REDACTED]") {
		t.Fatalf("unsafe diagnostic size=%d data=%s", len(event.Data), event.Data)
	}
}

func TestStartupFailureEventPreservesStableStages(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"prepare", "command", "initialize", "authenticate", "new", "load"} {
		event := startupFailureEvent("session_start", &startupError{stage: stage, detail: "safe detail"}, agentbotv1.RunRequest{})
		if event.ErrorCode != "session_start_"+stage+"_failed" || event.Text != "ACP session startup failed during "+stage || !strings.Contains(string(event.Data), `"stage":"`+stage+`"`) {
			t.Fatalf("stage %s event=%+v", stage, event)
		}
	}
}

func TestStartupFailureRemovesSecretPrefixAtDiagnosticBoundary(t *testing.T) {
	for _, test := range []struct {
		name   string
		secret string
		input  agentbotv1.RunRequest
		env    []string
	}{
		{name: "request API key", secret: "request-api-key-that-must-not-leak", input: agentbotv1.RunRequest{Model: agentbotv1.Model{APIKey: "request-api-key-that-must-not-leak"}}},
		{name: "sensitive environment", secret: "environment-secret-that-must-not-leak", env: []string{"PRIVATE_AUTH_TOKEN=environment-secret-that-must-not-leak"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			const exposedPrefix = 13
			var stderr boundedDiagnostic
			payload := strings.Repeat("x", maxStartupDiagnosticBytes-exposedPrefix) + test.secret[:exposedPrefix] + test.secret[exposedPrefix:]
			if _, err := stderr.Write([]byte(payload)); err != nil {
				t.Fatal(err)
			}
			failure := startupFailureWithDiagnostic("initialize", errors.New("initialize failed"), &stderr, test.input, test.env)
			var startup *startupError
			if !errors.As(failure, &startup) {
				t.Fatalf("failure=%T %v", failure, failure)
			}
			if strings.Contains(startup.detail, test.secret[:exposedPrefix]) || len(startup.detail) > maxStartupDiagnosticBytes {
				t.Fatalf("unsafe boundary detail size=%d suffix=%q", len(startup.detail), startup.detail[len(startup.detail)-32:])
			}
		})
	}
}

func TestConversationReloadsRotatedBridgeGrantWithoutTreatingItAsModelSwitch(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	h := m.Handler()
	for index, grant := range []struct{ base, key, mcp string }{{"http://control-plane/bridge/one/v1", "grant-one", "mcp-one"}, {"http://control-plane/bridge/two/v1", "grant-two", "mcp-two"}} {
		input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: fmt.Sprintf("turn-%d", index+1), RuntimeID: "codex", RuntimeGeneration: 7,
			Model:  agentbotv1.Model{Protocol: "openai-responses", BaseURL: grant.base, APIKey: grant.key, ModelID: "platform-model", Identity: "gateway/4/7/provider/openai-responses/platform-model"},
			Prompt: "one", ActionMode: "confirm_each", MCPServers: []agentbotv1.MCPServer{{Name: "platform", URL: "http://control-plane/mcp", Headers: []agentbotv1.HTTPHeader{{Name: "Authorization", Value: "Bearer " + grant.mcp}}}}}
		if status := serveRun(t, h, input); status != http.StatusOK {
			t.Fatalf("turn %d status=%d", index+1, status)
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "new-sessions"))
	if err != nil || string(raw) != "new\n" {
		t.Fatalf("native session was replaced: %q err=%v", raw, err)
	}
	m.mu.Lock()
	nativeID := m.state.Conversations[key("ws-1", "conv-1")].NativeSessionID
	m.mu.Unlock()
	if nativeID != "native-1" {
		t.Fatalf("native session id=%q", nativeID)
	}
}

func TestAuthorizationAndRuntimeConflict(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}, "claude": {"python3", script}, "pi": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	body, _ := json.Marshal(agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one"})
	r := httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(body))
	r.Header.Set("X-Forwarded-User", "attacker")
	r.Header.Set("X-Fusion-Runtime-Generation", "7")
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d", w.Code)
	}
	_ = runRequest(t, m.Handler(), "turn-1", "one")
	var request agentbotv1.RunRequest
	_ = json.Unmarshal(body, &request)
	request.TurnID = "turn-2"
	request.RuntimeID = "claude"
	body, _ = json.Marshal(request)
	r = httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(body))
	r.Header.Set("X-Forwarded-User", "user-1")
	r.Header.Set("X-Fusion-Runtime-Generation", "7")
	w = httptest.NewRecorder()
	m.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	piRoot := t.TempDir()
	piScript := filepath.Join(piRoot, "pi-fixture.py")
	piSource := strings.Replace(
		fixture,
		"{'id':'collaboration_mode','category':'collaboration_mode','type':'select','currentValue':collaboration,'options':[{'value':'default','name':'Default'},{'value':'plan','name':'Plan'}]}",
		"{'id':'collaboration_mode','category':'collaboration_mode','type':'select','currentValue':collaboration,'options':[{'value':'default','name':'Default'},{'value':'plan','name':'Plan'}]},\n    {'id':'model','category':'model','type':'select','currentValue':'m','options':[{'value':'m','name':'m'}]}",
		1,
	)
	_ = os.WriteFile(piScript, []byte(piSource), 0700)
	piManager, err := newTestManager(Config{Root: piRoot, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"pi": {"python3", piScript}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = piManager.Close() }()
	request.ConversationID = "conv-pi"
	request.TurnID = "turn-pi-1"
	request.RuntimeID = "pi"
	request.ActionMode = "automatic"
	request.Model.ProviderID = "openai"
	request.Model.Protocol = "openai-responses"
	if events := decodeSidecarEvents(t, []byte(serveRunBody(t, piManager.Handler(), request))); events[len(events)-1].Kind != "completed" {
		t.Fatalf("Pi baseline session failed: %+v", events)
	}
	request.TurnID = "turn-pi-2"
	request.Model.Protocol = "openai-chat-completions"
	if events := decodeSidecarEvents(t, []byte(serveRunBody(t, piManager.Handler(), request))); events[len(events)-1].Kind != "completed" {
		t.Fatalf("Pi cross-protocol handoff failed: %+v", events)
	}
	piManager.mu.Lock()
	piConv := piManager.state.Conversations[key("ws-1", "conv-pi")]
	piManager.mu.Unlock()
	if piConv == nil || piConv.ModelProtocol != "openai-chat-completions" || piConv.NativeSessionID != "native-1" {
		t.Fatalf("Pi cross-protocol state=%+v", piConv)
	}
	request.ConversationID = "conv-1"
	request.TurnID = "turn-codex-bad-protocol"
	request.RuntimeID = "codex"
	request.Model.Protocol = "anthropic-messages"
	body, _ = json.Marshal(request)
	r = httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(body))
	r.Header.Set("X-Forwarded-User", "user-1")
	r.Header.Set("X-Fusion-Runtime-Generation", "7")
	w = httptest.NewRecorder()
	m.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusConflict {
		t.Fatalf("codex unsupported protocol status=%d body=%s", w.Code, w.Body.String())
	}
	metadata, _ := os.ReadFile(filepath.Join(root, ".agent-sessions", "metadata.json"))
	if bytes.Contains(metadata, []byte("secret")) {
		t.Fatal("API key persisted")
	}
	if bytes.Contains(metadata, []byte("mcp-secret")) {
		t.Fatal("MCP header persisted")
	}
}

func TestRejectsTraversalAndSessionRootSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	request := agentbotv1.RunRequest{WorkspaceID: "..", ConversationID: "conv", TurnID: "turn", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "x", ActionMode: "confirm_each"}
	status := serveRun(t, m.Handler(), request)
	if status != http.StatusBadRequest {
		t.Fatalf("traversal status=%d", status)
	}
	if err := os.Symlink(outside, filepath.Join(root, "sessions")); err != nil {
		t.Fatal(err)
	}
	request.WorkspaceID = "ws"
	status = serveRun(t, m.Handler(), request)
	if status < 400 {
		t.Fatalf("symlink status=%d", status)
	}
	if _, err := os.Stat(filepath.Join(outside, "ws")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("escaped root err=%v", err)
	}
}

func serveRun(t *testing.T, h http.Handler, input agentbotv1.RunRequest) int {
	t.Helper()
	body, _ := json.Marshal(input)
	r := httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(body))
	r.Header.Set("X-Forwarded-User", "user-1")
	r.Header.Set("X-Fusion-Runtime-Generation", "7")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestNativeTypedACPSessionFailureFailsTurn(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXPECT_SESSION_FAILURE", "1")
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-failure", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "typed-failure", ActionMode: "confirm_each"}
	body := serveRunBody(t, manager.Handler(), input)
	if !strings.Contains(body, `"kind":"failed"`) || !strings.Contains(body, `"errorCode":"provider_error"`) || !strings.Contains(body, `"text":"The model rejected a requested tool."`) {
		t.Fatalf("typed ACP failure was not preserved: %s", body)
	}
	if strings.Contains(body, `"kind":"completed"`) {
		t.Fatalf("typed ACP failure was marked completed: %s", body)
	}
	manager.mu.Lock()
	status := manager.state.Turns[turnKey("ws-1", "conv-1", "turn-failure")].Status
	manager.mu.Unlock()
	if status != "failed" {
		t.Fatalf("persisted turn status=%q, want failed", status)
	}
}

func TestPermissionWaitsForAllowOnceAndRejectsDuplicate(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	server := httptest.NewServer(m.Handler())
	defer server.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-p", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "permission", ActionMode: "confirm_each"}
	body, _ := json.Marshal(input)
	request, _ := http.NewRequest(http.MethodPost, server.URL+agentbotv1.RunPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	scanner := bufio.NewScanner(response.Body)
	var permission agentbotv1.Event
	for scanner.Scan() {
		if json.Unmarshal(scanner.Bytes(), &permission) == nil && permission.Kind == "permission" {
			break
		}
	}
	if permission.Permission == nil {
		t.Fatal("permission event missing")
	}
	decision := agentbotv1.PermissionResponse{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-p", RequestID: permission.Permission.ID, OptionID: "once", RuntimeGeneration: 7}
	decisionBody, _ := json.Marshal(decision)
	send := func() int {
		r, _ := http.NewRequest(http.MethodPost, server.URL+agentbotv1.PermissionPath, bytes.NewReader(decisionBody))
		r.Header.Set("X-Forwarded-User", "user-1")
		r.Header.Set("X-Fusion-Runtime-Generation", "7")
		out, e := http.DefaultClient.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer out.Body.Close()
		return out.StatusCode
	}
	if status := send(); status != http.StatusNoContent {
		t.Fatalf("status=%d", status)
	}
	if status := send(); status != http.StatusConflict {
		t.Fatalf("duplicate status=%d", status)
	}
	last := ""
	for scanner.Scan() {
		var event agentbotv1.Event
		_ = json.Unmarshal(scanner.Bytes(), &event)
		last = event.Kind
	}
	if last != "completed" {
		t.Fatalf("last=%s err=%v", last, scanner.Err())
	}
}

func TestAutomaticPlanningRequiresExplicitSwitchModePermission(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	server := httptest.NewServer(m.Handler())
	defer server.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-switch", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "switch-permission", ActionMode: "automatic", WorkMode: "plan"}
	body, _ := json.Marshal(input)
	request, _ := http.NewRequest(http.MethodPost, server.URL+agentbotv1.RunPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	scanner := bufio.NewScanner(response.Body)
	var permission agentbotv1.Event
	for scanner.Scan() {
		if json.Unmarshal(scanner.Bytes(), &permission) == nil && permission.Kind == "permission" {
			break
		}
	}
	if permission.Permission == nil || permission.Permission.Kind != "switch_mode" || len(permission.Permission.Options) != 2 || permission.Permission.Options[1].Kind != "allow_always" || !strings.Contains(permission.Permission.Title, "计划已完成，确认切回执行模式") {
		t.Fatalf("permission=%+v", permission.Permission)
	}
	decision := agentbotv1.PermissionResponse{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-switch", RequestID: permission.Permission.ID, OptionID: "always", RuntimeGeneration: 7}
	decisionBody, _ := json.Marshal(decision)
	approval, _ := http.NewRequest(http.MethodPost, server.URL+agentbotv1.PermissionPath, bytes.NewReader(decisionBody))
	approval.Header.Set("X-Forwarded-User", "user-1")
	approval.Header.Set("X-Fusion-Runtime-Generation", "7")
	approved, err := http.DefaultClient.Do(approval)
	if err != nil {
		t.Fatal(err)
	}
	approved.Body.Close()
	if approved.StatusCode != http.StatusNoContent {
		t.Fatalf("approval status=%d", approved.StatusCode)
	}
	last := ""
	for scanner.Scan() {
		var event agentbotv1.Event
		_ = json.Unmarshal(scanner.Bytes(), &event)
		last = event.Kind
	}
	if last != "completed" {
		t.Fatalf("last=%s", last)
	}
}

func TestRestartLoadsSessionAndMarksIncompleteTurnAmbiguous(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	cfg := Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}}
	m, err := newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_ = runRequest(t, m.Handler(), "turn-1", "one")
	m.mu.Lock()
	m.state.Turns[turnKey("ws-1", "conv-1", "interrupted")] = &turn{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "interrupted", Status: "running"}
	_ = m.persistLocked(t.Context())
	m.mu.Unlock()
	_ = m.Close()
	restarted, err := newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	result := runRequest(t, restarted.Handler(), "turn-2", "two")
	if !strings.Contains(result, "native-1") {
		t.Fatalf("load result=%s", result)
	}
	replayed := runRequest(t, restarted.Handler(), "interrupted", "ignored")
	if !strings.Contains(replayed, "ambiguous_recovery") {
		t.Fatalf("ambiguous=%s", replayed)
	}
}

func TestDisconnectedRunCancelsNativeTurn(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	server := httptest.NewServer(m.Handler())
	defer server.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-c", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "cancel", ActionMode: "confirm_each"}
	body, _ := json.Marshal(input)
	ctx, cancel := context.WithCancel(context.Background())
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+agentbotv1.RunPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	// HTTP 已开始流式响应不代表 Prompt 已写入原生进程；只验证已启动轮次的取消。
	// 否则 context 在 Prompt 前取消时正确跳过执行，也会被误报为没有发送取消通知。
	waitForDisconnectedRunPrompt(t, filepath.Join(root, "sessions", "ws-1", "conv-1", "turn.txt"))
	cancel()
	_ = response.Body.Close()
	path := filepath.Join(root, "sessions", "ws-1", "conv-1", "cancelled")
	testSessionPollUntil(t, 2*time.Second, 10*time.Millisecond, func() bool {
		_, err := os.Stat(path)
		return err == nil
	}, func() {
		t.Fatal("native ACP turn was not cancelled")
	})
}

func waitForDisconnectedRunPrompt(t *testing.T, path string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), "cancel\n") {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("native ACP prompt did not start")
		}
	}
}

func TestStreamingRedactorHoldsCrossChunkSecrets(t *testing.T) {
	t.Parallel()
	at := &activeTurn{secrets: []string{"super-secret"}}
	first := at.redactMessageChunk("prefix super-", false)
	second := at.redactMessageChunk("secret suffix", false)
	tail := at.redactMessageChunk("", true)
	combined := first + second + tail
	if strings.Contains(combined, "super-secret") || combined != "prefix [REDACTED] suffix" {
		t.Fatalf("redacted=%q parts=%q/%q/%q", combined, first, second, tail)
	}
}

func TestNewerContextBoundaryStartsFreshNativeSession(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	_ = runRequest(t, m.Handler(), "turn-1", "one")
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-2", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "two", ActionMode: "confirm_each", ContextBoundary: "2026-09-11T13:00:00Z", InitialContext: "after boundary"}
	if status := serveRun(t, m.Handler(), input); status != http.StatusOK {
		t.Fatalf("reset status=%d", status)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "new-sessions"))
	if strings.Count(string(raw), "new\n") != 2 {
		t.Fatalf("native sessions=%q", raw)
	}
	input.TurnID = "turn-3"
	input.ContextBoundary = ""
	if status := serveRun(t, m.Handler(), input); status != http.StatusConflict {
		t.Fatalf("rollback status=%d", status)
	}
}

func TestInitialContextOnlyEntersFirstNativePromptAndCreatesWorkspaceRoots(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", InitialContext: "legacy history", ActionMode: "confirm_each"}
	if status := serveRun(t, m.Handler(), input); status != http.StatusOK {
		t.Fatalf("first status=%d", status)
	}
	input.TurnID, input.Prompt, input.InitialContext = "turn-2", "two", "must not repeat"
	input.Context = "成员审查结果：连接资源泄漏"
	if status := serveRun(t, m.Handler(), input); status != http.StatusOK {
		t.Fatalf("second status=%d", status)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "turn.txt"))
	if string(raw) != "legacy history\n\none\n成员审查结果：连接资源泄漏\n\ntwo\n" {
		t.Fatalf("native prompts=%q", raw)
	}
	for _, name := range []string{"inputs", "repositories", "artifacts"} {
		if info, err := os.Stat(filepath.Join(root, "sessions", "ws-1", "conv-1", name)); err != nil || !info.IsDir() {
			t.Fatalf("workspace root %s missing", name)
		}
	}
}

func TestLiveSessionLimitEvictsOnlyIdleRuntime(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, MaxLiveSessions: 1, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "automatic"}
	if status := serveRun(t, m.Handler(), input); status != http.StatusOK {
		t.Fatalf("first=%d", status)
	}
	input.ConversationID, input.TurnID = "conv-2", "turn-2"
	if status := serveRun(t, m.Handler(), input); status != http.StatusOK {
		t.Fatalf("second=%d", status)
	}
	m.mu.Lock()
	_, firstLive := m.live[key("ws-1", "conv-1")]
	_, secondLive := m.live[key("ws-1", "conv-2")]
	count := len(m.live)
	m.mu.Unlock()
	if count != 1 || firstLive || !secondLive {
		t.Fatalf("live count=%d first=%v second=%v", count, firstLive, secondLive)
	}
}

func TestAutomaticModeCanReturnToConservativeModes(t *testing.T) {
	for _, conservative := range []string{"confirm_each", "smart_approval"} {
		t.Run(conservative, func(t *testing.T) {
			root := t.TempDir()
			script := filepath.Join(root, "fixture.py")
			_ = os.WriteFile(script, []byte(fixture), 0700)
			m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "automatic"}
			if status := serveRun(t, m.Handler(), input); status != http.StatusOK {
				t.Fatalf("automatic=%d", status)
			}
			input.TurnID, input.ActionMode = "turn-2", conservative
			if status := serveRun(t, m.Handler(), input); status != http.StatusOK {
				t.Fatalf("conservative=%d", status)
			}
			raw, _ := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "modes"))
			if string(raw) != "agent-full-access\nread-only\n" {
				t.Fatalf("mode transitions=%q", raw)
			}
		})
	}
}

func TestCodexPlanningIsIndependentFromApprovalMode(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(fixture), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "automatic", WorkMode: "plan"}
	first := serveRunBody(t, m.Handler(), input)
	configuration := findConfigurationEvent(t, first)
	if configuration.CurrentWorkMode != "plan" || len(configuration.WorkModes) != 2 {
		t.Fatalf("configuration=%+v", configuration)
	}
	input.TurnID, input.ActionMode, input.WorkMode = "turn-2", "confirm_each", "default"
	second := serveRunBody(t, m.Handler(), input)
	if got := findConfigurationEvent(t, second).CurrentWorkMode; got != "default" {
		t.Fatalf("current work mode=%q", got)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "modes"))
	if string(raw) != "agent-full-access\nplan\nread-only\ndefault\n" {
		t.Fatalf("independent transitions=%q", raw)
	}
}

func TestClaudePlanningRestoresAutomaticApprovalMode(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(strings.Replace(fixture, "assert authenticated; ", "", 1)), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"claude": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "claude", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "anthropic-messages", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "automatic", WorkMode: "plan"}
	if body := serveRunBody(t, m.Handler(), input); findConfigurationEvent(t, body).CurrentWorkMode != "plan" {
		t.Fatalf("plan events=%s", body)
	}
	input.TurnID, input.WorkMode = "turn-2", "default"
	if body := serveRunBody(t, m.Handler(), input); findConfigurationEvent(t, body).CurrentWorkMode != "default" {
		t.Fatalf("default events=%s", body)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "modes"))
	if string(raw) != "bypassPermissions\nplan\nbypassPermissions\n" {
		t.Fatalf("claude transitions=%q", raw)
	}
}

func TestPlanningFailsWhenAdapterDoesNotApplySelection(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	source := strings.Replace(fixture, "collaboration=p.get('value')", "collaboration=collaboration", 1)
	_ = os.WriteFile(script, []byte(source), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "confirm_each", WorkMode: "plan"}
	body := serveRunBody(t, m.Handler(), input)
	if !strings.Contains(body, `"errorCode":"work_mode_unsupported"`) {
		t.Fatalf("events=%s", body)
	}
}

func TestNativeConfigurationUpdatePublishesCurrentWorkMode(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	source := strings.Replace(fixture,
		"print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk'",
		"collaboration='default'\n    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'config_option_update','configOptions':config_options()}}}),flush=True)\n    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk'", 1)
	_ = os.WriteFile(script, []byte(source), 0700)
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "confirm_each", WorkMode: "plan"}
	body := serveRunBody(t, manager.Handler(), input)
	var current []string
	for scanner := bufio.NewScanner(strings.NewReader(body)); scanner.Scan(); {
		var event agentbotv1.Event
		if json.Unmarshal(scanner.Bytes(), &event) == nil && event.Configuration != nil {
			current = append(current, event.Configuration.CurrentWorkMode)
		}
	}
	if strings.Join(current, ",") != "plan,default" {
		t.Fatalf("configuration updates=%v events=%s", current, body)
	}
}

func TestClaudeAutomaticUsesBypassAndReturnsToDefault(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	_ = os.WriteFile(script, []byte(strings.Replace(fixture, "assert authenticated; ", "", 1)), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"claude": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "claude", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "anthropic-messages", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "automatic"}
	if status := serveRun(t, m.Handler(), input); status != http.StatusOK {
		t.Fatalf("automatic=%d", status)
	}
	input.TurnID, input.ActionMode = "turn-2", "confirm_each"
	if status := serveRun(t, m.Handler(), input); status != http.StatusOK {
		t.Fatalf("confirm=%d", status)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "modes"))
	if string(raw) != "bypassPermissions\ndefault\n" {
		t.Fatalf("mode transitions=%q", raw)
	}
}

func TestAutomaticFailsClosedWhenNativeBypassIsUnavailable(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	withoutBypass := strings.ReplaceAll(fixture, ",{'value':'agent-full-access','name':'Full Access'}", "")
	_ = os.WriteFile(script, []byte(withoutBypass), 0700)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "automatic"}
	body, _ := json.Marshal(input)
	r := httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(body))
	r.Header.Set("X-Forwarded-User", "user-1")
	r.Header.Set("X-Fusion-Runtime-Generation", "7")
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"errorCode":"action_mode_unsupported"`) {
		t.Fatalf("events=%s", w.Body.String())
	}
}

func runRequest(t *testing.T, h http.Handler, turn, prompt string) string {
	t.Helper()
	body, _ := json.Marshal(agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: turn, RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: prompt, ActionMode: "confirm_each", MCPServers: []agentbotv1.MCPServer{{Name: "platform", URL: "http://127.0.0.1:9999/mcp", Headers: []agentbotv1.HTTPHeader{{Name: "Authorization", Value: "Bearer mcp-secret"}}}}})
	r := httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(body))
	r.Header.Set("X-Forwarded-User", "user-1")
	r.Header.Set("X-Fusion-Runtime-Generation", "7")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	return w.Body.String()
}

func serveRunBody(t *testing.T, handler http.Handler, input agentbotv1.RunRequest) string {
	t.Helper()
	body, _ := json.Marshal(input)
	request := httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	return response.Body.String()
}

func findConfigurationEvent(t *testing.T, body string) *agentbotv1.SessionConfiguration {
	t.Helper()
	for scanner := bufio.NewScanner(strings.NewReader(body)); scanner.Scan(); {
		var event agentbotv1.Event
		if json.Unmarshal(scanner.Bytes(), &event) == nil && event.Kind == "configuration" && event.Configuration != nil {
			return event.Configuration
		}
	}
	t.Fatalf("configuration event missing: %s", body)
	return nil
}
func assertSequences(t *testing.T, raw string) {
	t.Helper()
	scanner := bufio.NewScanner(strings.NewReader(raw))
	var want uint64 = 1
	last := ""
	for scanner.Scan() {
		var e agentbotv1.Event
		if json.Unmarshal(scanner.Bytes(), &e) != nil {
			t.Fatal("bad event")
		}
		if e.Sequence != want {
			t.Fatalf("sequence=%d want=%d", e.Sequence, want)
		}
		want++
		last = e.Kind
	}
	if last != "completed" {
		t.Fatalf("last=%s", last)
	}
}

func TestStreamingRedactorPreservesUTF8ThroughEventJSON(t *testing.T) {
	for _, secretSize := range []int{2, 3, 4, 15, 32, 64} {
		for width := 1; width <= 7; width++ {
			t.Run(fmt.Sprintf("secret-%d-chunk-%d", secretSize, width), func(t *testing.T) {
				secret := strings.Repeat("K", secretSize)
				original := "可以，请描述一下你要修复的问题🙂。\nBug 现象和报错信息；预期行为。" + secret + "\n相关仓库、文件与复现步骤 ✅"
				at := &activeTurn{secrets: []string{secret}}
				var transported strings.Builder
				check := func(part string) {
					t.Helper()
					if !utf8.ValidString(part) {
						t.Fatalf("stream fragment splits UTF-8: %q", part)
					}
					data, err := json.Marshal(agentbotv1.Event{Kind: "message", Text: part})
					if err != nil {
						t.Fatal(err)
					}
					var event agentbotv1.Event
					if err := json.Unmarshal(data, &event); err != nil {
						t.Fatal(err)
					}
					transported.WriteString(event.Text)
				}
				runes := []rune(original)
				for offset := 0; offset < len(runes); offset += width {
					end := offset + width
					if end > len(runes) {
						end = len(runes)
					}
					check(at.redactMessageChunk(string(runes[offset:end]), false))
				}
				check(at.redactMessageChunk("", true))
				if got, want := transported.String(), strings.ReplaceAll(original, secret, "[REDACTED]"); got != want {
					t.Fatalf("transported=%q want=%q", got, want)
				}
			})
		}
	}
}

func TestIndependentMembersKeepSeparateNativeContextsInConversation(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(strings.ReplaceAll(fixture, "assert authenticated; ", "")), 0700); err != nil {
		t.Fatal(err)
	}
	config := Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}, "claude": {"python3", script}}}
	m, err := newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	run := func(member, runtime, id string) (int, string) {
		protocol := "openai-responses"
		if runtime == "claude" {
			protocol = "anthropic-messages"
		}
		in := agentbotv1.RunRequest{RuntimeGeneration: 7, WorkspaceID: "ws-1", ConversationID: "conv-1", MemberID: member, RuntimeID: runtime, TurnID: id, Prompt: "task", ActionMode: "automatic", Model: agentbotv1.Model{Protocol: protocol, BaseURL: "https://example.com", APIKey: "test-secret", ModelID: "model"}}
		raw, _ := json.Marshal(in)
		r := httptest.NewRequest("POST", agentbotv1.RunPath, bytes.NewReader(raw))
		r.Header.Set("X-Forwarded-User", "user-1")
		r.Header.Set("X-Fusion-Runtime-Generation", "7")
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, member := range []struct{ id, runtime string }{{"coder", "codex"}, {"reviewer", "claude"}} {
		if code, body := run(member.id, member.runtime, "same-turn"); code != 200 || !strings.Contains(body, "reply-1") {
			t.Fatalf("first %s: %d %s", member.id, code, body)
		}
	}
	if code, body := run("coder", "codex", "turn-2"); code != 200 || !strings.Contains(body, "reply-2") {
		t.Fatalf("continuation: %d %s", code, body)
	}
	if _, body := run("reviewer", "claude", "same-turn"); !strings.Contains(body, "reply-1") {
		t.Fatalf("member replay: %s", body)
	}
	if code, _ := run("coder", "claude", "turn-3"); code != http.StatusConflict {
		t.Fatalf("runtime switch status=%d", code)
	}
	first := m.state.Conversations[key("ws-1", "conv-1", "coder")]
	second := m.state.Conversations[key("ws-1", "conv-1", "reviewer")]
	if first.Home == second.Home || first.Home == filepath.Join(root, "sessions", "ws-1", "conv-1", ".agent-home") {
		t.Fatal("member homes overlap")
	}
	raw, err := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "turn.txt"))
	if err != nil || strings.Count(string(raw), "task") != 3 {
		t.Fatalf("shared cwd writes or replay incorrect: %s %v", raw, err)
	}
	m.Close()
	restored, err := newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	for _, member := range []string{"coder", "reviewer"} {
		if restored.state.Conversations[key("ws-1", "conv-1", member)] == nil {
			t.Fatal("member binding lost on restart")
		}
	}
}
