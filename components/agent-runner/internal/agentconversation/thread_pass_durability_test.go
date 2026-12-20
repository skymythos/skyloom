package agentconversation

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"
	"google.golang.org/grpc/metadata"
)

func TestThreadPassStateJournalRebuildPreservesCheckpoint(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	store := openJournalStore(t, root)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "journal-pass"))
	input := threadAcceptance(t, store, thread, "journal-pass")
	input.ThreadSourceTurnID = source.ID
	accepted, _, err := store.Accept(t.Context(), input, "journal-pass-1")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	passData := encode(map[string]any{
		"pass":            1,
		"maxPasses":       3,
		"nativeSessionId": "native-thread-1",
		"taskStatus":      "continue",
		"stopReason":      "end_turn",
	})
	for i, ev := range []native.Event{
		{Sequence: 1, Kind: "session", NativeSessionID: "native-thread-1", Status: "running"},
		{Sequence: 2, Kind: "message", Text: "## Summary\npartial\n## Task status\ncontinue"},
		{Sequence: 3, Kind: "native_pass", Status: "returned", Data: passData},
	} {
		_ = i
		if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	rebuilt := openJournalStore(t, root)
	defer func() { _ = rebuilt.Close() }()

	if err = rebuilt.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	state, err := rebuilt.ThreadPassState(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.CompletedPasses != 1 || state.CurrentPass != 2 || state.MaxPasses != 3 ||
		state.NativeSessionID != "native-thread-1" || state.LastTaskStatus != "continue" || !state.ResumePending {
		t.Fatalf("unexpected rebuilt thread pass state: %+v", state)
	}
	claims, err := rebuilt.ClaimThreadPassResumes(t.Context(), time.Now().UTC())
	if err != nil || len(claims) != 1 || claims[0].State.TurnID != accepted.Turn.ID || claims[0].State.Fence == 0 {
		t.Fatalf("unexpected claims after journal rebuild: %+v err=%v", claims, err)
	}
}

func startResumableThreadPassFixture(t *testing.T, root string, mode string, marker string) (*Store, *Server, string, native.MCPServer, func()) {
	t.Helper()
	script := filepath.Join(root, "thread_agent_"+mode+".py")
	logPath := filepath.Join(root, "thread_acp_"+mode+".jsonl")
	source := `import json, os, sys, time
mode='agent'
collaboration='default'
prompt_count=0
def options():
 return [
  {'id':'mode','category':'mode','type':'select','currentValue':mode,'options':[{'value':'agent','name':'Agent'},{'value':'read-only','name':'Read-only'},{'value':'agent-full-access','name':'Full Access'},{'value':'default','name':'Default'},{'value':'plan','name':'Plan'},{'value':'bypassPermissions','name':'Bypass'}]},
  {'id':'collaboration_mode','category':'collaboration_mode','type':'select','currentValue':collaboration,'options':[{'value':'default','name':'Default'},{'value':'plan','name':'Plan'}]}
 ]
def modes():
 return {'currentModeId':'default','availableModes':[{'id':'default','name':'Default'},{'id':'plan','name':'Plan'}]}
for line in sys.stdin:
 x=json.loads(line); method=x.get('method'); rid=x.get('id'); p=x.get('params',{})
 if method=='initialize': result={'protocolVersion':1,'agentCapabilities':{'loadSession':True},'authMethods':[]}
 elif method=='authenticate': result={}
 elif method in ('session/new','session/load'):
  with open(` + string(encode(logPath)) + `,'a',encoding='utf-8') as f: f.write(json.dumps({'method':method,'sessionId':p.get('sessionId','')},ensure_ascii=False)+'\n')
  result={'configOptions':options(),'modes':modes()}
  if method=='session/new': result['sessionId']='native-thread-restart-1'
 elif method=='session/set_config_option':
  if p.get('configId')=='collaboration_mode': collaboration=p.get('value')
  else: mode=p.get('value')
  result={'configOptions':options(),'modes':modes()}
 elif method=='session/set_mode': result={'modes':modes()}
 elif method=='session/prompt':
  prompt_count += 1
  text=p['prompt'][0]['text']
  with open(` + string(encode(logPath)) + `,'a',encoding='utf-8') as f: f.write(json.dumps({'method':'session/prompt','text':text},ensure_ascii=False)+'\n')
  mode_flag = ` + string(encode(mode)) + `
  if mode_flag == 'first' and prompt_count == 1:
   out = "## Summary\npass 1 incomplete\n## Details\nstep 1\n## Task status\ncontinue"
   print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-thread-restart-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':out}}}}),flush=True)
   result={'stopReason':'end_turn'}
  elif mode_flag == 'first' and prompt_count >= 2:
   open(` + string(encode(marker)) + `,'w').write('entered-pass-2')
   time.sleep(30)
   result={'stopReason':'cancelled'}
  else:
   out = "## Summary\nfinal verified\n## Details\npass 2 done\n## Task status\ncomplete"
   print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-thread-restart-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':out}}}}),flush=True)
   result={'stopReason':'end_turn'}
 else: result={}
 print(json.dumps({'jsonrpc':'2.0','id':rid,'result':result}),flush=True)
`
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	var allowed atomic.Bool
	allowed.Store(true)
	auth := sessionToolAuthorization(t, &allowed)
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	memBackend, err := recordstest.New(recordstest.Config{Root: filepath.Join(root, "mem-"+mode)})
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(memBackend)
	store.SetThreadWorkspace(&threadWorkspaceStub{})
	manager, err := agentsession.New(agentsession.Config{
		Root:               root,
		OwnerID:            "owner",
		Generation:         7,
		NativeEventHistory: store.NativeTurnEvents,
		NativeFactory:      acpbot.New,
		Commands:           map[string][]string{"pi": {"python3", script}, "codex": {"python3", script}},
	})
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	server, err := NewServer(t.Context(), store, 7, sessionNativeExecutor{manager})
	if err != nil {
		_ = manager.Close()
		_ = store.Close()
		t.Fatal(err)
	}
	cleanup := func() {
		server.Close()
		_ = manager.Close()
		_ = store.Close()
	}
	return store, server, logPath, auth, cleanup
}

func TestThreadPassSurvivesServerRestartAndResumesPass2(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	marker := filepath.Join(root, "entered-pass2")
	store1, server1, _, auth1, cleanup1 := startResumableThreadPassFixture(t, root, "first", marker)
	closed1 := false
	t.Cleanup(func() {
		if !closed1 {
			cleanup1()
		}
	})
	project, parent, _ := threadFixture(t, store1)
	source := parentThreadSource(t, store1, parent)
	thread := createThreadFixture(t, store1, threadCreateRequest(project, parent, "durable-pass"))
	input := managedThreadAcceptance(t, store1, thread, "durable-pass")
	input.ThreadSourceTurnID = source.ID
	request := native.RunRequest{
		WorkspaceID:       thread.WorkspaceID,
		ConversationID:    thread.ID,
		TurnID:            input.Turn.ID,
		RuntimeID:         input.Conversation.RuntimeID,
		RuntimeGeneration: 7,
		Prompt:            "实现并自检通过",
		ActionMode:        "automatic",
		Model:             native.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"},
		SessionTools:      &native.SessionTools{Version: native.SessionToolsProjectVersion, Tools: []string{native.SessionToolSkillRead}, Authorization: auth1},
	}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	resp, err := server1.Call(ctx, &api.Request{
		Operation:      "accept",
		WorkspaceID:    thread.WorkspaceID,
		IdempotencyKey: "durable-pass-accept",
		Accept:         &input,
		Native:         &request,
	})
	if err != nil || resp.Error != "" {
		t.Fatalf("accept failed: resp=%+v err=%v", resp, err)
	}

	testConvPollUntil(t, 8*time.Second, 20*time.Millisecond, func() bool {
		_, statErr := os.Stat(marker)
		return statErr == nil
	}, func() {})
	if _, statErr := os.Stat(marker); statErr != nil {
		d, dErr := store1.Detail(t.Context(), thread.WorkspaceID, thread.ID)
		t.Fatalf("pass 2 never started before simulated restart: detail=%+v err=%v", d.Turns, dErr)
	}

	// 模拟 Pass 2 运行中途 Runner/Sandbox 重启。
	cleanup1()
	closed1 = true

	store2, server2, log2, auth2, cleanup2 := startResumableThreadPassFixture(t, root, "resume", marker)
	defer cleanup2()

	// 验证重启恢复后原 Turn 仍保持 running 且带有 ResumePending=true。
	stateResp, err := server2.Call(ctx, &api.Request{
		Operation:      api.OperationThreadPassStateGet,
		WorkspaceID:    thread.WorkspaceID,
		ConversationID: thread.ID,
		TurnID:         input.Turn.ID,
	})
	if err != nil || stateResp.Error != "" {
		t.Fatalf("get state failed: %+v %v", stateResp, err)
	}
	var recoveredState api.ThreadPassState
	if json.Unmarshal(stateResp.Data, &recoveredState) != nil || !recoveredState.ResumePending || recoveredState.CompletedPasses != 1 || recoveredState.CurrentPass != 2 {
		t.Fatalf("unexpected recovered state: %+v", recoveredState)
	}

	claimResp, err := server2.Call(ctx, &api.Request{Operation: api.OperationThreadPassResumeClaim})
	if err != nil || claimResp.Error != "" {
		t.Fatalf("claim resume failed: %+v %v", claimResp, err)
	}
	var claims []api.ThreadPassResumeClaim
	if json.Unmarshal(claimResp.Data, &claims) != nil || len(claims) != 1 || claims[0].State.TurnID != input.Turn.ID {
		t.Fatalf("unexpected resume claims: %s", claimResp.Data)
	}

	resumeReq := request
	resumeReq.SessionTools = &native.SessionTools{Version: native.SessionToolsProjectVersion, Tools: []string{native.SessionToolSkillRead}, Authorization: auth2}
	acceptReq := input
	acceptReq.Conversation = claims[0].Conversation
	acceptReq.Turn = claims[0].Turn
	acceptReq.Message = claims[0].Message

	startResp, err := server2.Call(ctx, &api.Request{
		Operation:      api.OperationThreadPassResumeStart,
		WorkspaceID:    thread.WorkspaceID,
		ConversationID: thread.ID,
		TurnID:         input.Turn.ID,
		Accept:         &acceptReq,
		Native:         &resumeReq,
		Value:          encode(api.ThreadPassResumeStart{Fence: claims[0].State.Fence}),
	})
	if err != nil || startResp.Error != "" {
		t.Fatalf("start resume failed: %+v %v", startResp, err)
	}

	waitProjectTurn(t, store2, thread.ID, input.Turn.ID, "succeeded")
	detail, err := store2.Detail(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Messages) != 2 || !strings.Contains(detail.Messages[1].Text, "final verified") {
		t.Fatalf("unexpected final delivery after resume: %+v", detail.Messages)
	}

	rawLog, err := os.ReadFile(log2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawLog), `"method": "session/load"`) || !strings.Contains(string(rawLog), "git status") {
		t.Fatalf("resumed server did not reload ACP session with read-only recovery guidance:\n%s", rawLog)
	}
}

func TestThreadPassFailClosedWhenPass1UnfinishedOrCanceledOrForged(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "fail-closed"))
	input := threadAcceptance(t, store, thread, "fail-closed")
	input.ThreadSourceTurnID = source.ID
	accepted, _, err := store.Accept(t.Context(), input, "fail-closed-1")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	// Pass 1 仅写了 session、未完成 Pass 1：Recover 必须按 agent_server_interrupted 收口。
	if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID, native.Event{
		Sequence: 1, Kind: "session", NativeSessionID: "native-partial", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	if err = store.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	detail, err := store.Detail(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Status != "failed" || detail.Turns[0].FailureCode != "agent_server_interrupted" {
		t.Fatalf("unfinished pass 1 did not fail closed: %+v err=%v", detail.Turns, err)
	}

	// 验证普通 accept 禁止携带伪造的 ThreadPassResume。
	server, err := NewServer(t.Context(), store, 7, &blockingExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	forgedReq := native.RunRequest{
		WorkspaceID:       thread.WorkspaceID,
		ConversationID:    thread.ID,
		TurnID:            "turn-forged",
		RuntimeID:         "codex",
		RuntimeGeneration: 7,
		ThreadPassResume:  &native.ThreadPassResume{StartPass: 2, MaxPasses: 3, NativeSessionID: "x"},
	}
	forgedAccept := threadAcceptance(t, store, thread, "forged")
	forgedAccept.Turn.ID = "turn-forged"
	forgedAccept.Message.ID = "msg-forged"
	forgedAccept.Message.TurnID = "turn-forged"
	forgedAccept.Turn.MessageID = "msg-forged"
	resp, err := server.Call(ctx, &api.Request{
		Operation:      "accept",
		WorkspaceID:    thread.WorkspaceID,
		IdempotencyKey: "forged-key",
		Accept:         &forgedAccept,
		Native:         &forgedReq,
	})
	if err != nil || resp.Error != ErrInvalid.Error() {
		t.Fatalf("expected ErrInvalid on forged ThreadPassResume accept, got resp=%+v err=%v", resp, err)
	}

	// 验证取消操作清理 resume_pending。
	t2Accept := threadAcceptance(t, store, thread, "cancel-pass")
	t2Accept.Turn.ID = "turn-cancel-pass"
	t2Accept.Message.ID = "msg-cancel-pass"
	t2Accept.Message.TurnID = "turn-cancel-pass"
	t2Accept.Turn.MessageID = "msg-cancel-pass"
	t2Accept.Turn.RequestSHA256 = digest("cancel-pass")
	if _, _, err = store.Accept(t.Context(), t2Accept, "cancel-pass-key"); err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, t2Accept.Turn.ID); err != nil {
		t.Fatal(err)
	}
	passData := encode(map[string]any{"pass": 1, "maxPasses": 3, "nativeSessionId": "native-c", "taskStatus": "continue"})
	if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, t2Accept.Turn.ID, native.Event{
		Sequence: 1, Kind: "native_pass", Status: "returned", Data: passData,
	}); err != nil {
		t.Fatal(err)
	}
	d2, err := store.Detail(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	var rev uint64
	for _, tr := range d2.Turns {
		if tr.ID == t2Accept.Turn.ID {
			rev = tr.Revision
		}
	}
	if _, _, err = store.Cancel(t.Context(), thread.WorkspaceID, thread.ID, t2Accept.Turn.ID, rev); err != nil {
		t.Fatal(err)
	}
	if resumed, err := store.markThreadPassResumePending(t.Context(), thread.WorkspaceID, thread.ID, t2Accept.Turn.ID); err != nil || resumed {
		t.Fatalf("canceled turn was marked resumable: resumed=%t err=%v", resumed, err)
	}

	// 验证超过 maxThreadPassResumes(3) 不再恢复。
	if _, err = store.db.ExecContext(t.Context(), `UPDATE turns SET status='running' WHERE id=?`, t2Accept.Turn.ID); err != nil {
		t.Fatal(err)
	}
	exhausted := api.ThreadPassState{
		TurnID: t2Accept.Turn.ID, ConversationID: thread.ID, WorkspaceID: thread.WorkspaceID,
		CurrentPass: 2, CompletedPasses: 1, MaxPasses: 3, NativeSessionID: "native-c",
		LastTaskStatus: "continue", ResumeCount: maxThreadPassResumes, UpdatedAt: time.Now().UTC(),
	}
	if _, err = store.db.ExecContext(t.Context(), `UPDATE thread_pass_states SET document=? WHERE turn=?`, encode(exhausted), t2Accept.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if resumed, err := store.markThreadPassResumePending(t.Context(), thread.WorkspaceID, thread.ID, t2Accept.Turn.ID); err != nil || resumed {
		t.Fatalf("exhausted resume budget was allowed: resumed=%t err=%v", resumed, err)
	}
	_ = errors.New("")
}
