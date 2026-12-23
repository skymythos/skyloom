package agentsession

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestQwenChatUsesNativeSubscriptionWithoutGateway(t *testing.T) {
	t.Setenv("QWEN_HOME", "/incorrect")
	t.Setenv("OPENAI_API_KEY", "irrelevant-test-key")
	t.Setenv("DASHSCOPE_API_KEY", "irrelevant-test-key")
	t.Setenv("FUSION_LLM_GATEWAY_API_KEY", "irrelevant-test-key")
	script := filepath.Join(t.TempDir(), "qwen.py")
	if err := os.WriteFile(script, []byte(subscriptionACPFixture), 0600); err != nil {
		t.Fatal(err)
	}
	var acquired, released int
	manager, err := newTestManager(Config{
		Root: t.TempDir(), OwnerID: "user-1", Generation: 7,
		Commands:               map[string][]string{"qwen": {"python3", script}},
		SubscriptionWorkingDir: t.TempDir(),
		SubscriptionEnvironment: func(_ context.Context, req agentbotv1.RunRequest) ([]string, func(), error) {
			if req.WorkspaceID != "ws-1" || req.Model.SubscriptionRevision != "current-account" {
				return nil, nil, errors.New("invalid selection")
			}
			acquired++
			return []string{"QWEN_HOME=/profile/current"}, func() { released++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	input := agentbotv1.RunRequest{
		RuntimeGeneration: 7, WorkspaceID: "ws-1", ConversationID: "conv-1", RuntimeID: "qwen",
		ActionMode: "confirm_each", Prompt: "use the selected subscription",
		Model: agentbotv1.Model{ProviderID: "qwen", Protocol: "openai-chat-completions", ModelID: "qwen-model", SubscriptionRevision: "current-account"},
	}
	for _, turn := range []string{"turn-1", "turn-2"} {
		input.TurnID = turn
		body := serveRunBody(t, manager.Handler(), input)
		events := decodeSidecarEvents(t, []byte(body))
		if len(events) == 0 || events[len(events)-1].Kind != "completed" || !strings.Contains(body, "subscription reply") {
			t.Fatalf("Qwen native Chat did not complete: %s", body)
		}
	}
	if acquired != 2 || released != 2 || len(manager.live) != 0 {
		t.Fatalf("native profile lease leaked: acquired %d, released %d, live %d", acquired, released, len(manager.live))
	}
	input.TurnID = "turn-3"
	input.Model.SubscriptionRevision = "revoked-account"
	if err := manager.Run(t.Context(), "user-1", 7, input, func(agentbotv1.Event) error { return nil }); err == nil {
		t.Fatal("revoked subscription was admitted")
	}
	input.Model.SubscriptionRevision = "current-account"
	input.MemberID = "employee"
	if err := manager.Run(t.Context(), "user-1", 7, input, func(agentbotv1.Event) error { return nil }); err == nil {
		t.Fatal("employee was allowed to use the personal subscription")
	}
}

func TestQwenSubscriptionRejectsAmbiguousWorkspace(t *testing.T) {
	t.Parallel()
	trustedDir := t.TempDir()
	workspace := t.TempDir()
	input := agentbotv1.RunRequest{
		RuntimeID: "qwen",
		Model:     agentbotv1.Model{ProviderID: "qwen", Protocol: "openai-chat-completions", ModelID: "qwen-model", SubscriptionRevision: "current-account"},
	}
	for _, path := range []string{"relative", workspace + ",/extra", workspace + " "} {
		command := &exec.Cmd{Args: []string{"qwen", "--acp"}}
		if err := configureSubscriptionCommand(command, &conversation{WorkingDirectory: path}, trustedDir, input); err == nil {
			t.Errorf("accepted ambiguous workspace %q", path)
		}
	}
}

func TestSubscriptionWorkspacePromptConstrainsDeliverablesToArtifacts(t *testing.T) {
	got := subscriptionWorkspacePrompt("/workspace/sessions/w1/c1", "请输出 outputs/report.md")
	for _, want := range []string{"/workspace/sessions/w1/c1", "绝对路径", "禁止在会话根目录", "artifacts/outputs/", "请输出 outputs/report.md"} {
		if !strings.Contains(got, want) {
			t.Errorf("subscriptionWorkspacePrompt missing %q: %s", want, got)
		}
	}
}

const subscriptionACPFixture = `
import json, os, sys

assert os.environ.get('QWEN_HOME') == '/profile/current'
assert len(sys.argv) == 3
assert sys.argv[1] == '--model=qwen-model'
assert sys.argv[2].startswith('--include-directories=')
workspace = sys.argv[2].partition('=')[2]
assert os.path.isdir(workspace) and workspace != os.getcwd()
for name in ('OPENAI_API_KEY', 'DASHSCOPE_API_KEY', 'FUSION_LLM_GATEWAY_API_KEY', 'CODEX_CONFIG'):
    assert name not in os.environ

model = 'qwen-model(qwen-subscription)'
config = [
    {'id':'mode','category':'mode','type':'select','currentValue':'default','options':[{'value':'default','name':'Default'}]},
    {'id':'model','category':'model','type':'select','currentValue':model,'options':[{'value':model,'name':'Qwen'}]},
]
ready = False
for line in sys.stdin:
    request = json.loads(line)
    method = request.get('method')
    if method == 'initialize':
        result = {'protocolVersion':1,'agentCapabilities':{'loadSession':True},'authMethods':[]}
    elif method == 'session/new':
        assert request['params']['cwd'] != workspace
        with open('subscription-session', 'x') as session:
            session.write('persisted')
        ready = True
        result = {'sessionId':'native-qwen','configOptions':config}
    elif method == 'session/load':
        assert request['params']['sessionId'] == 'native-qwen'
        assert open('subscription-session').read() == 'persisted'
        ready = True
        result = {'configOptions':config}
    elif method == 'session/prompt':
        assert ready
        assert workspace in request['params']['prompt'][0]['text']
        print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-qwen','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'subscription reply'}}}}), flush=True)
        result = {'stopReason':'end_turn'}
    elif method == 'initialized':
        continue
    else:
        raise AssertionError('unexpected ACP method: ' + str(method))
    print(json.dumps({'jsonrpc':'2.0','id':request['id'],'result':result}), flush=True)
`

func TestOpenAISubscriptionUsesLoopbackRouteAndReleasesTurn(t *testing.T) {
	script := filepath.Join(t.TempDir(), "pi.py")
	if err := os.WriteFile(script, []byte(openAISubscriptionACPFixture), 0600); err != nil {
		t.Fatal(err)
	}
	var acquired, released int
	manager, err := newTestManager(Config{
		Root: t.TempDir(), OwnerID: "user-1", Generation: 7,
		Commands: map[string][]string{"pi": {"python3", script}},
		SubscriptionModelRoute: func(_ context.Context, req agentbotv1.RunRequest) (string, string, func(), error) {
			if req.Model.ProviderID != "openai" || req.Model.SubscriptionRevision != "rev-openai" {
				return "", "", nil, errors.New("invalid OpenAI subscription")
			}
			acquired++
			return "http://127.0.0.1:19999/v1", "ephemeral-turn-token", func() { released++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	input := agentbotv1.RunRequest{
		RuntimeGeneration: 7, WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "pi",
		ActionMode: "confirm_each", Prompt: "use OpenAI subscription",
		Model: agentbotv1.Model{ProviderID: "openai", Protocol: "openai-responses", ModelID: "gpt-6.1-sol", SubscriptionRevision: "rev-openai"},
	}
	body := serveRunBody(t, manager.Handler(), input)
	events := decodeSidecarEvents(t, []byte(body))
	if len(events) == 0 || events[len(events)-1].Kind != "completed" || !strings.Contains(body, "openai subscription reply") {
		t.Fatalf("OpenAI subscription turn failed: %s", body)
	}
	if acquired != 1 || released != 1 || len(manager.live) != 0 {
		t.Fatalf("OpenAI route lease leaked: acquired=%d released=%d live=%d", acquired, released, len(manager.live))
	}
}

const openAISubscriptionACPFixture = `
import json, os, sys

assert os.environ.get('FUSION_LLM_GATEWAY_API_KEY') == 'ephemeral-turn-token'
config = [
    {'id':'mode','category':'mode','type':'select','currentValue':'default','options':[{'value':'default','name':'Default'}]},
    {'id':'model','category':'model','type':'select','currentValue':'gpt-6.1-sol','options':[{'value':'gpt-6.1-sol','name':'GPT 6.1 Sol'}]},
]
for line in sys.stdin:
    request = json.loads(line)
    method = request.get('method')
    if method == 'initialize':
        result = {'protocolVersion':1,'agentCapabilities':{'loadSession':True},'authMethods':[{'id':'gateway','name':'Gateway'}]}
    elif method == 'authenticate':
        gw = request['params']['_meta']['gateway']
        assert gw['baseUrl'] == 'http://127.0.0.1:19999/v1'
        assert gw['headers']['Authorization'] == 'Bearer ephemeral-turn-token'
        result = {}
    elif method == 'session/new':
        result = {'sessionId':'native-openai','configOptions':config}
    elif method == 'session/set_config_option':
        result = {'configOptions':config}
    elif method == 'session/prompt':
        print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-openai','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'openai subscription reply'}}}}), flush=True)
        result = {'stopReason':'end_turn'}
    elif method == 'initialized':
        continue
    else:
        raise AssertionError('unexpected ACP method: ' + str(method))
    print(json.dumps({'jsonrpc':'2.0','id':request['id'],'result':result}), flush=True)
`
