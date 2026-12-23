package agentsession

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestSidecarUsesEphemeralReadOnlySessionAndCleansIt(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	checkedFixture := strings.Replace(fixture, "count=0; authenticated=False", `settings=json.loads(os.environ['CODEX_CONFIG'])
assert 'skymythos-codegraph' in settings.get('developer_instructions','')
count=0; authenticated=False`, 1)
	if err := os.WriteFile(script, []byte(checkedFixture), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	input := sidecarInput("request-1", "answer the follow-up")
	events := serveSidecar(t, manager.Handler(), input)
	if events[len(events)-1].Kind != "completed" || events[len(events)-1].Status != "end_turn" {
		t.Fatalf("terminal=%+v", events[len(events)-1])
	}
	var configuration *agentbotv1.SessionConfiguration
	for _, event := range events {
		if event.Kind == "configuration" {
			configuration = event.Configuration
		}
	}
	if configuration == nil || configuration.CurrentWorkMode != "plan" || len(configuration.WorkModes) != 2 {
		t.Fatalf("configuration=%+v", configuration)
	}
	entries, err := os.ReadDir(filepath.Join(root, ".agent-sidecars"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("sidecar entries=%v err=%v", entries, err)
	}
	manager.mu.Lock()
	conversationCount, turnCount := len(manager.state.Conversations), len(manager.state.Turns)
	manager.mu.Unlock()
	if conversationCount != 0 || turnCount != 0 {
		t.Fatalf("sidecar persisted conversations=%d turns=%d", conversationCount, turnCount)
	}
}

func TestSidecarPreservesActiveTypedFailureAndIgnoresClearedFailure(t *testing.T) {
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

	failed := serveSidecar(t, manager.Handler(), sidecarInput("request-failure", "typed-secret-failure"))
	terminal := failed[len(failed)-1]
	if terminal.Kind != "failed" || terminal.ErrorCode != "provider_error" || terminal.Text != "Provider rejected [REDACTED]." {
		t.Fatalf("active typed failure terminal=%+v events=%+v", terminal, failed)
	}
	for _, event := range failed {
		if event.Kind == "completed" {
			t.Fatalf("active typed failure emitted completion: %+v", failed)
		}
	}

	cleared := serveSidecar(t, manager.Handler(), sidecarInput("request-cleared", "cleared-failure"))
	terminal = cleared[len(cleared)-1]
	if terminal.Kind != "completed" || terminal.Status != "end_turn" {
		t.Fatalf("cleared failure terminal=%+v events=%+v", terminal, cleared)
	}
}

func TestSidecarRedactsSecretSplitAcrossNativeMessageChunks(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	source := strings.Replace(fixture,
		"print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'reply-'+str(count)}}}}),flush=True)",
		"print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'prefix sec'}}}}),flush=True)\n    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'ret suffix'}}}}),flush=True)", 1)
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	events := serveSidecar(t, manager.Handler(), sidecarInput("request-redact", "inspect"))
	encoded, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("secret")) || bytes.Contains(encoded, []byte("Bearer secret")) {
		t.Fatalf("sidecar stream leaked a split credential: %s", encoded)
	}
	if !bytes.Contains(encoded, []byte("[REDACTED]")) {
		t.Fatalf("sidecar stream did not contain a redaction marker: %s", encoded)
	}
}

func TestSidecarNativeModeUpdateAndTerminalFramesHaveContinuousSequence(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	source := strings.Replace(fixture,
		"print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'reply-'+str(count)}}}}),flush=True)",
		"print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'current_mode_update','currentModeId':'default'}}}),flush=True)\n    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'reply-'+str(count)}}}}),flush=True)", 1)
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	events := serveSidecar(t, manager.Handler(), sidecarInput("request-mode-update", "inspect"))
	configurationUpdates := 0
	for index, event := range events {
		if event.Sequence != uint64(index+1) {
			t.Fatalf("event[%d] sequence=%d", index, event.Sequence)
		}
		if event.Kind == "configuration" {
			configurationUpdates++
		}
	}
	if configurationUpdates < 2 || events[len(events)-1].Kind != "completed" {
		t.Fatalf("events=%+v", events)
	}
}

func TestSidecarCapacityReservationIsAtomicAndCancellationCleans(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "blocking.py")
	source := strings.Replace(fixture, "count += 1\n    text=p['prompt'][0]['text']", "count += 1\n    text=p['prompt'][0]['text']\n    if 'BLOCK-SIDECAR' in text:\n      open(os.environ['SIDECAR_STARTED'],'w').write('yes')\n      while True:\n        cancelled=json.loads(sys.stdin.readline())\n        if cancelled.get('method')=='session/cancel': break\n      continue", 1)
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(root, "started")
	t.Setenv("SIDECAR_STARTED", started)
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, MaxSidecarSessions: 1, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	server := httptest.NewServer(manager.Handler())
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		_, _ = doSidecar(ctx, server.URL, sidecarInput("request-1", "BLOCK-SIDECAR"))
	}()
	testSessionPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		_, err := os.Stat(started)
		return err == nil
	}, func() {
		t.Fatal("first sidecar did not start")
	})
	second, err := doSidecar(context.Background(), server.URL, sidecarInput("request-2", "second"))
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || second[0].ErrorCode != "sidecar_capacity" {
		t.Fatalf("second events=%+v", second)
	}
	cancel()
	select {
	case <-firstDone:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled sidecar did not stop")
	}
	testSessionPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		entries, _ := os.ReadDir(filepath.Join(root, ".agent-sidecars"))
		return len(entries) == 0
	}, func() {
		entries, _ := os.ReadDir(filepath.Join(root, ".agent-sidecars"))
		t.Fatalf("sidecar directory was not cleaned: %v", entries)
	})
}

func TestManagerCloseStopsAndCleansActiveSidecar(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "blocking.py")
	source := strings.Replace(fixture, "count += 1\n    text=p['prompt'][0]['text']", "count += 1\n    text=p['prompt'][0]['text']\n    if 'BLOCK-SIDECAR' in text:\n      open(os.environ['SIDECAR_STARTED'],'w').write('yes')\n      while True: time.sleep(1)", 1)
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(root, "close-started")
	t.Setenv("SIDECAR_STARTED", started)
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, MaxSidecarSessions: 1, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(manager.Handler())
	defer server.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = doSidecar(context.Background(), server.URL, sidecarInput("request-close", "BLOCK-SIDECAR"))
	}()
	testSessionPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		_, err := os.Stat(started)
		return err == nil
	}, func() {
		t.Fatal("sidecar did not start")
	})
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("manager close did not terminate active sidecar")
	}
	testSessionPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		entries, _ := os.ReadDir(filepath.Join(root, ".agent-sidecars"))
		manager.mu.Lock()
		active, starting := len(manager.sidecars), manager.sidecarStarting
		manager.mu.Unlock()
		return len(entries) == 0 && active == 0 && starting == 0
	}, func() {
		entries, _ := os.ReadDir(filepath.Join(root, ".agent-sidecars"))
		manager.mu.Lock()
		active, starting := len(manager.sidecars), manager.sidecarStarting
		manager.mu.Unlock()
		t.Fatalf("sidecar cleanup incomplete: entries=%v active=%d starting=%d", entries, active, starting)
	})
}

func TestClaudeSidecarPassesNativeReadOnlyOptions(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "claude.py")
	source := `
import json,sys
for line in sys.stdin:
  x=json.loads(line); method=x.get('method'); rid=x.get('id'); p=x.get('params',{})
  if method=='initialize': result={'protocolVersion':1,'agentCapabilities':{},'authMethods':[]}
  elif method=='session/new':
    options=p['_meta']['claudeCode']['options']
    assert options['tools']==['Read','Grep','Glob']
    assert options['settingSources']==[] and options['persistSession'] is False
    assert p['mcpServers']==[]
    result={'sessionId':'claude-sidecar','configOptions':[{'id':'mode','category':'mode','type':'select','currentValue':'default','options':[{'value':'default','name':'Manual'},{'value':'plan','name':'Plan'}]}]}
  elif method=='session/set_config_option':
    result={'configOptions':[{'id':'mode','category':'mode','type':'select','currentValue':p['value'],'options':[{'value':'default','name':'Manual'},{'value':'plan','name':'Plan'}]}]}
  elif method=='session/prompt':
    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'claude-sidecar','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'readonly reply'}}}}),flush=True)
    result={'stopReason':'end_turn'}
  elif method=='session/cancel': continue
  else: result={}
  print(json.dumps({'jsonrpc':'2.0','id':rid,'result':result}),flush=True)
`
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"claude": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	input := sidecarInput("request-claude", "inspect")
	input.RuntimeID = "claude"
	input.Model.Protocol = "anthropic-messages"
	events := serveSidecar(t, manager.Handler(), input)
	if events[len(events)-1].Kind != "completed" || !strings.Contains(events[len(events)-1].Text, "readonly reply") {
		t.Fatalf("events=%+v", events)
	}
}

func TestManagerStartupCleansOnlyMarkedDeadSidecars(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	base := filepath.Join(root, ".agent-sidecars")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(base, strings.Repeat("a", 64))
	foreign := filepath.Join(base, strings.Repeat("b", 64))
	_ = os.Mkdir(stale, 0700)
	_ = os.WriteFile(filepath.Join(stale, sidecarMarker), []byte("99999999\n"), 0600)
	_ = os.Mkdir(foreign, 0700)
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"true"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("marked stale sidecar remains: %v", err)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatalf("unmarked directory was removed: %v", err)
	}
}

func sidecarInput(requestID, prompt string) agentbotv1.SidecarRunRequest {
	return agentbotv1.SidecarRunRequest{
		RuntimeGeneration: 7, WorkspaceID: "ws-1", ConversationID: "conv-1", RequestID: requestID, RuntimeID: "codex",
		Model:   agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m", Identity: "identity"},
		History: []agentbotv1.SidecarMessage{{Role: "user", Text: "prior question"}, {Role: "assistant", Text: "prior answer"}}, Prompt: prompt, TimeoutSeconds: 10,
	}
}

func serveSidecar(t *testing.T, handler http.Handler, input agentbotv1.SidecarRunRequest) []agentbotv1.Event {
	t.Helper()
	body, _ := json.Marshal(input)
	request := httptest.NewRequest(http.MethodPost, agentbotv1.SidecarRunPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	return decodeSidecarEvents(t, response.Body.Bytes())
}

func doSidecar(ctx context.Context, baseURL string, input agentbotv1.SidecarRunRequest) ([]agentbotv1.Event, error) {
	body, _ := json.Marshal(input)
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+agentbotv1.SidecarRunPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var events []agentbotv1.Event
	for scanner := bufio.NewScanner(response.Body); scanner.Scan(); {
		var event agentbotv1.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

func decodeSidecarEvents(t *testing.T, data []byte) []agentbotv1.Event {
	t.Helper()
	var events []agentbotv1.Event
	for scanner := bufio.NewScanner(bytes.NewReader(data)); scanner.Scan(); {
		var event agentbotv1.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	if len(events) == 0 {
		t.Fatal("no sidecar events")
	}
	return events
}
