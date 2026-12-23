package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 装配失败不能替换已接入的权威，重复初始化也不能静默切换记忆来源。
func TestGroupMemoryRegistrationFailsClosed(t *testing.T) {
	first := &groupMemoryFixture{}
	var absent *workspaceagent.Application
	if err := absent.SetGroupMemories(first); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal(err)
	}
	app := &workspaceagent.Application{}
	if err := app.SetGroupMemories(nil); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal(err)
	}
	if err := app.SetGroupMemories(first); err != nil {
		t.Fatal(err)
	}
	if err := app.SetGroupMemories(&groupMemoryFixture{}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal(err)
	}
	if app.GroupMemoriesForTest() != first {
		t.Fatal("duplicate setup changed authority")
	}
}

// 工具已创建后原会话取消，不能继续读取或写入群记忆。
func TestGroupMemoryToolCancellationAndReadFailure(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	memory := &groupMemoryFixture{values: []workspaceagent.GroupMemory{{ID: "memory", Body: "data"}}}
	f.worker.ConfigPtrForTest().GroupMemories = memory
	lifetime, cancel := context.WithCancel(ctx)
	tools, err := f.worker.GroupMemoryToolsForTest(lifetime, f.principal, f.lease.Turn)
	if err != nil {
		t.Fatal(err)
	}
	read := localTool(tools, "group_memory_list__v1")
	call := agentruntime.RuntimeToolCall{TurnID: f.run.TurnID, WorkspaceID: f.run.WorkspaceID, Name: "group_memory_list__v1", Arguments: json.RawMessage(`{}`)}
	if _, err = read.Execute(ctx, call); err != nil {
		t.Fatal(err)
	}
	call.Arguments = json.RawMessage(`{"id":"missing"}`)
	if _, err = read.Execute(ctx, call); err == nil {
		t.Fatal("missing memory was fabricated")
	}
	memory.denied = true
	call.Arguments = json.RawMessage(`{}`)
	if _, err = read.Execute(ctx, call); err == nil {
		t.Fatal("revoked membership read allowed")
	}
	memory.denied = false
	cancel()
	if _, err = read.Execute(ctx, call); err == nil {
		t.Fatal("ended tool lifetime read allowed")
	}
	if len(memory.writes) != 0 {
		t.Fatal("query caused writes")
	}
}

// transport 绑定后的调用仍必须验证本人、轮次和 JSON；模型不能插入第二个 JSON 或覆盖身份。
func TestGroupMemoryExecutorRejectsInvalidTransport(t *testing.T) {
	_, f := newGroupDiscoveryFixture(t)
	memory := &groupMemoryFixture{}
	f.worker.ConfigPtrForTest().GroupMemories = memory
	valid := agentruntime.RuntimeToolCall{TurnID: f.run.TurnID, WorkspaceID: f.run.WorkspaceID, Name: "group_memory_list__v1", Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`)}
	for _, mutation := range []string{"no-identity", "foreign-identity", "foreign-turn", "foreign-workspace", "malformed", "extra-json", "unknown-field", "missing-bound-workspace", "wrong-tool", "missing-call-id", "query-with-body"} {
		t.Run(mutation, func(t *testing.T) {
			call := valid
			callctx := iam.WithPrincipal(t.Context(), f.principal)
			switch mutation {
			case "no-identity":
				callctx = t.Context()
			case "foreign-identity":
				callctx = iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "user-b"})
			case "foreign-turn":
				call.TurnID = "another-turn"
			case "foreign-workspace":
				call.WorkspaceID = "another-workspace"
			case "malformed":
				call.Arguments = json.RawMessage(`{`)
			case "extra-json":
				call.Arguments = json.RawMessage(`{} {}`)
			case "unknown-field":
				call.Arguments = json.RawMessage(`{"groupChatId":"other"}`)
			case "missing-bound-workspace":
				call.Arguments = json.RawMessage(`{}`)
			case "wrong-tool":
				call.Name = "foreign-tool"
			case "missing-call-id":
				call.Name = "group_memory_remember__v1"
			case "query-with-body":
				call.Arguments = json.RawMessage(`{"workspaceId":"workspace-a","body":"write"}`)
			}
			if _, err := f.worker.ExecuteGroupMemoryForTest(callctx, f.lease.Turn, "group", call); err == nil {
				t.Fatal("untrusted execution admitted")
			}
		})
	}
	if len(memory.writes) != 0 {
		t.Fatal("invalid calls wrote memory")
	}
}

// 冻结来源损坏或群绑定被篡改时，不应创建可写工具；精确来源仍由领域端再次授权。
func TestGroupMemoryToolsRejectBrokenFrozenBinding(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	memory := &groupMemoryFixture{}
	f.worker.ConfigPtrForTest().GroupMemories = memory
	for _, mutation := range []string{"missing-instructions", "disabled-binding", "foreign-digest", "missing-topic", "no-json", "bad-json"} {
		t.Run(mutation, func(t *testing.T) {
			turn := f.lease.Turn
			turn.Instructions = workspaceagent.CloneInstructionsForTest(turn.Instructions)
			for i := range turn.Instructions.Sources {
				source := &turn.Instructions.Sources[i]
				if source.Kind == "group_context_binding" {
					switch mutation {
					case "disabled-binding":
						source.Enabled = false
					case "foreign-digest":
						source.Digest = "other"
					case "missing-topic":
						source.Version = ""
					}
				}
				if source.Kind == "group_context" {
					switch mutation {
					case "no-json":
						source.Content = "lost source"
					case "bad-json":
						source.Content = "{bad"
					}
				}
			}
			if mutation == "missing-instructions" {
				turn.Instructions = nil
			}
			if _, _, err := workspaceagent.FrozenGroupMemoryScope(turn); err == nil {
				t.Fatal("broken frozen authority accepted")
			}
			if mutation != "missing-instructions" {
				if tools, err := f.worker.GroupMemoryToolsForTest(ctx, f.principal, turn); err == nil || len(tools) != 0 {
					t.Fatal("broken source exposed tools")
				}
			}
			if _, err := f.worker.RememberGroupMemoryForTest(ctx, f.principal, turn, "group", workspaceagent.GroupMemoryInput{SourceMessageID: "one"}, "call"); err == nil {
				t.Fatal("broken source allowed a write")
			}
		})
	}
	if len(memory.writes) != 0 {
		t.Fatal("broken source wrote memory")
	}
}

func TestGroupMemoryListInvalidInputDoesNotCallAuthority(t *testing.T) {
	w := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{GroupMemories: &groupMemoryFixture{}}})
	if _, err := w.ListGroupMemoriesForTest(t.Context(), iam.Principal{SubjectID: "user-a"}, "group", workspaceagent.GroupMemoryInput{Body: "unexpected"}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := w.ListGroupMemoriesForTest(t.Context(), iam.Principal{SubjectID: "other"}, "group", workspaceagent.GroupMemoryInput{}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal(err)
	}
}
