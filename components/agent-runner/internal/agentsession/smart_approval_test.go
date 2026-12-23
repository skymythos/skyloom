package agentsession

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const smartApprovalFixture = `
import json, os, sys
mode = 'default'
for line in sys.stdin:
  x = json.loads(line); method = x.get('method'); rid = x.get('id'); p = x.get('params', {})
  if method == 'initialize':
    result = {'protocolVersion': 1, 'agentCapabilities': {'loadSession': True}, 'authMethods': []}
  elif method == 'authenticate':
    result = {}
  elif method == 'session/new':
    result = {'sessionId': 'native-1', 'configOptions': [{'id':'mode','category':'mode','type':'select','currentValue':mode,'options':[{'value':'default','name':'Default'},{'value':'read-only','name':'Read-only'},{'value':'plan','name':'Plan'}]}]}
  elif method == 'session/set_config_option':
    mode = p.get('value')
    result = {'configOptions': [{'id':'mode','category':'mode','type':'select','currentValue':mode,'options':[{'value':'default','name':'Default'},{'value':'read-only','name':'Read-only'},{'value':'plan','name':'Plan'}]}]}
  elif method == 'session/prompt':
    text = p['prompt'][0]['text']
    cases = {
      'readonly': {'toolCallId': 't1', 'title': 'read main.go', 'kind': 'read', 'rawInput': {'path': 'main.go'}},
      'trusted-mcp': {'toolCallId': 't2', 'title': 'skill_read', 'kind': 'other', '_meta': {'fusion.io/mcp': {'server': 'skymythos-platform', 'tool': 'system_skill_read__v1'}}},
      'untrusted-mcp-read': {'toolCallId': 't3', 'title': 'mcp_ext_read', 'kind': 'read', '_meta': {'fusion.io/mcp': {'server': 'ext-mcp', 'tool': 'read_secret'}}},
      'safe-exec': {'toolCallId': 't4', 'title': 'bash', 'kind': 'execute', 'rawInput': {'command': 'go test ./...'}},
      'risky-exec': {'toolCallId': 't5', 'title': 'bash', 'kind': 'execute', 'rawInput': {'command': 'rm -rf /tmp/old'}},
      'switch-mode': {'toolCallId': 't6', 'title': 'Exit plan mode', 'kind': 'switch_mode'},
    }
    tc = cases[text]
    print(json.dumps({'jsonrpc': '2.0', 'id': 99, 'method': 'session/request_permission', 'params': {'sessionId': 'native-1', 'toolCall': tc, 'options': [{'optionId': 'once', 'name': 'Allow once', 'kind': 'allow_once'}, {'optionId': 'reject', 'name': 'Reject', 'kind': 'reject_once'}]}}), flush=True)
    decision = json.loads(sys.stdin.readline())
    assert decision['result']['outcome']['optionId'] == 'once'
    print(json.dumps({'jsonrpc': '2.0', 'method': 'session/update', 'params': {'sessionId': 'native-1', 'update': {'sessionUpdate': 'agent_message_chunk', 'content': {'type': 'text', 'text': 'done-' + text}}}}), flush=True)
    result = {'stopReason': 'end_turn'}
  else:
    result = {}
  print(json.dumps({'jsonrpc': '2.0', 'id': rid, 'result': result}), flush=True)
`

func TestSmartApprovalAutoAllowsReadOnlyAndLowRiskModelDecisions(t *testing.T) {
	var classifierCalls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		classifierCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output_text":"{\"risk\":\"low\",\"decision\":\"allow\",\"reason\":\"常规测试\"}"}`))
	}))
	defer gateway.Close()

	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(smartApprovalFixture), 0700); err != nil {
		t.Fatal(err)
	}
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"pi": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	server := httptest.NewServer(m.Handler())
	defer server.Close()

	for i, tc := range []struct {
		prompt    string
		wantCalls int32
	}{
		{prompt: "readonly", wantCalls: 0},
		{prompt: "trusted-mcp", wantCalls: 0},
		{prompt: "safe-exec", wantCalls: 1},
	} {
		input := agentbotv1.RunRequest{
			WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-sa-" + string(rune('a'+i)),
			RuntimeID: "pi", RuntimeGeneration: 7, ActionMode: "smart_approval", Prompt: tc.prompt,
			Model:      agentbotv1.Model{Protocol: "openai-responses", BaseURL: gateway.URL, APIKey: "secret-key", ModelID: "m"},
			MCPServers: []agentbotv1.MCPServer{{Name: "skymythos-platform", URL: "https://platform.invalid/mcp", ReadOnlyTools: []string{"system_skill_read__v1"}}},
		}
		events := decodeSidecarEvents(t, []byte(serveRunBody(t, m.Handler(), input)))
		for _, ev := range events {
			if ev.Kind == "permission" {
				t.Fatalf("case %s emitted unexpected permission prompt: %+v", tc.prompt, ev.Permission)
			}
		}
		if len(events) == 0 || events[len(events)-1].Kind != "completed" {
			t.Fatalf("case %s did not complete: %+v", tc.prompt, events)
		}
		if classifierCalls.Load() != tc.wantCalls {
			t.Fatalf("case %s classifierCalls=%d, want %d", tc.prompt, classifierCalls.Load(), tc.wantCalls)
		}
	}
}

func TestSmartApprovalAsksHumanOnHighRiskRedlineUntrustedMCPAndErrors(t *testing.T) {
	var mode atomic.Value
	mode.Store("risky")
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch mode.Load().(string) {
		case "error":
			http.Error(w, "upstream down", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"output_text":"{\"risk\":\"high\",\"decision\":\"ask\",\"reason\":\"涉及删除目录 secret-key\"}"}`))
		}
	}))
	defer gateway.Close()

	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(smartApprovalFixture), 0700); err != nil {
		t.Fatal(err)
	}
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"pi": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	server := httptest.NewServer(m.Handler())
	defer server.Close()

	for i, tc := range []struct {
		prompt     string
		gatewayMod string
		wantTitle  string
	}{
		{prompt: "risky-exec", gatewayMod: "risky", wantTitle: "涉及删除目录 [REDACTED]"},
		{prompt: "untrusted-mcp-read", gatewayMod: "error", wantTitle: "mcp_ext_read"},
		{prompt: "switch-mode", gatewayMod: "risky", wantTitle: "计划已完成，确认切回执行模式"},
	} {
		mode.Store(tc.gatewayMod)
		turnID := "turn-ask-" + string(rune('a'+i))
		input := agentbotv1.RunRequest{
			WorkspaceID: "ws-1", ConversationID: "conv-ask", TurnID: turnID,
			RuntimeID: "pi", RuntimeGeneration: 7, ActionMode: "smart_approval", Prompt: tc.prompt,
			Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: gateway.URL, APIKey: "secret-key", ModelID: "m"},
		}
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest(http.MethodPost, server.URL+agentbotv1.RunPath, bytes.NewReader(body))
		req.Header.Set("X-Forwarded-User", "user-1")
		req.Header.Set("X-Fusion-Runtime-Generation", "7")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(res.Body)
		var perm agentbotv1.Event
		for scanner.Scan() {
			if json.Unmarshal(scanner.Bytes(), &perm) == nil && perm.Kind == "permission" {
				break
			}
		}
		if perm.Permission == nil || !strings.Contains(perm.Permission.Title, tc.wantTitle) {
			_ = res.Body.Close()
			t.Fatalf("case %s permission=%+v, want title containing %q", tc.prompt, perm.Permission, tc.wantTitle)
		}
		if strings.Contains(perm.Permission.Title, "secret-key") {
			_ = res.Body.Close()
			t.Fatalf("permission title leaked model secret: %q", perm.Permission.Title)
		}
		decisionBody, _ := json.Marshal(agentbotv1.PermissionResponse{WorkspaceID: "ws-1", ConversationID: "conv-ask", TurnID: turnID, RequestID: perm.Permission.ID, OptionID: "once", RuntimeGeneration: 7})
		approveReq, _ := http.NewRequest(http.MethodPost, server.URL+agentbotv1.PermissionPath, bytes.NewReader(decisionBody))
		approveReq.Header.Set("X-Forwarded-User", "user-1")
		approveReq.Header.Set("X-Fusion-Runtime-Generation", "7")
		approved, err := http.DefaultClient.Do(approveReq)
		if err != nil {
			_ = res.Body.Close()
			t.Fatal(err)
		}
		_ = approved.Body.Close()
		last := ""
		for scanner.Scan() {
			var ev agentbotv1.Event
			if json.Unmarshal(scanner.Bytes(), &ev) == nil {
				last = ev.Kind
			}
		}
		_ = res.Body.Close()
		if last != "completed" {
			t.Fatalf("case %s last=%s err=%v", tc.prompt, last, scanner.Err())
		}
	}
}

func TestSmartApprovalUsesRunRequestOverrideModelAndRedactsSecret(t *testing.T) {
	var mainCalls, fastCalls atomic.Int32
	mainGateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mainCalls.Add(1)
		http.Error(w, "main model should not classify", http.StatusInternalServerError)
	}))
	defer mainGateway.Close()
	fastGateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fastCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"risk\":\"high\",\"decision\":\"ask\",\"reason\":\"危险操作 fast-secret-key\"}"}}]}`))
	}))
	defer fastGateway.Close()

	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(smartApprovalFixture), 0700); err != nil {
		t.Fatal(err)
	}
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"pi": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	server := httptest.NewServer(m.Handler())
	defer server.Close()

	input := agentbotv1.RunRequest{
		WorkspaceID: "ws-1", ConversationID: "conv-override", TurnID: "turn-override",
		RuntimeID: "pi", RuntimeGeneration: 7, ActionMode: "smart_approval", Prompt: "risky-exec",
		Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: mainGateway.URL, APIKey: "main-secret-key", ModelID: "main-model"},
		SmartApprovalModel: &agentbotv1.Model{
			Protocol: "openai-chat-completions", BaseURL: fastGateway.URL + "/v1", APIKey: "fast-secret-key", ModelID: "fast-model",
		},
	}
	body, _ := json.Marshal(input)
	req, _ := http.NewRequest(http.MethodPost, server.URL+agentbotv1.RunPath, bytes.NewReader(body))
	req.Header.Set("X-Forwarded-User", "user-1")
	req.Header.Set("X-Fusion-Runtime-Generation", "7")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(res.Body)
	var perm agentbotv1.Event
	for scanner.Scan() {
		if json.Unmarshal(scanner.Bytes(), &perm) == nil && perm.Kind == "permission" {
			break
		}
	}
	if perm.Permission == nil || !strings.Contains(perm.Permission.Title, "危险操作 [REDACTED]") {
		_ = res.Body.Close()
		t.Fatalf("permission=%+v, want redacted reason from fast classifier", perm.Permission)
	}
	if strings.Contains(perm.Permission.Title, "fast-secret-key") {
		_ = res.Body.Close()
		t.Fatalf("permission leaked smart approval secret: %q", perm.Permission.Title)
	}
	decisionBody, _ := json.Marshal(agentbotv1.PermissionResponse{WorkspaceID: "ws-1", ConversationID: "conv-override", TurnID: "turn-override", RequestID: perm.Permission.ID, OptionID: "once", RuntimeGeneration: 7})
	approveReq, _ := http.NewRequest(http.MethodPost, server.URL+agentbotv1.PermissionPath, bytes.NewReader(decisionBody))
	approveReq.Header.Set("X-Forwarded-User", "user-1")
	approveReq.Header.Set("X-Fusion-Runtime-Generation", "7")
	approved, err := http.DefaultClient.Do(approveReq)
	if err != nil {
		_ = res.Body.Close()
		t.Fatal(err)
	}
	_ = approved.Body.Close()
	for scanner.Scan() {
	}
	_ = res.Body.Close()
	if mainCalls.Load() != 0 || fastCalls.Load() != 1 {
		t.Fatalf("mainCalls=%d fastCalls=%d, want 0 and 1", mainCalls.Load(), fastCalls.Load())
	}
}
