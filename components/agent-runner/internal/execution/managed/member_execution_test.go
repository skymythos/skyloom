package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	conversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

type unusedConversationExecutor struct{}

func (unusedConversationExecutor) Run(context.Context, agentbotv1.RunRequest, func(agentbotv1.Event) error) error {
	return errors.New("unused")
}
func (unusedConversationExecutor) Permission(context.Context, agentbotv1.PermissionResponse) error {
	return errors.New("unused")
}

func TestMemberExecutionIsAsyncScopedDurableAndDoesNotReplay(t *testing.T) {
	root := t.TempDir()
	legacy := NewSupervisorManagedEngine("user-1", root, nil)
	started := make(chan agentbotv1.RunRequest, 2)
	release := make(chan struct{})
	var calls atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input agentbotv1.RunRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		calls.Add(1)
		started <- input
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(agentbotv1.Event{Kind: "message", Text: "成员结果"})
		_ = json.NewEncoder(w).Encode(agentbotv1.Event{Kind: "completed"})
	})
	engine := newTestMemberEngine(legacy, handler, 7)
	defer engine.Close()
	request := managedEngineTestRequest()
	request.RuntimeID = "codex"
	request.ActionMode = "confirm_each"
	request.LarkCLI = []agentbotv1.LarkCLIConnection{{ID: "lark-1", Provider: "lark", AppID: "app", ExternalSubject: "subject", ExternalTenantID: "tenant", URL: "https://control.example/cli", Token: "lease", GrantedScopes: []string{"im:message"}}}
	addManagedStdioFixture(&request)
	request.Model.ContextWindowTokens = 1000000
	request.GitCredentials = []agentbotv1.GitCredential{{ScopeURL: "https://git.example/team/repo", Username: "octo", Token: "member-git-token", Identity: "credential-revision-7"}}
	workspace := filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID)
	first, err := engine.Start(t.Context(), request, workspace)
	if err != nil || first.State != managedrole.StateWorking {
		t.Fatalf("start %v %v", first, err)
	}
	select {
	case input := <-started:
		if len(input.MCPServers) != 1 || input.MCPServers[0].Type != "stdio" || input.MCPServers[0].CapabilityID != "asset" || input.MCPServers[0].CapabilityName != "tools" || input.MCPServers[0].ReleaseVersion != "1.0.0" || input.MCPServers[0].Env["TOKEN"] != "member-private" || len(input.LarkCLI) != 1 || input.LarkCLI[0].Token != request.LarkCLI[0].Token {
			t.Fatalf("CLI lease and stdio MCP were not passed to native session: %+v %+v", input.LarkCLI, input.MCPServers)
		}
		if input.MemberID != request.SessionID || input.ActionMode != "confirm_each" || input.RuntimeID != "codex" || input.Context != request.RolePrompt || input.Model.ContextWindowTokens != request.Model.ContextWindowTokens || len(input.GitCredentials) != 1 || input.GitCredentials[0] != request.GitCredentials[0] {
			t.Fatalf("binding not applied %#v", input)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not started")
	}
	second := request
	second.SessionID = "session-2"
	second.InvocationID = "invocation-2"
	second.RuntimeID = "claude"
	second.Model.Protocol = "anthropic-messages"
	other, err := engine.Start(t.Context(), second, workspace)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("independent member blocked by first")
	}
	if _, err = engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: "foreign", ConversationID: request.ConversationID, ExecutionID: first.ExecutionID}); err == nil {
		t.Fatal("cross-workspace lookup accepted")
	}
	close(release)
	for _, id := range []string{first.ExecutionID, other.ExecutionID} {
		testManagedPollUntil(t, 2*time.Second, 5*time.Millisecond, func() bool {
			result, err := engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: id})
			if err != nil {
				t.Fatal(err)
			}
			if result.State != managedrole.StateWorking {
				if result.State != managedrole.StateCompleted || result.Text != "成员结果" {
					t.Fatalf("result %#v", result)
				}
				return true
			}
			return false
		}, func() {
			t.Fatal("did not finish")
		})
	}
	restored := newTestMemberEngine(NewSupervisorManagedEngine("user-1", root, nil), handler, 8)
	defer restored.Close()
	result, err := restored.Start(t.Context(), request, workspace)
	if err != nil || result.State != managedrole.StateCompleted || calls.Load() != 2 {
		t.Fatal("replayed after restart")
	}
	raw, _ := os.ReadFile(restored.path(result.ExecutionID))
	if strings.Contains(string(raw), request.Model.APIKey) || strings.Contains(string(raw), request.RolePrompt) || strings.Contains(string(raw), request.GitCredentials[0].Token) || strings.Contains(string(raw), "member-private") {
		t.Fatal("runtime request persisted in member ledger")
	}
}
func TestMemberExecutionRejectsWorkspaceSymlinkAndRespectsPermission(t *testing.T) {
	root := t.TempDir()
	engine := newTestMemberEngine(NewSupervisorManagedEngine("user-1", root, nil), http.NotFoundHandler(), 7)
	defer engine.Close()
	request := managedEngineTestRequest()
	request.RuntimeID = "codex"
	request.ActionMode = "automatic"
	workspace := filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID)
	if err := os.MkdirAll(filepath.Dir(workspace), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), workspace); err != nil {
		t.Fatal(err)
	}
	if err := engine.prepareWorkspace(request, workspace); err == nil {
		t.Fatal("member symlink accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &memberEventSink{cancel: cancel, result: managedrole.Execution{ExecutionID: "execution"}}
	_ = consumeMemberJSON(w, []byte(`{"kind":"permission","permission":{"id":"request","title":"write file"}}`))
	if ctx.Err() != nil || w.result.State != managedrole.StateInputRequired {
		t.Fatal("permission auto-approved or lost")
	}
	_ = consumeMemberJSON(w, []byte(`{"kind":"message","text":"批准后继续"}`))
	_ = consumeMemberJSON(w, []byte(`{"kind":"completed"}`))
	if w.result.State != managedrole.StateCompleted || w.result.Text != "批准后继续" {
		t.Fatal("approved member did not resume")
	}
}

func TestMemberEventWriterRetriesProgressInOrderAndResumesAfterPermission(t *testing.T) {
	var calls, sequences []uint64
	w := &memberEventSink{

		result: managedrole.Execution{ExecutionID: "execution", State: managedrole.StateWorking},
		progress: func(event agentbotv1.Event) error {
			calls = append(calls, event.Sequence)
			if len(calls) == 1 {
				return errors.New("temporary progress failure")
			}
			sequences = append(sequences, event.Sequence)
			return nil
		},
	}
	_ = consumeMemberJSON(w, []byte(`{"sequence":1,"kind":"thought","text":"分析"}`))
	_ = consumeMemberJSON(w, []byte(`{"sequence":2,"kind":"message","text":"结果"}`))
	if err := w.flushProgress(); err != nil || len(sequences) != 2 || sequences[0] != 1 || sequences[1] != 2 {
		t.Fatalf("progress retry=%v sequences=%v calls=%v", err, sequences, calls)
	}
	_ = consumeMemberJSON(w, []byte(`{"sequence":3,"kind":"permission","permission":{"id":"request","title":"write"}}`))
	if len(sequences) != 3 || sequences[2] != 3 || w.result.State != managedrole.StateInputRequired {
		t.Fatalf("permission boundary state=%s sequences=%v", w.result.State, sequences)
	}
	_ = consumeMemberJSON(w, []byte(`{"sequence":4,"kind":"message","text":"批准后继续"}`))
	if len(sequences) != 4 || sequences[3] != 4 || w.result.State != managedrole.StateWorking {
		t.Fatalf("resume state=%s sequences=%v", w.result.State, sequences)
	}
}

func TestMemberResultDistinguishesDeadlineFromCancellation(t *testing.T) {
	deadline, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	timedOut := memberResultForContext(deadline, managedrole.Execution{ExecutionID: "execution", State: managedrole.StateFailed, ErrorCode: "cancelled"})
	if timedOut.ErrorCode != "member_execution_timeout" || timedOut.Text != "成员执行超时已停止。请查看已记录的运行进度。" {
		t.Fatalf("deadline result=%+v", timedOut)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	result := memberResultForContext(canceled, managedrole.Execution{ExecutionID: "execution", State: managedrole.StateWorking})
	if result.ErrorCode != "cancelled" {
		t.Fatalf("cancel result=%+v", result)
	}
	completed := memberResultForContext(canceled, managedrole.Execution{ExecutionID: "execution", State: managedrole.StateCompleted, Text: "已完成"})
	if completed.State != managedrole.StateCompleted {
		t.Fatalf("completed result changed=%+v", completed)
	}
}

func TestMemberWriterProjectsProgressBeforeReconciledRoleResult(t *testing.T) {
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	store, err := agentconversation.Open(filepath.Join(root, "conversations"), "user-1")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server, err := agentconversation.NewServer(t.Context(), store, 7, unusedConversationExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	request := managedEngineTestRequest()
	request.RuntimeID, request.ActionMode = "codex", "automatic"
	addManagedStdioFixture(&request)
	now := time.Now().UTC()
	conversation := conversationv1.Conversation{ID: request.ConversationID, UserID: "user-1", WorkspaceID: request.WorkspaceID, Type: "agent_session", Title: "成员进度", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err = store.Prepare(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	marshal := func(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }
	event := func(id string) json.RawMessage {
		return marshal(map[string]any{"id": id, "conversationId": request.ConversationID, "actorUserId": "user-1"})
	}
	recommendation := map[string]any{"id": "recommendation", "workspaceId": request.WorkspaceID, "conversationId": request.ConversationID, "userId": "user-1", "status": "pending", "revision": 1, "_idempotencyKey": "recommendation-key"}
	if _, err = store.Collaboration(t.Context(), request.WorkspaceID, request.ConversationID, "members.recommend", conversationv1.Collaboration{Key: "recommendation-key", Value: marshal(recommendation), Event: event("recommended")}); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": request.SessionID, "workspaceId": request.WorkspaceID, "conversationId": request.ConversationID, "userId": "user-1", "recommendationId": "recommendation", "status": "ready", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent-a", "releaseVersion": "1.2.3", "displayName": "审查员"}, "executionBinding": map[string]string{"runtimeId": "codex"}}
	if _, err = store.Collaboration(t.Context(), request.WorkspaceID, request.ConversationID, "members.decide", conversationv1.Collaboration{ID: "recommendation", Revision: 1, Status: "confirmed", Session: marshal(member), Event: event("confirmed")}); err != nil {
		t.Fatal(err)
	}
	dispatch := conversationv1.DirectDispatch{SessionID: request.SessionID, AgentAssetID: "agent-a", ReleaseVersion: "1.2.3", DisplayName: "审查员", Instruction: request.Instruction, MessageID: "member-message", TurnID: request.TurnID, RequestSHA256: strings.Repeat("a", 64)}
	if _, err = store.DirectDispatch(t.Context(), request.WorkspaceID, request.ConversationID, "dispatch-key", dispatch); err != nil {
		t.Fatal(err)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input agentbotv1.RunRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.MCPServers) != 1 || input.MCPServers[0].CapabilityID != "asset" {
			t.Errorf("member MCP identity missing: %+v %v", input.MCPServers, err)
			return
		}
		identity := &agentbotv1.MCPToolIdentity{ID: "asset", Name: "untrusted-name", ReleaseVersion: "1.0.0", Server: "tools", Tool: "lookup"}
		encoder := json.NewEncoder(w)
		for _, value := range []agentbotv1.Event{{Sequence: 1, Kind: "session", NativeSessionID: "native-session"}, {Sequence: 2, Kind: "thought", Text: "正在检查"}, {Sequence: 3, Kind: "tool", ToolID: "lookup-one", Status: "in_progress", MCP: identity}, {Sequence: 4, Kind: "tool", ToolID: "lookup-one", Status: "completed", MCP: identity}, {Sequence: 5, Kind: "message", Text: "检查完成"}, {Sequence: 6, Kind: "completed"}} {
			_ = encoder.Encode(value)
		}
	})
	engine := newTestMemberEngine(NewSupervisorManagedEngine("user-1", root, nil), handler, 7)
	engine.progress = store
	defer engine.Close()
	started, err := engine.Start(t.Context(), request, filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	member["status"], member["revision"], member["executionId"] = "working", 2, started.ExecutionID
	member["lastInvocationId"], member["_invocationTurnId"] = request.InvocationID, request.TurnID
	if _, err = store.Collaboration(t.Context(), request.WorkspaceID, request.ConversationID, "members.update", conversationv1.Collaboration{ID: request.SessionID, Revision: 1, Value: marshal(member), Event: event("working")}); err != nil {
		t.Fatal(err)
	}
	server.RunMemberReconciler(engine)
	var lastDetail conversationv1.Detail
	testManagedPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		detail, detailErr := store.Detail(t.Context(), request.WorkspaceID, request.ConversationID)
		if detailErr != nil {
			t.Fatal(detailErr)
		}
		lastDetail = detail
		if len(detail.Turns) == 1 && detail.Turns[0].Status == "succeeded" {
			if len(detail.Messages) != 2 || detail.Messages[1].Sender == nil || detail.Messages[1].Sender.SessionID != request.SessionID || detail.Messages[1].Text != "检查完成" || len(detail.Messages[1].Content) != 1 || detail.Messages[1].Content[0].Text != "检查完成" {
				t.Fatalf("reconciled detail=%+v", detail)
			}
			assertPersistedMemberMCPProgress(t, detail.Events)
			return true
		}
		return false
	}, func() {
		t.Fatalf("member result not reconciled: %+v", lastDetail)
	})
}

func TestMemberEngineUsesPersistentNativeSessionsAndRoleInstructions(t *testing.T) {
	root := t.TempDir()
	script := writeNativeConversationFixture(t, root)
	sessions, err := agentsession.New(agentsession.Config{NativeFactory: acpbot.New, Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}, "claude": {"python3", script}, "pi": {"python3", script}, "deepseek": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	engine := NewMemberExecutionEngine(NewSupervisorManagedEngine("user-1", root, nil), sessions, 7)
	defer engine.Close()
	request := managedEngineTestRequest()
	request.RuntimeID = "codex"
	request.ActionMode = "automatic"
	request.Model.ContextWindowTokens, request.Model.MaxOutputTokens = 8192, 1024
	workspace := filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID)
	run := func(t *testing.T, request managedrole.StartRequest) string {
		result, err := engine.Start(t.Context(), request, workspace)
		if err != nil {
			t.Fatal(err)
		}
		testManagedPollUntil(t, 4*time.Second, 5*time.Millisecond, func() bool {
			if result.State != managedrole.StateWorking {
				return true
			}
			result, err = engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: result.ExecutionID})
			if err != nil {
				t.Fatal(err)
			}
			return result.State != managedrole.StateWorking
		}, func() {
			t.Fatal("native member timed out")
		})
		if result.State != managedrole.StateCompleted {
			t.Fatalf("native member result %#v", result)
		}
		return result.Text
	}
	if got := run(t, request); got != "session-1:1" {
		t.Fatalf("first: %s", got)
	}
	request.InvocationID = "invocation-2"
	request.Model.BaseURL = "https://rotated.example/v1"
	request.Model.APIKey = "rotated-secret"
	if got := run(t, request); got != "session-1:2" {
		t.Fatalf("continuation: %s", got)
	}
	request.InvocationID = "invocation-3"
	request.SessionID = "session-2"
	request.RuntimeID = "claude"
	request.Model.Protocol = "anthropic-messages"
	if got := run(t, request); got != "session-2:1" {
		t.Fatalf("second member: %s", got)
	}

	t.Run("mixed runtime members", func(t *testing.T) {
		for index, runtimeID := range []string{"pi", "deepseek"} {
			t.Run(runtimeID, func(t *testing.T) {
				t.Parallel()
				child := request
				child.InvocationID = fmt.Sprintf("invocation-%d", index+4)
				child.SessionID = fmt.Sprintf("session-%d", index+3)
				child.RuntimeID, child.Model.Protocol = runtimeID, "openai-chat-completions"
				if got := run(t, child); got != child.SessionID+":1" {
					t.Fatalf("mixed member: %s", got)
				}
			})
		}
	})
	raw, err := os.ReadFile(filepath.Join(workspace, "role-prompts"))
	if err != nil || strings.Count(string(raw), request.RolePrompt) != 5 {
		t.Fatal("Hub role instructions did not reach native runtime")
	}
	created, _ := os.ReadFile(filepath.Join(workspace, "native-created"))
	if strings.Count(string(created), "\n") != 4 {
		t.Fatal("native session recreated after grant rotation")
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
