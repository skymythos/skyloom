package development

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"

	local "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func TestConversationGRPCSQLiteAndNativeSessionResume(t *testing.T) {
	t.Parallel()
	testConversationGRPC(t, false, 0)
}
func TestQuestionACPGRPCSQLiteSameTurn(t *testing.T) {
	t.Parallel()
	testConversationGRPC(t, true, 0)
}
func TestConversationGRPCBurstAndJournalRebuild(t *testing.T) {
	t.Parallel()
	testConversationGRPC(t, false, 5000)
}
func testConversationGRPC(t *testing.T, ask bool, burst int) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	script := writeNativeConversationFixture(t, root)
	if burst > 0 {
		injectNativeBurst(t, script, burst)
	}
	if ask {
		fixture, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		injection := ` elif method=='session/prompt':
  print(json.dumps({'jsonrpc':'2.0','id':'ask-'+p['sessionId'],'method':'elicitation/create','params':{'sessionId':p['sessionId'],'mode':'form','message':'选择方案','requestedSchema':{'type':'object','properties':{'choice':{'type':'string','enum':['A','B']}},'required':['choice']}}}),flush=True)
  answer=json.loads(sys.stdin.readline())
  if answer.get('result',{}).get('content',{}).get('choice')!='B':raise Exception('answer did not return to the same ACP call')`
		fixture = []byte(strings.Replace(string(fixture), " elif method=='session/prompt':", injection, 1))
		if err := os.WriteFile(script, fixture, 0700); err != nil {
			t.Fatal(err)
		}
	}
	type stack struct {
		client *grpc.ClientConn
		close  func()
	}
	start := func() stack {
		store, e := local.Open(filepath.Join(root, ".fusion", "conversations"), "owner")
		if e != nil {
			t.Fatal(e)
		}
		manager, e := agentsession.New(agentsession.Config{NativeFactory: acpbot.New, NativeEventHistory: store.NativeTurnEvents, Root: root, OwnerID: "owner", Generation: 7, Questions: store, Commands: map[string][]string{"codex": {"python3", script}, "claude": {"python3", script}}})
		if e != nil {
			t.Fatal(e)
		}
		server, e := local.NewServer(context.Background(), store, 7, conversationNativeExecutor{sessions: manager, owner: "owner", generation: 7})
		if e != nil {
			t.Fatal(e)
		}
		handler, stop := conversationHTTPHandler(http.NotFoundHandler(), server)
		httpServer := httptest.NewServer(handler)
		client, e := grpc.NewClient(httpServer.Listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
		if e != nil {
			t.Fatal(e)
		}
		return stack{client: client, close: func() {
			client.Close()
			stop()
			httpServer.Close()
			server.Close()
			manager.Close()
			store.Close()
		}}
	}
	current := start()
	defer func() { current.close() }()
	ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	call := func(q api.Request) json.RawMessage {
		t.Helper()
		result, e := api.Call(ctx, current.client, q)
		if e != nil || result.Error != "" {
			t.Fatalf("RPC %s: %v %s", q.Operation, e, result.Error)
		}
		return result.Data
	}
	burstTimeout := 10
	waitTimeout := 20 * time.Second
	var burstCursor uint64
	if burst > 0 {
		// 5000 条真实 ACP 通知在 -race 下需要额外的编码、事务与重放时间。
		burstTimeout, waitTimeout = 60, 90*time.Second
	}
	Run := func(id string, create bool) api.Detail {
		now := time.Now().UTC()
		sum := sha256.Sum256([]byte(id))
		a := api.Accept{CreateConversation: create, Conversation: api.Conversation{ID: "conversation", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", RuntimeID: "codex", ActionMode: "automatic", Title: "中文协作", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}, Message: api.Message{ID: id + "-message", ConversationID: "conversation", TurnID: id, Role: "user", Text: "继续处理中文 🌍", CreatedAt: now}, Turn: api.Turn{ID: id, ConversationID: "conversation", WorkspaceID: "workspace", UserID: "owner", MessageID: id + "-message", RequestSHA256: hex.EncodeToString(sum[:]), Model: json.RawMessage(`{"modelId":"test"}`), CreatedAt: now}, Job: json.RawMessage(`{}`)}
		call(api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: id, Accept: &a, Native: &native.RunRequest{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: id, RuntimeID: "codex", RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-responses", BaseURL: "https://fixture.example/v1", APIKey: "transient", ModelID: "test", Identity: "stable"}, Prompt: a.Message.Text, ActionMode: "automatic", TimeoutSeconds: burstTimeout}})
		if burst > 0 {
			awaitBurstTurn(t, call, id, &burstCursor)
		}
		deadline := time.Now().Add(waitTimeout)
		for time.Now().Before(deadline) {
			var d api.Detail
			if json.Unmarshal(call(api.Request{Operation: "get", WorkspaceID: "workspace", ConversationID: "conversation"}), &d) != nil {
				t.Fatal("decode")
			}
			if ask {
				for _, q := range d.Questions {
					if q.State == uq.StatePending {
						if q.TurnID != id || q.WaitState != uq.WaitWaiting {
							t.Fatalf("wrong question scope: %+v", q)
						}
						value, _ := json.Marshal(uq.RespondRequest{QuestionID: q.ID, Action: "accept", Answers: json.RawMessage(`{"choice":"B"}`), ExpectedRevision: q.Revision, IdempotencyKey: "answer-" + q.ID})
						call(api.Request{Operation: "question.respond", WorkspaceID: "workspace", ConversationID: "conversation", Value: value})
					}
				}
			}
			for _, turn := range d.Turns {
				if turn.ID == id {
					if turn.Status == "failed" {
						t.Fatalf("native failure: turn=%s status=%s code=%s message=%s events=%d", turn.ID, turn.Status, turn.FailureCode, turn.FailureMessage, len(d.Events))
					}
					if turn.Status == "succeeded" {
						if ask {
							found := false
							for _, q := range d.Questions {
								if q.TurnID == id {
									found = true
									if q.WaitState != uq.WaitReturned || q.State != uq.StateAnswered {
										t.Fatalf("unreturned question: %+v", q)
									}
								}
							}
							if !found {
								t.Fatal("missing durable question")
							}
						}
						return d
					}
				}
			}
			ticker := time.NewTicker(10 * time.Millisecond)
			select {
			case <-ticker.C:
				ticker.Stop()
			case <-t.Context().Done():
				ticker.Stop()
				t.Fatal(t.Context().Err())
			}
		}
		t.Fatal("timeout")
		return api.Detail{}
	}
	burstPrefix := strings.Repeat("片", burst)
	if d := Run("turn-1", true); len(d.Messages) != 2 || d.Messages[1].Text != burstPrefix+".agent-home:1" {
		t.Fatalf("first %+v", d.Messages)
	}
	if d := Run("turn-2", false); len(d.Messages) != 4 || d.Messages[3].Text != burstPrefix+".agent-home:2" {
		t.Fatalf("second %+v", d.Messages)
	}
	current.close()
	if burst > 0 {
		removeConversationProjection(t, root)
	}
	current = start()
	if d := Run("turn-3", false); len(d.Messages) != 6 || d.Messages[5].Text != burstPrefix+".agent-home:3" {
		t.Fatalf("restart %+v", d.Messages)
	}
	logs, err := filepath.Glob(filepath.Join(root, ".agent-sessions", "turn-*.ndjson"))
	if err != nil || len(logs) != 0 {
		t.Fatalf("duplicate main event logs: %v %v", logs, err)
	}
	wrong := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "6"))
	if _, err = api.Call(wrong, current.client, api.Request{Operation: "list", WorkspaceID: "workspace"}); err == nil {
		t.Fatal("stale generation accepted")
	}
}

func writeNativeConversationFixture(t *testing.T, root string) string {
	t.Helper()
	script := filepath.Join(root, "native-fixture.py")
	fixture := `import json,os,sys
for line in sys.stdin:
 x=json.loads(line); method=x.get('method');rid=x.get('id');p=x.get('params',{});result={}
 opts=[{'id':'mode','type':'select','category':'mode','currentValue':'default','options':[{'value':'default','name':'Default'},{'value':'agent-full-access','name':'Full access'},{'value':'bypassPermissions','name':'Bypass'}]}]
 if method=='initialize':result={'protocolVersion':1,'agentCapabilities':{'loadSession':True},'authMethods':[]}
 elif method=='session/new':
  open(os.path.join(os.getcwd(),'native-created'),'a').write(os.environ['HOME']+'\n');result={'sessionId':os.path.basename(os.environ['HOME']),'configOptions':opts}
 elif method=='session/load':result={'configOptions':opts}
 elif method=='session/set_config_option':
  for opt in opts:
   if opt['id']==p['configId']:opt['currentValue']=p['value']
  result={'configOptions':opts}
 elif method=='session/prompt':
  path=os.path.join(os.environ['HOME'],'counter');count=int(open(path).read())+1 if os.path.exists(path) else 1;open(path,'w').write(str(count))
  open(os.path.join(os.getcwd(),'role-prompts'),'a').write(p['prompt'][0]['text']+'\n')
  print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':p['sessionId'],'update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':os.path.basename(os.environ['HOME'])+':'+str(count)}}}}),flush=True);result={'stopReason':'end_turn'}
 if rid is not None:print(json.dumps({'jsonrpc':'2.0','id':rid,'result':result}),flush=True)
`
	if err := os.WriteFile(script, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}

	return script
}
