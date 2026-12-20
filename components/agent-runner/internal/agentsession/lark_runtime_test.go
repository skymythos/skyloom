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
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// 只替换 ACP 子进程；目录准备、模型配置、握手、事件持久化与租约回收均走生产链路。
// 此矩阵不代表四种上游 CLI 或真实模型已通过验收。
func TestLarkCLISharedRuntimeLifecycle(t *testing.T) {
	t.Setenv("FUSION_LARK_CLI_CONNECTIONS", `[{"token":"inherited-stale-lark-lease"}]`)
	for _, definition := range agentruntime.All() {
		t.Run(definition.RuntimeID, func(t *testing.T) {
			manager := newLarkRuntimeManager(t, definition)
			input := runAdmissionRequest("lark-runtime", "first", "first")
			input.RuntimeID = definition.RuntimeID
			input.Model.Protocol = definition.ModelProtocols[0]
			input.Model.ContextWindowTokens, input.Model.MaxOutputTokens = 8192, 1024
			var previousPID int
			for _, phase := range []string{"first", "rotated", "clean"} {
				input.TurnID, input.Prompt = phase, phase
				input.LarkCLI = larkRuntimeConnections(definition.RuntimeID, phase)
				process := runLarkRuntimeTurn(t, manager, input)
				if process.command.Process.Pid == previousPID {
					t.Fatal("subsequent turn reused a process containing the previous lease")
				}
				previousPID = process.command.Process.Pid
				assertLarkRuntimeRetirement(t, manager, input, process)
			}
			assertLarkRuntimeTrace(t, manager)
			for _, phase := range []string{"first", "rotated"} {
				for _, connection := range larkRuntimeConnections(definition.RuntimeID, phase) {
					assertTreeOmits(t, manager.cfg.Root, connection.Token)
					assertTreeOmits(t, manager.cfg.Root, connection.URL)
				}
			}
			assertTreeOmits(t, manager.cfg.Root, "inherited-stale-lark-lease")
		})
	}
}

func larkRuntimeConnections(runtimeID, phase string) []native.LarkCLIConnection {
	if phase == "clean" {
		return nil
	}
	var connections []native.LarkCLIConnection
	for _, provider := range []string{"lark", "feishu"} {
		connections = append(connections, native.LarkCLIConnection{
			ID: provider + "-connection", Provider: provider, AppID: "app-" + provider,
			ExternalSubject: "user-" + provider, ExternalTenantID: "tenant-" + provider,
			URL:           "https://lark-proxy.invalid/" + runtimeID + "/" + phase + "/" + provider,
			Token:         "lark-lease-" + runtimeID + "-" + phase + "-" + provider,
			GrantedScopes: []string{"im:message"},
		})
	}
	return connections
}

func newLarkRuntimeManager(t *testing.T, definition agentruntime.Definition) *Manager {
	t.Helper()
	root := t.TempDir()
	script := filepath.Join(root, "lark-fixture.py")
	source := larkRuntimePreflight + fixture
	source = strings.Replace(source, "x=json.loads(line); method=x.get('method'); rid=x.get('id'); p=x.get('params',{})", "x=json.loads(line); method=x.get('method'); rid=x.get('id'); p=x.get('params',{})\n  record_method(method, p)", 1)
	source = strings.Replace(source, "assert authenticated; ", "assert authenticated or runtime_id in ('claude', 'deepseek'); ", 1)
	source = strings.Replace(source, "count += 1", "count += 1\n    emit_lark_failure()", 1)
	source = strings.Replace(source, "'text':'reply-'+str(count)", "'text':lease_probe", 1)
	if err := os.WriteFile(script, []byte(source), 0o700); err != nil {
		t.Fatal(err)
	}
	homes, err := json.Marshal(agentruntime.All())
	if err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7,
		Commands: map[string][]string{definition.RuntimeID: {"python3", script, definition.RuntimeID, definition.HomeEnv, definition.Home, string(homes)}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	return manager
}

func runLarkRuntimeTurn(t *testing.T, manager *Manager, input native.RunRequest) *runtime {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var events []native.Event
	var process *runtime
	err := manager.Run(ctx, "user-1", 7, input, func(event native.Event) error {
		events = append(events, event)
		if event.Kind == "completed" {
			manager.mu.Lock()
			process = manager.live[key(input.WorkspaceID, input.ConversationID)]
			manager.mu.Unlock()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || events[len(events)-1].Kind != "completed" || process == nil {
		t.Fatalf("run did not complete through a native process: %+v", events)
	}
	encoded, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	for _, connection := range input.LarkCLI {
		if strings.Contains(string(encoded), connection.Token) || strings.Contains(string(encoded), connection.URL) {
			t.Fatal("native event leaked a Lark lease")
		}
	}
	if len(input.LarkCLI) > 0 {
		assertLarkRuntimeFailureRedacted(t, events)
	} else if !strings.Contains(string(encoded), "clean-runtime") {
		t.Fatal("clean turn did not reach the ACP prompt")
	}
	return process
}

func assertLarkRuntimeFailureRedacted(t *testing.T, events []native.Event) {
	t.Helper()
	var messageRedacted, toolRedacted bool
	for _, event := range events {
		messageRedacted = messageRedacted || strings.Contains(event.Text, "lease-probe [REDACTED]")
		if event.Status == "failed" {
			toolRedacted = strings.Contains(string(event.Data), "missing_scope") && strings.Contains(string(event.Data), "[REDACTED]")
		}
	}
	if !messageRedacted || !toolRedacted {
		t.Fatalf("message/tool redaction path missing: message=%v tool=%v", messageRedacted, toolRedacted)
	}
}

func assertLarkRuntimeRetirement(t *testing.T, manager *Manager, input native.RunRequest, process *runtime) {
	t.Helper()
	manager.mu.Lock()
	live := manager.live[key(input.WorkspaceID, input.ConversationID)]
	manager.mu.Unlock()
	if len(input.LarkCLI) == 0 {
		if live != process {
			t.Fatal("clean process was unnecessarily retired")
		}
		return
	}
	if live != nil {
		t.Fatal("native process retained the turn's Lark lease")
	}
	select {
	case <-process.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("retired Lark process did not exit")
	}
}

func assertLarkRuntimeTrace(t *testing.T, manager *Manager) {
	t.Helper()
	path := filepath.Join(manager.cfg.Root, "sessions", "ws-1", "lark-runtime", "lark-trace")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for method, count := range map[string]int{"initialize": 3, "session/new": 1, "session/load": 2, "session/prompt": 3} {
		if got := strings.Count(string(content), method+"\n"); got != count {
			t.Errorf("%s count=%d, want %d; trace=%s", method, got, count, content)
		}
	}
}

const larkRuntimePreflight = `
import json, os, sys
runtime_id, home_env, native_home, homes_json = sys.argv[1:]
root = os.environ['HOME']
assert os.environ[home_env] == os.path.join(root, native_home), 'wrong selected CLI home'
trace_path = os.path.join(os.getcwd(), 'lark-trace')
trace = open(trace_path).read() if os.path.exists(trace_path) else ''
phase = ('first', 'rotated', 'clean')[trace.count('initialize\n')]
connections = json.loads(os.environ.get('FUSION_LARK_CLI_CONNECTIONS', '[]'))
expected = []
if phase != 'clean':
  for provider in ('lark', 'feishu'):
    expected.append({'id': provider+'-connection', 'provider': provider, 'appId': 'app-'+provider,
      'externalSubject': 'user-'+provider, 'externalTenantId': 'tenant-'+provider,
      'url': 'https://lark-proxy.invalid/'+runtime_id+'/'+phase+'/'+provider,
      'token': 'lark-lease-'+runtime_id+'-'+phase+'-'+provider, 'grantedScopes': ['im:message']})
assert connections == expected, 'Lark connection environment missing, stale or changed'
if phase == 'clean':
  assert 'FUSION_LARK_CLI_CONNECTIONS' not in os.environ, 'revoked lease still in environment'
for entry in json.loads(homes_json):
  home = os.path.join(root, entry['Home'])
  assert os.path.isdir(home), 'native home not prepared'
  for name in ('skymythos-codegraph', 'skymythos-kg-query', 'skymythos-connector-authorization'):
    assert os.path.isfile(os.path.join(home, 'skills', name, 'SKILL.md')), 'default skill missing'
  for name in ('lark-shared', 'lark-calendar'):
    skill = os.path.join(home, 'skills', name, 'SKILL.md')
    assert not os.path.exists(skill), 'Lark skill must not be materialized on disk'
lease_probe = 'clean-runtime'
if connections:
  lease_probe = 'lease-probe ' + ' '.join(c['token']+' Bearer '+c['token']+' '+c['url'] for c in connections)
def record_method(method, params):
  with open(trace_path, 'a') as log:
    log.write(method+'\n')
  if method == 'session/new':
    assert os.path.realpath(params['cwd']) == os.getcwd(), 'wrong session cwd'
  if method == 'session/load':
    assert params['sessionId'] == 'native-1', 'lost native conversation'
  if method == 'session/prompt':
    assert params['prompt'][0]['text'] == phase, 'wrong lease turn'
def emit_lark_failure():
  if not connections:
    return
  updates = [
    {'sessionUpdate':'tool_call', 'toolCallId':'lark-tool', 'title':'Lark lease probe', 'kind':'execute', 'status':'in_progress'},
    {'sessionUpdate':'tool_call_update', 'toolCallId':'lark-tool', 'status':'failed', 'rawOutput':{'content':[{'type':'text','text':'missing_scope '+lease_probe}]}}
  ]
  for update in updates:
    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':update}}), flush=True)
`
