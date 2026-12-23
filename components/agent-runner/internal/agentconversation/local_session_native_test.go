package agentconversation

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

const localSessionACPFixture = `
import json, os, sys, urllib.request
mode='agent'
def call_mcp(server,method,params):
 headers={v['name']:v['value'] for v in server.get('headers',[])}
 headers.update({'Content-Type':'application/json','Accept':'application/json, text/event-stream','MCP-Protocol-Version':'2025-03-26'})
 body=json.dumps({'jsonrpc':'2.0','id':1,'method':method,'params':params}).encode()
 with urllib.request.urlopen(urllib.request.Request(server['url'],data=body,headers=headers),timeout=5) as response:
  text=response.read().decode()
  if text.startswith('event:') or text.startswith('data:'): text=next(line[5:].strip() for line in text.splitlines() if line.startswith('data:'))
  return json.loads(text)['result']
def list_tools(server):
 call_mcp(server,'initialize',{'protocolVersion':'2025-03-26','capabilities':{},'clientInfo':{'name':'fixture','version':'1'}})
 return sorted(v['name'] for v in call_mcp(server,'tools/list',{})['tools'])
def options():
 return [{'id':'mode','category':'mode','type':'select','currentValue':mode,'options':[{'value':'agent','name':'Agent'},{'value':'agent-full-access','name':'Full Access'}]}]
for line in sys.stdin:
 x=json.loads(line); method=x.get('method'); rid=x.get('id'); p=x.get('params',{})
 if method=='initialize': result={'protocolVersion':1,'agentCapabilities':{'loadSession':True},'authMethods':[]}
 elif method=='authenticate': result={}
 elif method in ('session/new','session/load'):
  servers=p.get('mcpServers',[])
  record={'method':method,'servers':[{'name':v.get('name'),'meta':v.get('_meta',{}),'tools':list_tools(v)} for v in servers], 'privateLeaked':any(v.get('url')==sys.argv[2] for v in servers)}
  with open(sys.argv[1],'a') as f: f.write(json.dumps(record)+'\n')
  result={'configOptions':options()}
  if method=='session/new': result['sessionId']='native-1'
 elif method=='session/set_config_option': mode=p.get('value'); result={'configOptions':options()}
 elif method=='session/prompt': result={'stopReason':'end_turn'}
 else: result={}
 print(json.dumps({'jsonrpc':'2.0','id':rid,'result':result}),flush=True)
`

type sessionNativeExecutor struct{ manager *agentsession.Manager }

func (e sessionNativeExecutor) Run(ctx context.Context, in native.RunRequest, emit func(native.Event) error) error {
	return e.manager.Run(agentsession.WithConversationJournal(ctx), "owner", 7, in, emit)
}
func (e sessionNativeExecutor) RunWithAdmission(ctx context.Context, in native.RunRequest, admit func() (native.RunRequest, error), emit func(native.Event) error) error {
	return e.manager.RunWithAdmission(agentsession.WithConversationJournal(ctx), "owner", 7, in, admit, emit)
}
func (e sessionNativeExecutor) Permission(ctx context.Context, in native.PermissionResponse) error {
	return e.manager.Permission(ctx, "owner", 7, in)
}

type nativeFixtureCapture struct {
	Method        string `json:"method"`
	PrivateLeaked bool   `json:"privateLeaked"`
	Servers       []struct {
		Name  string         `json:"name"`
		Meta  map[string]any `json:"meta"`
		Tools []string       `json:"tools"`
	} `json:"servers"`
}

func startSessionNativeFixture(t *testing.T) (*Store, *Server, string, native.MCPServer) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is unavailable")
	}
	root := canonicalTemp(t)
	script := filepath.Join(root, "agent.py")
	log := filepath.Join(root, "sessions.jsonl")
	if err := os.WriteFile(script, []byte(localSessionACPFixture), 0600); err != nil {
		t.Fatal(err)
	}
	var allowed atomic.Bool
	allowed.Store(true)
	auth := sessionToolAuthorization(t, &allowed)
	manager, err := agentsession.New(agentsession.Config{Root: root, OwnerID: "owner", Generation: 7, NativeFactory: acpbot.New, Commands: map[string][]string{"codex": {"python3", script, log, auth.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	store := openTest(t)
	server, err := NewServer(t.Context(), store, 7, sessionNativeExecutor{manager})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return store, server, log, auth
}

func acceptSessionNativeTurn(t *testing.T, store *Store, server *Server, auth native.MCPServer, number string, endpoints ...native.MCPServer) {
	t.Helper()
	input := fixture("native-session")
	input.Turn.ID = "native-turn-" + number
	input.Turn.MessageID = "native-message-" + number
	input.Turn.RequestSHA256 = digest(number)
	input.Message.ID = input.Turn.MessageID
	input.Message.TurnID = input.Turn.ID
	input.CreateConversation = number == "one"
	input.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "system_skill", ID: "public", Name: "Public", Version: "v1", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("skill")}}}}}
	request := native.RunRequest{WorkspaceID: input.Conversation.WorkspaceID, ConversationID: input.Conversation.ID, TurnID: input.Turn.ID, RuntimeID: "codex", RuntimeGeneration: 7, Prompt: "hello", ActionMode: "automatic", Model: native.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, SessionTools: &native.SessionTools{Version: native.SessionToolsProjectVersion, Tools: []string{native.SessionToolSkillRead, native.SessionToolPresentUI, native.SessionToolAskUser, native.SessionToolProjectMemoryRecall, native.SessionToolProjectMemoryRemember, native.SessionToolProjectThreadGet, native.SessionToolProjectThreadDeliveryGet, native.SessionToolProjectThreadDeliveryCapture, native.SessionToolProjectThreadReview}, Authorization: auth}}
	request.MCPServers = endpoints
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	response, err := server.Call(ctx, &api.Request{Operation: "accept", WorkspaceID: request.WorkspaceID, IdempotencyKey: "native-" + number, Accept: &input, Native: &request})
	if err != nil || response.Error != "" {
		t.Fatalf("accept %s: %+v %v", number, response, err)
	}
	waitProjectTurn(t, store, request.ConversationID, request.TurnID, "succeeded")
	waitCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err = server.WaitTurnStopped(waitCtx, request.TurnID); err != nil {
		t.Fatal(err)
	}
}

func readNativeFixtureCaptures(t *testing.T, path string) []nativeFixtureCapture {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := file.Close(); e != nil {
			t.Error(e)
		}
	}()
	var records []nativeFixtureCapture
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var record nativeFixtureCapture
		if err = json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	if err = scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return records
}

func TestSessionToolsReachRealManagerACPNewAndLoad(t *testing.T) {
	t.Parallel()
	store, server, log, auth := startSessionNativeFixture(t)
	acceptSessionNativeTurn(t, store, server, auth, "one")
	acceptSessionNativeTurn(t, store, server, auth, "two")
	records := readNativeFixtureCaptures(t, log)
	if len(records) != 2 || records[0].Method != "session/new" || records[1].Method != "session/load" {
		t.Fatalf("session requests: %+v", records)
	}
	for _, record := range records {
		if record.PrivateLeaked || len(record.Servers) != 3 {
			t.Fatalf("private endpoint exposed or wrong servers: %+v", record)
		}
		names := map[string]bool{}
		for _, entry := range record.Servers {
			names[entry.Name] = true
			if entry.Name == native.SessionToolsServerName {
				raw, _ := json.Marshal(entry.Meta["fusion.io/readOnlyTools"])
				if string(raw) != `["system_skill_read__v1","skymythos_ui_present__v1"]` {
					t.Fatalf("readonly metadata: %s", raw)
				}
				tools, _ := json.Marshal(entry.Tools)
				if string(tools) != `["skymythos_ui_present__v1","system_skill_read__v1"]` {
					t.Fatalf("pure tools: %s", tools)
				}
			}
			if entry.Name == "skymythos-project" {
				raw, _ := json.Marshal(entry.Meta["fusion.io/readOnlyTools"])
				if string(raw) != `["project_memory_recall__v1","project_thread_get__v1","project_thread_delivery_get__v1"]` {
					t.Fatalf("project readonly metadata: %s", raw)
				}
				if len(entry.Tools) != 6 {
					t.Fatalf("project tools: %+v", entry.Tools)
				}
			}
			if entry.Name == "skymythos-user-question" && entry.Meta["fusion.io/readOnlyTools"] != nil {
				t.Fatalf("question marked readonly: %+v", entry.Meta)
			}
			if entry.Name == "skymythos-user-question" && (len(entry.Tools) != 1 || entry.Tools[0] != native.SessionToolAskUser) {
				t.Fatalf("question tools: %+v", entry.Tools)
			}
		}
		if !names[native.SessionToolsServerName] || !names["skymythos-user-question"] || !names["skymythos-project"] || names[native.SessionToolsAuthorizationServerName] {
			t.Fatalf("wrong MCP names: %+v", names)
		}
	}
}
