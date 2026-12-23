package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type groupMemoryFixture struct {
	values []workspaceagent.GroupMemory
	denied bool
	writes []workspaceagent.GroupRememberRequest
}

func (f *groupMemoryFixture) Memories(_ context.Context, p iam.Principal, id string) ([]workspaceagent.GroupMemory, error) {
	if f.denied || p.SubjectID != "user-a" || id != "group" {
		return nil, workspaceagent.ErrForbidden
	}
	return append([]workspaceagent.GroupMemory(nil), f.values...), nil
}
func (f *groupMemoryFixture) Remember(ctx context.Context, p iam.Principal, r workspaceagent.GroupRememberRequest) (workspaceagent.GroupMemory, error) {
	if _, err := f.Memories(ctx, p, r.GroupChatID); err != nil {
		return workspaceagent.GroupMemory{}, err
	}
	f.writes = append(f.writes, r)
	return workspaceagent.GroupMemory{ID: "memory", GroupChatID: r.GroupChatID, Title: r.Title, Body: r.Body, Revision: r.ExpectedRevision + 1, Source: r.Source}, nil
}

// 同一群的修订只影响下一次准入，已冻结正文保留原版本；私人指令不进入该群快照。
func TestGroupMemoriesFreezeOnAdmission(t *testing.T) {
	ctx, group := sharedFixture(t)
	p := iam.Principal{SubjectID: group.OwnerID}
	memory := &groupMemoryFixture{values: []workspaceagent.GroupMemory{{ID: "memory", Title: "部署约定", Body: "先验证", Revision: 1}}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Instructions: sharedInstructionFixture{}})
	if err := app.SetGroupMemories(memory); err != nil {
		t.Fatal(err)
	}
	first, err := app.FreezeInstructionsForTest(ctx, p, group.WorkspaceID, "", "", workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatal(err)
	}
	memory.values[0].Body = "新版约定"
	memory.values[0].Revision = 2
	second, err := app.FreezeInstructionsForTest(ctx, p, group.WorkspaceID, "", "", workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(workspaceagent.InstructionPrompt(first), "先验证") || strings.Contains(workspaceagent.InstructionPrompt(first), "新版约定") || !strings.Contains(workspaceagent.InstructionPrompt(second), "新版约定") || strings.Contains(workspaceagent.InstructionPrompt(second), "private identity") {
		t.Fatal("frozen memory versions or group isolation lost")
	}
	memory.denied = true
	if _, err = app.FreezeInstructionsForTest(ctx, p, group.WorkspaceID, "", "", workspaceagent.ConversationTypeAgentSession); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("revoked member admitted")
	}
}

func TestGroupMemoryToolsBindTrustedTurnAndSource(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	memory := &groupMemoryFixture{}
	f.worker.ConfigPtrForTest().GroupMemories = memory
	tools, err := f.worker.GroupMemoryToolsForTest(ctx, f.principal, f.lease.Turn)
	if err != nil || len(tools) != 2 {
		t.Fatalf("group tools: %v", err)
	}
	call := agentruntime.RuntimeToolCall{TurnID: f.run.TurnID, WorkspaceID: f.run.WorkspaceID, Name: "group_memory_remember__v1", SourceCallID: "call-1", Arguments: json.RawMessage(`{"title":"发布约定","body":"验证后发布","sourceMessageId":"one"}`)}
	tool := localTool(tools, call.Name)
	if _, err = tool.Execute(ctx, call); err != nil {
		t.Fatal(err)
	}
	if len(memory.writes) != 1 || memory.writes[0].GroupChatID != "group" || memory.writes[0].Source.MessageID != "one" || memory.writes[0].Source.Revision != 1 || memory.writes[0].IdempotencyKey == "" {
		t.Fatal("trusted source or idempotency lost")
	}
	original := call
	for _, args := range []string{`{"title":"x","body":"y","sourceMessageId":"foreign"}`, `{"title":"x","body":"y","sourceMessageId":"one","groupChatId":"foreign"}`} {
		call.Arguments = json.RawMessage(args)
		if _, err = tool.Execute(ctx, call); err == nil {
			t.Fatal("untrusted source accepted")
		}
	}
	call = original
	call.TurnID = "foreign"
	if _, err = tool.Execute(ctx, call); err == nil {
		t.Fatal("foreign turn accepted")
	}
	call = original
	call.SourceCallID = ""
	if _, err = tool.Execute(ctx, call); err == nil {
		t.Fatal("write without stable call id accepted")
	}
	memory.denied = true
	if _, err = tool.Execute(ctx, original); err == nil {
		t.Fatalf("revoked member allowed: %v", err)
	}
	if len(memory.writes) != 1 {
		t.Fatal("rejected calls wrote memory")
	}
}

func TestGroupMemoryToolsAbsentForPrivateTurn(t *testing.T) {
	w := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{GroupMemories: &groupMemoryFixture{}}})
	tools, err := w.GroupMemoryToolsForTest(t.Context(), iam.Principal{}, workspaceagent.Turn{})
	if err != nil || len(tools) != 0 {
		t.Fatal("private turn got group tools")
	}
}

func TestGroupMemoryPromptBudgetAndOnDemandRead(t *testing.T) {
	ctx, group := sharedFixture(t)
	memory := &groupMemoryFixture{values: []workspaceagent.GroupMemory{
		{ID: "first", Title: "最近约定", Body: strings.Repeat("中", 7000), Revision: 1},
		{ID: "second", Title: "更早约定", Body: strings.Repeat("文", 7000), Revision: 2},
	}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{GroupMemories: memory})
	snapshot, err := app.FreezeInstructionsForTest(ctx, iam.Principal{SubjectID: group.OwnerID}, group.WorkspaceID, "", "", workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatal(err)
	}
	prompt := workspaceagent.InstructionPrompt(snapshot)
	if len(prompt) > 34<<10 || !strings.Contains(prompt, "有限窗口") || !strings.Contains(prompt, strings.Repeat("中", 50)) || strings.Contains(prompt, strings.Repeat("文", 50)) {
		t.Fatal("unbounded or silently truncated memory prompt")
	}
	w := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{GroupMemories: memory}})
	raw, err := w.ListGroupMemoriesForTest(ctx, iam.Principal{SubjectID: group.OwnerID}, "group", workspaceagent.GroupMemoryInput{})
	if err != nil || strings.Contains(string(raw), strings.Repeat("中", 50)) || !strings.Contains(string(raw), "second") {
		t.Fatal("title index exposes unbounded bodies or drops entries")
	}
	raw, err = w.ListGroupMemoriesForTest(ctx, iam.Principal{SubjectID: group.OwnerID}, "group", workspaceagent.GroupMemoryInput{ID: "second"})
	if err != nil || !strings.Contains(string(raw), strings.Repeat("文", 50)) {
		t.Fatal("omitted memory cannot be read by id")
	}
	if memory.values[0].Body == "" {
		t.Fatal("query mutated the memory authority")
	}
}
