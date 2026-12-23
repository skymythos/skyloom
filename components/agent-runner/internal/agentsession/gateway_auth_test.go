package agentsession

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

func TestNativeSessionsUseFrozenGatewayAuthenticationWithoutProxyOrPersistence(t *testing.T) {
	for _, scope := range []string{"main", "sidecar"} {
		for _, tc := range []struct {
			name, runtimeID, providerID, protocol string
		}{
			{name: "codex", runtimeID: "codex", protocol: "openai-responses"},
			{name: "claude direct anthropic", runtimeID: "claude", providerID: "anthropic", protocol: "anthropic-messages"},
			{name: "claude compatible gateway", runtimeID: "claude", providerID: "deepseek", protocol: "anthropic-messages"},
			{name: "pi responses", runtimeID: "pi", providerID: "openai", protocol: "openai-responses"},
			{name: "pi messages", runtimeID: "pi", providerID: "anthropic", protocol: "anthropic-messages"},
			{name: "pi chat completions", runtimeID: "pi", providerID: "compatible", protocol: "openai-chat-completions"},
		} {
			t.Run(scope+"/"+tc.name, func(t *testing.T) {
				root, scriptRoot := t.TempDir(), t.TempDir()
				model := agentbotv1.Model{Protocol: tc.protocol, BaseURL: "https://gateway.example.test/v1", APIKey: "frozen-key-" + strings.ReplaceAll(tc.name, " ", "-"), ModelID: "frozen-model", ProviderID: tc.providerID}
				script := filepath.Join(scriptRoot, "gateway-fixture.py")
				if err := os.WriteFile(script, []byte(gatewayAuthFixture(tc.runtimeID, model)), 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("ANTHROPIC_CUSTOM_MODEL_OPTION", "ambient-model")
				t.Setenv("FUSION_PI_CONFIG_SOURCE", "local_cli")
				t.Setenv("FUSION_PI_MODEL", "ambient-model")
				t.Setenv("FUSION_PI_EXECUTABLE", "/ambient/pi")
				t.Setenv("HTTP_PROXY", "http://legacy-control-plane-proxy.invalid:8082")
				t.Setenv("https_proxy", "http://legacy-control-plane-proxy.invalid:8082")
				manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{tc.runtimeID: {"python3", script}}})
				if err != nil {
					t.Fatal(err)
				}
				defer manager.Close()
				if scope == "main" {
					input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: tc.runtimeID, RuntimeGeneration: 7, Model: model, Prompt: "verify", ActionMode: "automatic"}
					events := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
					if events[len(events)-1].Kind != "completed" {
						t.Fatalf("main session did not complete: %+v", events)
					}
				} else {
					input := agentbotv1.SidecarRunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", RequestID: "request-1", RuntimeID: tc.runtimeID, RuntimeGeneration: 7, Model: model, Prompt: "verify", TimeoutSeconds: 10}
					events := serveSidecar(t, manager.Handler(), input)
					if events[len(events)-1].Kind != "completed" {
						t.Fatalf("sidecar events = %+v", events)
					}
				}
				assertTreeOmits(t, root, model.APIKey)
			})
		}
	}
}

func TestPiSessionMaterializesFrozenModelAndReducerWithoutPersistingCredential(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := prepareNativeConfigDirectories(home); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{native: newTestNative(t)}
	model := agentbotv1.Model{Protocol: "openai-chat-completions", BaseURL: "https://gateway.example.test/v1", APIKey: "frozen-secret", ModelID: "main-model", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000}}
	if err := manager.prepareModelCatalog(home, "pi", model); err != nil {
		t.Fatal(err)
	}
	models, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"api": "openai-completions"`, `"apiKey": "$FUSION_LLM_GATEWAY_API_KEY"`, `"id": "main-model"`, `"contextWindow": 128000`} {
		if !strings.Contains(string(models), expected) {
			t.Fatalf("Pi models.json missing %s: %s", expected, models)
		}
	}
	if strings.Contains(string(models), model.APIKey) {
		t.Fatal("Pi configuration persisted the frozen credential")
	}
	environment := strings.Join(manager.nativeProcessEnvironment(home, "pi", model, nil), "\n")
	if !strings.Contains(environment, "PI_CODING_AGENT_DIR="+filepath.Join(home, ".pi", "agent")) || !strings.Contains(environment, "FUSION_LLM_GATEWAY_API_KEY="+model.APIKey) || strings.Contains(environment, "CODEX_CONFIG=") {
		t.Fatalf("Pi environment is not isolated: %s", environment)
	}
}

func TestModelFingerprintIncludesPiRouteAndProtocol(t *testing.T) {
	t.Parallel()
	base := agentbotv1.Model{Identity: "gateway@4/profile", ProviderID: "openai", ModelID: "main", Protocol: "openai-responses", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000, MaxOutputTokens: 8192}}
	variants := []agentbotv1.Model{base, base}
	variants[0].Protocol = "openai-chat-completions"
	variants[1].ProviderID = "compatible"
	for _, variant := range variants {
		if fingerprint(base) == fingerprint(variant) {
			t.Fatalf("model fingerprint ignored frozen route or capacity change: %#v", variant)
		}
	}
}

func gatewayAuthFixture(runtimeID string, model agentbotv1.Model) string {
	apiKey, authToken := model.APIKey, ""
	if runtimeID == "claude" && !strings.EqualFold(model.ProviderID, "anthropic") {
		apiKey, authToken = "", model.APIKey
	}
	return fmt.Sprintf(`import json, os, sys
runtime=%s
base_url=%s
api_key=%s
auth_token=%s
model_id=%s
for name in ('HTTP_PROXY', 'http_proxy', 'HTTPS_PROXY', 'https_proxy', 'ALL_PROXY', 'all_proxy', 'NO_PROXY', 'no_proxy', 'FTP_PROXY', 'ftp_proxy'):
  assert name not in os.environ, name + ' leaked into native ACP runtime'
if runtime != 'claude':
  assert 'ANTHROPIC_CUSTOM_MODEL_OPTION' not in os.environ
if runtime == 'claude':
  assert os.environ['ANTHROPIC_MODEL'] == model_id
  assert os.environ['ANTHROPIC_CUSTOM_MODEL_OPTION'] == model_id
  assert os.environ['ANTHROPIC_BASE_URL'] == base_url
  assert os.environ.get('ANTHROPIC_API_KEY') == api_key
  assert os.environ.get('ANTHROPIC_AUTH_TOKEN') == auth_token
elif runtime == 'codex':
  assert json.loads(os.environ['CODEX_CONFIG'])['model'] == model_id
else:
  agent_dir=os.environ['PI_CODING_AGENT_DIR']
  assert os.environ['FUSION_LLM_GATEWAY_API_KEY'] == api_key
  assert os.environ['FUSION_PI_CONFIG_SOURCE'] == 'platform'
  assert os.environ['FUSION_PI_MODEL'] == model_id
  assert os.environ['FUSION_PI_EXECUTABLE'] == 'pi'
  models=json.load(open(os.path.join(agent_dir, 'models.json')))
  assert models['providers']['fusion-development-gateway']['models'][0]['id'] == model_id
authenticated=False
for line in sys.stdin:
  request=json.loads(line); method=request.get('method'); request_id=request.get('id'); params=request.get('params', {})
  if method == 'initialize': result={'protocolVersion': 1, 'agentCapabilities': {'loadSession': True}, 'authMethods': []}
  elif method == 'authenticate':
    assert runtime in ('codex', 'pi')
    gateway=params['_meta']['gateway']
    assert gateway['baseUrl'] == base_url
    assert gateway['headers']['Authorization'] == 'Bearer ' + api_key
    assert gateway['providerName'] == ('fusion-development-gateway' if runtime == 'pi' else 'openai')
    authenticated=True; result={}
  elif method == 'session/new':
    assert authenticated == (runtime in ('codex', 'pi'))
    result={'sessionId': 'fixture-session', 'configOptions': [{'id':'mode','category':'mode','type':'select','currentValue':'default','options':[{'value':'default','name':'Default'},{'value':'read-only','name':'Read-only'},{'value':'plan','name':'Plan'},{'value':'agent-full-access','name':'Full Access'},{'value':'bypassPermissions','name':'Bypass'}]}], 'modes': {'currentModeId': 'default', 'availableModes': [{'id': 'default', 'name': 'Default'}, {'id': 'plan', 'name': 'Plan'}]}}
  elif method == 'session/set_config_option':
    result={'configOptions': [{'id':'mode','category':'mode','type':'select','currentValue':params['value'],'options':[{'value':'default','name':'Default'},{'value':'read-only','name':'Read-only'},{'value':'plan','name':'Plan'},{'value':'agent-full-access','name':'Full Access'},{'value':'bypassPermissions','name':'Bypass'}]}]}
  elif method == 'session/prompt':
    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'fixture-session','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'gateway configured'}}}}), flush=True)
    result={'stopReason':'end_turn'}
  elif method in ('session/load', 'session/cancel'): result={}
  else: result={}
  if request_id is not None:
    print(json.dumps({'jsonrpc':'2.0','id':request_id,'result':result}), flush=True)
`, strconv.Quote(runtimeID), strconv.Quote(model.BaseURL), strconv.Quote(apiKey), strconv.Quote(authToken), strconv.Quote(model.ModelID))
}

func assertTreeOmits(t *testing.T, root, secret string) {
	t.Helper()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		contents, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(contents), secret) {
			return fmt.Errorf("credential persisted in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
