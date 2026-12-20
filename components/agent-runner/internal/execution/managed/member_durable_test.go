package managed

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	conversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func seedMemberConversation(t *testing.T, root, runtimeID string) (*agentconversation.Store, managedrole.StartRequest, string) {
	t.Helper()
	store, err := agentconversation.Open(filepath.Join(root, "conversations"), "user-1")
	if err != nil {
		t.Fatal(err)
	}
	request := managedEngineTestRequest()
	request.RuntimeID, request.ActionMode = runtimeID, "automatic"
	request.Model.ContextWindowTokens, request.Model.MaxOutputTokens = 128000, 4096
	if runtimeID == "deepseek" {
		request.Model.Protocol = string(runnerv1.ModelProtocolOpenAIChatCompletions)
	}
	addManagedStdioFixture(&request)
	now := time.Now().UTC()
	conv := conversationv1.Conversation{
		ID: request.ConversationID, UserID: "user-1", WorkspaceID: request.WorkspaceID,
		Type: "agent_session", Title: "持久成员协作", RuntimeID: runtimeID,
		AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7,
		ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now,
	}
	if _, err = store.Prepare(t.Context(), conv); err != nil {
		t.Fatal(err)
	}
	marshal := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	event := func(id string) json.RawMessage {
		return marshal(map[string]any{"id": id, "conversationId": request.ConversationID, "actorUserId": "user-1"})
	}
	rec := map[string]any{"id": "rec-1", "workspaceId": request.WorkspaceID, "conversationId": request.ConversationID, "userId": "user-1", "status": "pending", "revision": 1, "_idempotencyKey": "rec-key"}
	if _, err = store.Collaboration(t.Context(), request.WorkspaceID, request.ConversationID, "members.recommend", conversationv1.Collaboration{Key: "rec-key", Value: marshal(rec), Event: event("e-rec")}); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{
		"id": request.SessionID, "workspaceId": request.WorkspaceID, "conversationId": request.ConversationID,
		"userId": "user-1", "recommendationId": "rec-1", "status": "ready", "revision": 1,
		"agent":            map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent-a", "releaseVersion": "1.2.3", "displayName": "持久审查员"},
		"executionBinding": map[string]string{"runtimeId": runtimeID},
	}
	if _, err = store.Collaboration(t.Context(), request.WorkspaceID, request.ConversationID, "members.decide", conversationv1.Collaboration{ID: "rec-1", Revision: 1, Status: "confirmed", Session: marshal(member), Event: event("e-dec")}); err != nil {
		t.Fatal(err)
	}
	dispatch := conversationv1.DirectDispatch{
		SessionID: request.SessionID, AgentAssetID: "agent-a", ReleaseVersion: "1.2.3", DisplayName: "持久审查员",
		Instruction: request.Instruction, MessageID: "msg-1", TurnID: request.TurnID, RequestSHA256: strings.Repeat("a", 64),
	}
	if _, err = store.DirectDispatch(t.Context(), request.WorkspaceID, request.ConversationID, "disp-key", dispatch); err != nil {
		t.Fatal(err)
	}
	id := managedExecutionID(request.InvocationID)
	member["status"], member["revision"], member["executionId"] = "working", 2, id
	member["lastInvocationId"], member["_invocationTurnId"] = request.InvocationID, request.TurnID
	if _, err = store.Collaboration(t.Context(), request.WorkspaceID, request.ConversationID, "members.update", conversationv1.Collaboration{ID: request.SessionID, Revision: 1, Value: marshal(member), Event: event("e-work")}); err != nil {
		t.Fatal(err)
	}
	return store, request, id
}

func TestMemberDurableSQLiteLedgerZeroSecretsAndLegacyFallback(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, request, execID := seedMemberConversation(t, root, "codex")
	defer func() { _ = store.Close() }()
	request.GitCredentials = []agentbotv1.GitCredential{{ScopeURL: "https://git.example/repo", Username: "u", Token: "secret-git-token-xyz", Identity: "rev-1"}}

	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		enc := json.NewEncoder(w)
		_ = enc.Encode(agentbotv1.Event{Kind: "session", NativeSessionID: "native-mem-1"})
		_ = enc.Encode(agentbotv1.Event{Kind: "message", Text: "SQLite 持久化完成"})
		_ = enc.Encode(agentbotv1.Event{Kind: "completed"})
	})
	engine := newTestMemberEngine(NewSupervisorManagedEngine("user-1", root, nil), handler, 7)
	engine.ConfigureConversations(store)
	defer engine.Close()

	workspace := filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID)
	if _, err = engine.Start(t.Context(), request, workspace); err != nil {
		t.Fatal(err)
	}
	testManagedPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		res, getErr := engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: execID})
		if getErr != nil {
			t.Fatal(getErr)
		}
		return res.State == managedrole.StateCompleted
	}, func() {
		t.Fatal("timed out waiting for SQLite completion")
	})
	inv, found, err := store.MemberInvocationByExecution(t.Context(), request.WorkspaceID, request.ConversationID, execID)
	if err != nil || !found || inv.NativeSessionID != "native-mem-1" || inv.State != "completed" {
		t.Fatalf("unexpected invocation record: found=%v err=%v rec=%+v", found, err, inv)
	}
	raw, _ := json.Marshal(inv)
	for _, secret := range []string{request.Model.APIKey, "secret-git-token-xyz", request.RolePrompt, "member-private"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("secret or prompt leaked into member_invocations: %s", secret)
		}
	}
	if _, statErr := os.Stat(engine.path(execID)); !os.IsNotExist(statErr) {
		t.Fatalf("SQLite-backed execution should not write plaintext legacy JSON: %v", statErr)
	}

	// Read-only fallback for pre-upgrade legacy .json records
	legacyID := "task-legacy-only"
	if err = engine.write(memberExecutionRecord{
		WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, SessionID: request.SessionID,
		Result: managedrole.Execution{ExecutionID: legacyID, State: managedrole.StateCompleted, Text: "legacy-ok"},
	}); err != nil {
		t.Fatal(err)
	}
	legacyRes, err := engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: legacyID})
	if err != nil || legacyRes.State != managedrole.StateCompleted || legacyRes.Text != "legacy-ok" {
		t.Fatalf("legacy fallback failed: %+v err=%v", legacyRes, err)
	}
}

type channelNativeSession struct {
	mu      sync.Mutex
	started chan string
	gates   map[string]chan agentbotv1.Event
}

func (c *channelNativeSession) Run(ctx context.Context, _ string, _ uint64, input agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
	c.mu.Lock()
	ch := c.gates[input.MemberID]
	c.mu.Unlock()
	c.started <- input.MemberID
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-ch:
			if !ok {
				return nil
			}
			if err := emit(ev); err != nil {
				return err
			}
			if ev.Kind == "completed" {
				return nil
			}
		}
	}
}

func TestMemberDurableInputRequiredReleasesIdleLockAndAllowsSiblings(t *testing.T) {
	root := t.TempDir()
	driver := &channelNativeSession{
		started: make(chan string, 4),
		gates:   map[string]chan agentbotv1.Event{"session-1": make(chan agentbotv1.Event, 4), "session-2": make(chan agentbotv1.Event, 4)},
	}
	engine := NewMemberExecutionEngine(NewSupervisorManagedEngine("user-1", root, nil), driver, 7)
	defer engine.Close()

	req1 := managedEngineTestRequest()
	req1.RuntimeID, req1.ActionMode = "codex", "confirm_each"
	workspace := filepath.Join(root, "sessions", req1.WorkspaceID, req1.ConversationID)
	exec1, err := engine.Start(t.Context(), req1, workspace)
	if err != nil {
		t.Fatal(err)
	}
	<-driver.started
	if !engine.Active() {
		t.Fatal("expected Active() true while member working")
	}
	driver.gates["session-1"] <- agentbotv1.Event{Kind: "session", NativeSessionID: "ns-1"}
	driver.gates["session-1"] <- agentbotv1.Event{Kind: "permission", Permission: &agentbotv1.Permission{ID: "p-1", Title: "edit"}}
	testManagedPollUntil(t, 2*time.Second, 5*time.Millisecond, func() bool {
		res, _ := engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: req1.WorkspaceID, ConversationID: req1.ConversationID, ExecutionID: exec1.ExecutionID})
		return res.State == managedrole.StateInputRequired
	}, func() {
		t.Fatal("timed out waiting for StateInputRequired")
	})
	if engine.Active() {
		t.Fatal("Active() must be false while member waits on permission/question")
	}

	// Sibling member starts freely without waiting on session-1 approval
	req2 := req1
	req2.InvocationID, req2.SessionID = "invocation-2", "session-2"
	if _, err = engine.Start(t.Context(), req2, workspace); err != nil {
		t.Fatal(err)
	}
	if got := <-driver.started; got != "session-2" {
		t.Fatalf("expected sibling session-2 to start immediately, got %q", got)
	}
	if !engine.Active() {
		t.Fatal("expected Active() true once sibling is working")
	}
	driver.gates["session-1"] <- agentbotv1.Event{Kind: "message", Text: "m1-ok"}
	driver.gates["session-1"] <- agentbotv1.Event{Kind: "completed"}
	driver.gates["session-2"] <- agentbotv1.Event{Kind: "message", Text: "m2-ok"}
	driver.gates["session-2"] <- agentbotv1.Event{Kind: "completed"}

	for _, id := range []string{exec1.ExecutionID, managedExecutionID(req2.InvocationID)} {
		testManagedPollUntil(t, 3*time.Second, 5*time.Millisecond, func() bool {
			res, err := engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: req1.WorkspaceID, ConversationID: req1.ConversationID, ExecutionID: id})
			return err == nil && res.State == managedrole.StateCompleted
		}, func() {
			t.Fatalf("timed out waiting for member %s completion", id)
		})
	}
	if engine.Active() {
		t.Fatal("expected Active() false after all members finish")
	}
}

func TestMemberDurableRestartsAcrossCodexAndDeepSeekViaResume(t *testing.T) {
	for _, runtimeID := range []string{"codex", "deepseek"} {
		t.Run(runtimeID, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			store1, request, execID := seedMemberConversation(t, root, runtimeID)
			script := writeDurableMemberResumeScript(t, root, runtimeID)
			sessions1, err := agentsession.New(agentsession.Config{
				NativeFactory: acpbot.New, Root: root, OwnerID: "user-1", Generation: 7,
				Commands: map[string][]string{"codex": {"python3", script}, "deepseek": {"python3", script}},
			})
			if err != nil {
				t.Fatal(err)
			}
			engine1 := NewMemberExecutionEngine(NewSupervisorManagedEngine("user-1", root, nil), sessions1, 7)
			engine1.ConfigureConversations(store1)
			workspace := filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID)

			if _, err = engine1.Start(t.Context(), request, workspace); err != nil {
				t.Fatal(err)
			}
			testManagedPollUntil(t, 10*time.Second, 15*time.Millisecond, func() bool {
				inv, found, _ := store1.MemberInvocationByExecution(t.Context(), request.WorkspaceID, request.ConversationID, execID)
				traceRaw, _ := os.ReadFile(filepath.Join(root, "trace.log"))
				return found && inv.NativeSessionID != "" && strings.Contains(string(traceRaw), "session/prompt ")
			}, func() {
				traceRaw, _ := os.ReadFile(filepath.Join(root, "trace.log"))
				t.Fatalf("native session id or in-flight prompt not observed before simulated restart:\n%s", string(traceRaw))
			})
			// Simulate graceful container stop / rolling upgrade interruption
			engine1.Close()
			_ = sessions1.Close()
			_ = store1.Close()

			// Stage 2: Runner restarts
			store2, err := agentconversation.Open(filepath.Join(root, "conversations"), "user-1")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store2.Close() }()
			sessions2, err := agentsession.New(agentsession.Config{
				NativeFactory: acpbot.New, Root: root, OwnerID: "user-1", Generation: 7,
				Commands: map[string][]string{"codex": {"python3", script}, "deepseek": {"python3", script}},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sessions2.Close() }()
			server2, err := agentconversation.NewServer(t.Context(), store2, 7, unusedConversationExecutor{})
			if err != nil {
				t.Fatal(err)
			}
			defer server2.Close()
			engine2 := NewMemberExecutionEngine(NewSupervisorManagedEngine("user-1", root, nil), sessions2, 7)
			engine2.ConfigureConversations(store2)
			defer engine2.Close()
			server2.RunMemberReconciler(engine2)

			detail, err := store2.Detail(t.Context(), request.WorkspaceID, request.ConversationID)
			if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Status != "running" {
				t.Fatalf("Recover must preserve running direct member turn, detail=%+v err=%v", detail, err)
			}
			res, err := engine2.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: execID})
			if err != nil || res.State != managedrole.StateWorking {
				t.Fatalf("Get after restart must remain working, res=%+v err=%v", res, err)
			}
			claims, err := store2.ClaimMemberInvocationResumes(t.Context(), time.Now().UTC())
			if err != nil || len(claims) != 1 || claims[0].InvocationID != request.InvocationID || claims[0].MemberID != request.SessionID {
				t.Fatalf("unexpected resume claims=%+v err=%v", claims, err)
			}
			request.Model.APIKey = "rotated-secret-key"
			if _, err = engine2.Start(t.Context(), request, workspace); err != nil {
				t.Fatal(err)
			}
			testManagedPollUntil(t, 15*time.Second, 15*time.Millisecond, func() bool {
				cur, _ := store2.Detail(t.Context(), request.WorkspaceID, request.ConversationID)
				if len(cur.Turns) == 1 && cur.Turns[0].Status == "succeeded" {
					if len(cur.Messages) < 2 || !strings.Contains(cur.Messages[1].Text, "resumed-member-done") {
						t.Fatalf("reconciled reply mismatch: %+v", cur.Messages)
					}
					traceRaw, _ := os.ReadFile(filepath.Join(root, "trace.log"))
					expectedMethod := "session/load"
					if runtimeID == "deepseek" {
						expectedMethod = "session/resume"
					}
					if !strings.Contains(string(traceRaw), expectedMethod) || !strings.Contains(string(traceRaw), "git status") {
						t.Fatalf("expected %s and verification prompt in trace, got:\n%s", expectedMethod, string(traceRaw))
					}
					return true
				}
				return false
			}, func() {
				t.Fatal("timed out waiting for resumed member completion")
			})
		})
	}
}

func TestMemberDurableInactiveCancelConvergesAndBlocksLateResume(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, request, execID := seedMemberConversation(t, root, "codex")
	defer func() { _ = store.Close() }()
	engine := NewMemberExecutionEngine(NewSupervisorManagedEngine("user-1", root, nil), nil, 7)
	engine.ConfigureConversations(store)
	defer engine.Close()

	if err = store.SaveMemberInvocation(t.Context(), agentconversation.MemberInvocationRecord{
		InvocationID: request.InvocationID, ExecutionID: execID,
		WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID,
		ParentTurnID: request.TurnID, MemberID: request.SessionID,
		RoleReleaseRef: "release-1@sha256:test", RequestDigest: memberRequestDigest(request),
		NativeSessionID: "native-cancel-1", State: "working",
		Result:        managedrole.Execution{ExecutionID: execID, State: managedrole.StateWorking},
		ResumePending: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err = engine.Cancel(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: execID}); err != nil {
		t.Fatal(err)
	}
	res, err := engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: execID})
	if err != nil || res.State != managedrole.StateFailed || res.ErrorCode != "cancelled" {
		t.Fatalf("inactive cancel should converge to cancelled: %+v err=%v", res, err)
	}
	claims, err := store.ClaimMemberInvocationResumes(t.Context(), time.Now().UTC())
	if err != nil || len(claims) != 0 {
		t.Fatalf("cancelled invocation must not be claimable: %+v err=%v", claims, err)
	}
}

func writeDurableMemberResumeScript(t *testing.T, root, runtimeID string) string {
	t.Helper()
	script := filepath.Join(root, "durable-member-"+runtimeID+".py")
	traceFile := filepath.Join(root, "trace.log")
	caps := `{'loadSession': True}`
	if runtimeID == "deepseek" {
		caps = `{'loadSession': False, 'sessionCapabilities': {'resume': {}}}`
	}
	body := `import json, os, sys, time
trace = ` + jsonString(traceFile) + `
resumed = False
opts = [{'id':'mode','type':'select','category':'mode','currentValue':'default','options':[{'value':'default','name':'Default'},{'value':'agent-full-access','name':'Full access'},{'value':'bypassPermissions','name':'Bypass'}]}]
for line in sys.stdin:
    x = json.loads(line)
    m = x.get('method')
    rid = x.get('id')
    p = x.get('params', {})
    open(trace, 'a').write(m + ' ' + json.dumps(p, ensure_ascii=False) + '\n')
    res = {}
    if m == 'initialize':
        res = {'protocolVersion': 1, 'agentCapabilities': ` + caps + `, 'authMethods': []}
    elif m == 'session/new':
        res = {'sessionId': 'ns-' + os.path.basename(os.environ['HOME']), 'configOptions': opts}
    elif m in ('session/load', 'session/resume'):
        resumed = True
        res = {'configOptions': opts}
    elif m == 'session/set_config_option':
        for opt in opts:
            if opt['id'] == p.get('configId'):
                opt['currentValue'] = p.get('value')
        res = {'configOptions': opts}
    elif m == 'session/prompt':
        if not resumed:
            time.sleep(30)
        print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':p['sessionId'],'update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'resumed-member-done'}}}}), flush=True)
        res = {'stopReason': 'end_turn'}
    if rid is not None:
        print(json.dumps({'jsonrpc':'2.0','id':rid,'result':res}), flush=True)
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return script
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
