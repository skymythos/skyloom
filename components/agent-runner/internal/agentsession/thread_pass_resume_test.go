package agentsession

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func newResumableThreadPassScript(t *testing.T, root, name, runtimeID string, outputs []string, blockMarker string) (string, string) {
	t.Helper()
	encoded, err := json.Marshal(outputs)
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, "resume-"+name+".jsonl")
	script := filepath.Join(root, "resume_"+name+".py")
	source := `import json, os, sys, time
outputs = ` + string(encoded) + `
log_path = ` + func() string { b, _ := json.Marshal(logPath); return string(b) }() + `
runtime_id = ` + func() string { b, _ := json.Marshal(runtimeID); return string(b) }() + `
block_marker = ` + func() string { b, _ := json.Marshal(blockMarker); return string(b) }() + `
idx = 0
mode = 'agent'
collaboration = 'default'
def config_options():
  return [
    {'id':'mode','category':'mode','type':'select','currentValue':mode,'options':[{'value':'agent','name':'Agent'},{'value':'read-only','name':'Read-only'},{'value':'agent-full-access','name':'Full Access'},{'value':'default','name':'Default'},{'value':'plan','name':'Plan'},{'value':'bypassPermissions','name':'Bypass'}]},
    {'id':'collaboration_mode','category':'collaboration_mode','type':'select','currentValue':collaboration,'options':[{'value':'default','name':'Default'},{'value':'plan','name':'Plan'}]}
  ]
def modes():
  return {'currentModeId':'default','availableModes':[{'id':'default','name':'Default'},{'id':'plan','name':'Plan'},{'id':'yolo','name':'Yolo'}]}
for line in sys.stdin:
  x = json.loads(line); method = x.get('method'); rid = x.get('id'); p = x.get('params', {})
  if method == 'initialize':
    caps = {'loadSession': True}
    if runtime_id == 'deepseek':
      caps['sessionCapabilities'] = {'resume': {}}
    result = {'protocolVersion': 1, 'agentCapabilities': caps, 'authMethods': []}
  elif method == 'authenticate':
    result = {}
  elif method == 'session/new':
    with open(log_path, 'a', encoding='utf-8') as f: f.write(json.dumps({'method': method}, ensure_ascii=False) + '\n')
    result = {'sessionId': 'native-' + runtime_id, 'configOptions': config_options(), 'modes': modes()}
  elif method in ('session/load', 'session/resume'):
    with open(log_path, 'a', encoding='utf-8') as f: f.write(json.dumps({'method': method, 'sessionId': p.get('sessionId'), 'meta': p.get('_meta', {})}, ensure_ascii=False) + '\n')
    result = {'configOptions': config_options(), 'modes': modes()}
  elif method == 'session/set_config_option':
    if p.get('configId') == 'collaboration_mode': collaboration = p.get('value')
    else: mode = p.get('value')
    result = {'configOptions': config_options(), 'modes': modes()}
  elif method == 'session/set_mode':
    result = {'modes': modes()}
  elif method == 'session/prompt':
    text = p['prompt'][0]['text']
    with open(log_path, 'a', encoding='utf-8') as f: f.write(json.dumps({'method': 'session/prompt', 'sessionId': p.get('sessionId'), 'text': text}, ensure_ascii=False) + '\n')
    out = outputs[min(idx, len(outputs)-1)]
    idx += 1
    if block_marker and idx == 2:
      with open(block_marker, 'w') as f: f.write('entered-pass-2')
      time.sleep(30)
      result = {'stopReason': 'cancelled'}
    else:
      print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-' + runtime_id,'update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':out}}}}), flush=True)
      result = {'stopReason': 'end_turn', 'usage': {'inputTokens': 10, 'outputTokens': 5, 'totalTokens': 15}}
  else:
    result = {}
  print(json.dumps({'jsonrpc':'2.0','id':rid,'result':result}), flush=True)
`
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	return script, logPath
}

func TestThreadPassResumesAcrossRestartViaLoadAndDeepSeekResume(t *testing.T) {
	for _, tc := range []struct {
		name           string
		runtimeID      string
		protocol       string
		resumeOutputs  []string
		wantLoadMethod string
		wantTerminal   string
		wantCode       string
		wantPasses     int
	}{
		{
			name:           "codex load resumes at pass 2 and completes",
			runtimeID:      "codex",
			protocol:       "openai-responses",
			resumeOutputs:  []string{passOutput("pass2 checked", "complete")},
			wantLoadMethod: "session/load",
			wantTerminal:   "completed",
			wantPasses:     1,
		},
		{
			name:           "deepseek resume resumes at pass 2 and completes",
			runtimeID:      "deepseek",
			protocol:       "openai-chat-completions",
			resumeOutputs:  []string{passOutput("deepseek resumed", "complete")},
			wantLoadMethod: "session/resume",
			wantTerminal:   "completed",
			wantPasses:     1,
		},
		{
			name:           "resumed pass enforces 3-pass budget limit",
			runtimeID:      "codex",
			protocol:       "openai-responses",
			resumeOutputs:  []string{passOutput("still going p2", "continue"), passOutput("still going p3", "continue")},
			wantLoadMethod: "session/load",
			wantTerminal:   "failed",
			wantCode:       "thread_pass_limit",
			wantPasses:     2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			// 阶段 1：模拟 Pass 1 完成（continue）后在 Pass 2 运行中强制关闭 Manager，持久化 ambiguous 状态。
			crashOutputs := []string{passOutput("pass1 partial", "continue")}
			marker := filepath.Join(root, "entered-pass2-"+tc.runtimeID)
			crashScript, _ := newResumableThreadPassScript(t, root, "crash-"+tc.runtimeID, tc.runtimeID, crashOutputs, marker)
			m1, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{tc.runtimeID: {"python3", crashScript}}})
			if err != nil {
				t.Fatal(err)
			}
			req := threadPassRequest()
			req.RuntimeID = tc.runtimeID
			req.Model.Protocol = tc.protocol
			if tc.runtimeID == "deepseek" {
				req.Model.ContextWindowTokens = 128000
				req.Model.MaxOutputTokens = 4096
			}
			runDone := make(chan error, 1)
			go func() {
				runDone <- m1.Run(context.Background(), "user-1", 7, req, func(native.Event) error { return nil })
			}()
			testSessionPollUntil(t, 5*time.Second, 15*time.Millisecond, func() bool {
				_, statErr := os.Stat(marker)
				return statErr == nil
			}, func() {})
			if _, statErr := os.Stat(marker); statErr != nil {
				t.Fatal("pass 2 did not start in stage 1")
			}
			// 模拟容器/Runner 在 Pass 2 执行中突然重启（Close 后把 metadata 中的 Turn 保留为崩溃前的 running 态）。
			if err := m1.Close(); err != nil {
				t.Fatal(err)
			}
			<-runDone
			m1.mu.Lock()
			if crashed := m1.state.Turns[turnKey(req.WorkspaceID, req.ConversationID, req.TurnID, "")]; crashed != nil {
				crashed.Status = "running"
				_ = m1.persistLocked(context.Background())
			}
			m1.mu.Unlock()

			// 阶段 2：替换不中断脚本并重启 Manager，带上 ThreadPassResume(StartPass=2) 恢复。
			resumeScript, logPath := newResumableThreadPassScript(t, root, "resume-"+tc.runtimeID, tc.runtimeID, tc.resumeOutputs, "")
			m2, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{tc.runtimeID: {"python3", resumeScript}}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = m2.Close() }()

			resumeReq := req
			resumeReq.ThreadPassResume = &native.ThreadPassResume{
				StartPass:       2,
				MaxPasses:       maxThreadPasses,
				NativeSessionID: "native-" + tc.runtimeID,
			}

			var events []native.Event
			err = m2.Run(context.Background(), "user-1", 7, resumeReq, func(ev native.Event) error {
				events = append(events, ev)
				return nil
			})
			if err != nil {
				t.Fatalf("resumed Run failed: %v", err)
			}

			passes, terminals := 0, 0
			var terminal native.Event
			for _, ev := range events {
				if ev.Kind == "native_pass" {
					passes++
				}
				if ev.Kind == "completed" || ev.Kind == "failed" {
					terminals++
					terminal = ev
				}
			}
			if passes != tc.wantPasses || terminals != 1 || terminal.Kind != tc.wantTerminal || terminal.ErrorCode != tc.wantCode {
				t.Fatalf("passes=%d terminals=%d terminal=%+v", passes, terminals, terminal)
			}

			rawLog, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			logText := string(rawLog)
			if !strings.Contains(logText, tc.wantLoadMethod) || strings.Contains(logText, "session/new") {
				t.Fatalf("expected %s without session/new, got log:\n%s", tc.wantLoadMethod, logText)
			}
			if tc.runtimeID == "deepseek" && !strings.Contains(logText, `"fusion.io/model-on-resume": true`) {
				t.Fatalf("expected deepseek resume model meta, got log:\n%s", logText)
			}
			if !strings.Contains(logText, "git status") || !strings.Contains(logText, "严禁盲目重放结果未知的非幂等外部副作用") {
				t.Fatalf("missing read-only verification recovery instructions in prompt:\n%s", logText)
			}
		})
	}
}

func TestThreadPassResumeValidationRejectsInvalidRequests(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	script, _ := newResumableThreadPassScript(t, root, "val-codex", "codex", []string{passOutput("ok", "complete")}, "")
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()

	cases := []struct {
		name  string
		mutFn func(*native.RunRequest)
	}{
		{"start pass 1", func(r *native.RunRequest) { r.ThreadPassResume.StartPass = 1 }},
		{"start pass 4", func(r *native.RunRequest) { r.ThreadPassResume.StartPass = 4 }},
		{"bad max passes", func(r *native.RunRequest) { r.ThreadPassResume.MaxPasses = 4 }},
		{"empty session", func(r *native.RunRequest) { r.ThreadPassResume.NativeSessionID = " " }},
		{"non thread", func(r *native.RunRequest) { r.ThreadExecution = false }},
		{"plan mode", func(r *native.RunRequest) { r.WorkMode = "plan" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := threadPassRequest()
			req.ThreadPassResume = &native.ThreadPassResume{
				StartPass:       2,
				MaxPasses:       maxThreadPasses,
				NativeSessionID: "native-codex",
			}
			tc.mutFn(&req)
			if err := m.Run(t.Context(), "user-1", 7, req, func(native.Event) error { return nil }); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}
