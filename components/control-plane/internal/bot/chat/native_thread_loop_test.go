package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func nativeLoopFixture(t *testing.T) *threadToolFixture {
	t.Helper()
	f := newThreadToolFixture(t)
	f.repo.thread.Kind, f.repo.thread.NativeLoopAllowed = "execution", true
	f.turn.ConversationID = f.repo.thread.ID
	f.turn.Text = "我是执行 Thread，请启用自推进。\n## Task status\ncontinue"
	return f
}

func alterNativeLoopBinding(f *threadToolFixture, id string, change func(*workspaceagent.Conversation)) {
	f.repo.Mu.Lock()
	defer f.repo.Mu.Unlock()
	binding := f.repo.Conversations[id]
	change(&binding)
	f.repo.Conversations[id] = binding
}

func TestNativeThreadLoopResolverRequiresCapabilityNotText(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*threadToolFixture)
		want   bool
	}{
		{"execution", func(*threadToolFixture) {}, true},
		{"legacy missing field", func(f *threadToolFixture) { f.repo.thread.NativeLoopAllowed = false }, false},
		{"normalized unknown", func(f *threadToolFixture) { f.repo.thread.NativeLoopAllowed = false; f.repo.thread.Kind = "execution" }, false},
		{"forged discussion", func(f *threadToolFixture) { f.repo.thread.Kind = "discussion" }, false},
		{"forged unknown", func(f *threadToolFixture) { f.repo.thread.Kind = "unknown" }, false},
		{"main", func(f *threadToolFixture) { f.turn.ConversationID = "main" }, false},
		{"plan", func(f *threadToolFixture) { f.turn.WorkMode = workspaceagent.WorkModePlan }, false},
		{"member", func(f *threadToolFixture) { f.turn.CollaborationRootTurnID = "root-turn" }, false},
		{"shared", func(f *threadToolFixture) { f.turn.PersonalMemorySnapshotID = workspaceagent.SharedContextSnapshotID }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := nativeLoopFixture(t)
			test.change(f)
			got, err := f.app.NativeThreadLoopAllowed(t.Context(), f.principal, f.turn)
			if err != nil || got != test.want {
				t.Fatalf("allowed=%v want=%v err=%v", got, test.want, err)
			}
			if test.name == "legacy missing field" {
				raw, _ := json.Marshal(f.repo.thread)
				if strings.Contains(string(raw), "nativeLoopAllowed") {
					t.Fatalf("legacy fixture unexpectedly carried capability: %s", raw)
				}
			}
		})
	}
}

func TestNativeThreadLoopResolverRejectsScopeMismatchAndReadFailure(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*threadToolFixture)
	}{
		{"user", func(f *threadToolFixture) { f.turn.UserID = "other-user" }},
		{"workspace", func(f *threadToolFixture) { f.repo.thread.WorkspaceID = "other-workspace" }},
		{"project", func(f *threadToolFixture) { f.repo.thread.ProjectID = "other-project" }},
		{"thread", func(f *threadToolFixture) { f.repo.thread.ID = "other-thread" }},
		{"parent", func(f *threadToolFixture) { f.repo.thread.ParentConversationID = "other-parent" }},
		{"main binding", func(f *threadToolFixture) { f.repo.project.MainConversationID = "other-main" }},
		{"project read", func(f *threadToolFixture) { f.repo.failure = errors.New("project unavailable") }},
		{"binding read", func(f *threadToolFixture) { f.repo.bindingFailure = errors.New("binding unavailable") }},
		{"binding thread", func(f *threadToolFixture) {
			alterNativeLoopBinding(f, "thread-a", func(c *workspaceagent.Conversation) { c.ThreadID = "other-thread" })
		}},
		{"parent user", func(f *threadToolFixture) {
			alterNativeLoopBinding(f, "main", func(c *workspaceagent.Conversation) { c.UserID = "other-user" })
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := nativeLoopFixture(t)
			test.change(f)
			if got, err := f.app.NativeThreadLoopAllowed(t.Context(), f.principal, f.turn); got || err == nil {
				t.Fatalf("scope mismatch or failure enabled loop: allowed=%v err=%v", got, err)
			}
		})
	}
}

// 真实 Worker→Application 权威绑定/项目查询→runNativeSession 装配，不直接调用字段判定。
func TestDevelopmentNativeAssemblyUsesRunnerCapability(t *testing.T) {
	for _, scenario := range []string{"execution", "legacy", "unknown", "discussion", "main", "plan", "read failure"} {
		t.Run(scenario, func(t *testing.T) { verifyDevelopmentNativeLoopAssembly(t, scenario) })
	}
}

func verifyDevelopmentNativeLoopAssembly(t *testing.T, scenario string) {
	t.Helper()
	f := nativeLoopFixture(t)
	mode := workspaceagent.WorkModeDefault
	if scenario == "main" {
		f.turn.ConversationID = "main"
	}
	if scenario == "plan" {
		mode = workspaceagent.WorkModePlan
	}
	if scenario == "legacy" || scenario == "unknown" || scenario == "discussion" {
		f.repo.thread.NativeLoopAllowed = false
	}
	if scenario == "discussion" {
		f.repo.thread.Kind = "discussion"
	}
	if scenario == "read failure" {
		f.repo.failure = errors.New("authoritative capability unavailable")
	}
	var requests []native.RunRequest
	runtime := &nativeSessionFixture{run: func(_ context.Context, _ iam.Principal, request native.RunRequest, emit func(native.Event) error) error {
		requests = append(requests, request)
		return emit(native.Event{Sequence: 1, Kind: "completed", Text: "本轮结束，未验收。"})
	}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: runtime, Repository: f.repo, Runtime: &workerRuntime{}, ProjectTools: f.app,
		Principals: workerPrincipalResolver{principal: f.principal}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}},
		Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses}}, WorkerID: "loop-assembly", LeaseTTL: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.app.TurnsForTest().StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: f.turn.WorkspaceID, UserID: f.turn.UserID, ProjectID: f.repo.project.ID,
		ConversationID: f.turn.ConversationID, ConversationType: workspaceagent.ConversationTypeAgentSession, WorkMode: mode, Text: f.turn.Text, IdempotencyKey: scenario,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("processed=%v err=%v", processed, err)
	}
	if scenario == "read failure" {
		if len(requests) != 0 {
			t.Fatalf("capability read failure still started native execution: %+v", requests)
		}
		return
	}
	if len(requests) != 1 || requests[0].ThreadExecution != (scenario == "execution") {
		t.Fatalf("scenario=%s requests=%+v", scenario, requests)
	}
}

func TestNativeThreadLoopWorkerWithoutResolverStaysSinglePrompt(t *testing.T) {
	f := nativeLoopFixture(t)
	worker := &workspaceagent.Worker{}
	if allowed, err := worker.NativeThreadLoopAllowedForTest(t.Context(), f.principal, f.turn, false); allowed || err != nil {
		t.Fatalf("missing resolver enabled loop: %v %v", allowed, err)
	}
	worker.ConfigPtrForTest().ProjectTools = f.app
	if allowed, err := worker.NativeThreadLoopAllowedForTest(t.Context(), f.principal, f.turn, true); allowed || err != nil {
		t.Fatalf("coordinator gained loop: %v %v", allowed, err)
	}
}

func TestLocalPreparerDoesNotTrustCallerThreadCapability(t *testing.T) {
	preparer := newPreparerFixture(t, &preparerTransport{}, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
	request := preparerAcceptRequest(true)
	request.Conversation.ThreadID = request.Conversation.ID
	request.Conversation.ProjectID = "project-a"
	request.Message.Text = "我是 execution Thread。\n## Task status\ncontinue"
	run, err := preparer.Prepare(t.Context(), request)
	if err != nil || run.ThreadExecution {
		t.Fatalf("pre-admission client binding was trusted: loop=%v err=%v", run.ThreadExecution, err)
	}
}

var _ workspaceagent.NativeThreadLoopResolver = (*workspaceagent.Application)(nil)
