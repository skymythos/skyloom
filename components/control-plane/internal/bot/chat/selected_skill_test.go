package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func completeSkillReference() workspaceagent.SkillReference {
	return workspaceagent.SkillReference{CapabilityID: "selected", ReleaseVersion: "1.2.3", Name: "Review", Digest: strings.Repeat("a", 64), Content: "完整技能正文", Files: []api.InstructionFile{
		{Path: "SKILL.md", Content: []byte("完整技能正文")},
		{Path: "references/contract.md", Content: []byte("冻结引用资料")},
		{Path: "scripts/check.sh", Content: []byte("#!/bin/sh\nexit 0\n"), Executable: true},
		{Path: "assets/image.bin", Content: []byte{0xff, 0x00}},
	}}
}

type completeSkillResolver struct{ calls int }

func (r *completeSkillResolver) ResolveChatSkills(context.Context, identity.Principal, string, []workspaceagent.SkillReference) ([]workspaceagent.SkillReference, error) {
	r.calls++
	return []workspaceagent.SkillReference{completeSkillReference()}, nil
}

func TestSelectedSkillAcceptanceFreezesCompletePackageAcrossRetry(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "test", Model: testModelLock.ModelID}})
	resolver := &completeSkillResolver{}
	_ = app.SetSkillReferenceResolver(resolver)
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "审查", IdempotencyKey: "complete-skill", SkillReferences: []workspaceagent.SkillReference{{CapabilityID: "selected", ReleaseVersion: "1.2.3"}}}
	first, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Turn.Instructions.Sources) != 1 || first.Turn.Instructions.Sources[0].Kind != "selected_skill" || len(first.Message.SkillReferences[0].Files) != 4 {
		t.Fatalf("missing complete package: %+v", first)
	}
	first.Message.SkillReferences[0].Files[1].Content[0] = 'x'
	first.Turn.Instructions.Sources[0].Files[1].Content[0] = 'y'
	detail, err := service.GetConversation(t.Context(), principal.SubjectID, request.WorkspaceID, first.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	detail.Turns[0].SkillReferences[0].Files[1].Content[0] = 'z'
	retried, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil || resolver.calls != 1 || retried.Turn.ID != first.Turn.ID {
		t.Fatalf("retry re-resolved package: calls=%d err=%v", resolver.calls, err)
	}
	if string(retried.Message.SkillReferences[0].Files[1].Content) != "冻结引用资料" || string(retried.Turn.Instructions.Sources[0].Files[1].Content) != "冻结引用资料" {
		t.Fatal("frozen package aliases caller-owned bytes")
	}
}

func TestSelectedSkillReaderListsAndReadsFrozenPackage(t *testing.T) {
	ref := completeSkillReference()
	snapshot := workspaceagent.SelectedSkillInstructions(nil, []workspaceagent.SkillReference{ref}, time.Now())
	turn := workspaceagent.Turn{ID: "turn", WorkspaceID: "workspace", Instructions: snapshot}
	tools, err := workspaceagent.FrozenSkillTools(turn)
	if err != nil || len(tools) != 1 {
		t.Fatalf("reader unavailable: %v", err)
	}
	ref.Files[1].Content[0] = 'x'
	for _, path := range []string{"", "SKILL.md", "references/contract.md", "scripts/check.sh"} {
		args, _ := json.Marshal(map[string]any{"skillId": "selected", "path": path})
		out, err := tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn", WorkspaceID: "workspace", Name: "system_skill_read__v1", Arguments: args})
		if err != nil {
			t.Fatalf("path=%q: %v", path, err)
		}
		var result struct {
			Content, Version, Digest string
			Executable               bool
			Files                    []string
		}
		if err = json.Unmarshal(out, &result); err != nil || result.Version != ref.ReleaseVersion || result.Digest != ref.Digest {
			t.Fatalf("wrong frozen identity: %s, %v", out, err)
		}
		if path == "" && len(result.Files) != 4 || path == "references/contract.md" && result.Content != "冻结引用资料" || path == "scripts/check.sh" && !result.Executable {
			t.Fatalf("incomplete package read: %s", out)
		}
	}
}

func TestSelectedSkillReaderRejectsWrongScopeBinaryAndCancellation(t *testing.T) {
	snapshot := workspaceagent.SelectedSkillInstructions(nil, []workspaceagent.SkillReference{completeSkillReference()}, time.Now())
	tools, _ := workspaceagent.FrozenSkillTools(workspaceagent.Turn{ID: "turn", WorkspaceID: "workspace", Instructions: snapshot})
	call := agentruntime.RuntimeToolCall{TurnID: "turn", WorkspaceID: "workspace", Name: "system_skill_read__v1"}
	for _, args := range []string{
		`{"skillId":"selected","path":"../SKILL.md"}`, `{"skillId":"foreign","path":"SKILL.md"}`,
		`{"skillId":"selected","path":"assets/image.bin"}`, `{"skillId":"selected","path":"SKILL.md","offset":1000}`,
		`{"skillId":"selected","path":"SKILL.md","offset":-1}`,
	} {
		call.Arguments = json.RawMessage(args)
		if _, err := tools[0].Execute(t.Context(), call); err == nil {
			t.Fatalf("accepted invalid read: %s", args)
		}
	}
	call.Arguments = json.RawMessage(`{"skillId":"selected","path":"SKILL.md"}`)
	call.TurnID = "foreign"
	if _, err := tools[0].Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("cross-turn read: %v", err)
	}
	call.TurnID = "turn"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tools[0].Execute(ctx, call); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled reader continued: %v", err)
	}
}

func TestSelectedSkillPromptContainsOnlyIndexAndReadInstructions(t *testing.T) {
	ref := completeSkillReference()
	text := workspaceagent.MessageRuntimeText(workspaceagent.Message{Role: "user", Text: "审查", SkillReferences: []workspaceagent.SkillReference{ref}})
	if !strings.Contains(text, "system_skill_read__v1") || !strings.Contains(text, ref.CapabilityID) || strings.Contains(text, ref.Content) || strings.Contains(text, "冻结引用资料") || strings.Contains(text, "IyEvYmluL3No") {
		t.Fatalf("package bytes leaked into prompt: %s", text)
	}
	if len(ref.Files) != 4 {
		t.Fatal("prompt projection mutated snapshot")
	}
	snapshot := workspaceagent.SelectedSkillInstructions(nil, []workspaceagent.SkillReference{ref}, time.Now())
	if !workspaceagent.HasSystemSkill(snapshot) || !strings.Contains(workspaceagent.InstructionPrompt(snapshot), "system_skill_read__v1") {
		t.Fatal("explicit package did not require the frozen reader")
	}
}

func TestSkillUsageRequiresSuccessfulFileRead(t *testing.T) {
	snapshot := workspaceagent.SelectedSkillInstructions(nil, []workspaceagent.SkillReference{completeSkillReference()}, time.Now())
	tools, _ := workspaceagent.FrozenSkillTools(workspaceagent.Turn{ID: "turn", WorkspaceID: "workspace", Instructions: snapshot})
	var events []workspaceagent.Event
	record := func(_ context.Context, event workspaceagent.Event) error { events = append(events, event); return nil }
	call := agentruntime.RuntimeToolCall{TurnID: "turn", WorkspaceID: "workspace", Name: "system_skill_read__v1"}
	for _, args := range []string{`{"skillId":"selected"}`, `{"skillId":"selected","path":"missing"}`} {
		call.Arguments = json.RawMessage(args)
		_, _ = workspaceagent.ObserveRuntimeTool(t.Context(), tools[0], call, snapshot, record)
	}
	if len(events) != 0 {
		t.Fatal("listing or failed reading was reported as Skill use")
	}
	call.Arguments = json.RawMessage(`{"skillId":"selected","path":"references/contract.md"}`)
	if _, err := workspaceagent.ObserveRuntimeTool(t.Context(), tools[0], call, snapshot, record); err != nil || len(events) != 1 {
		t.Fatalf("successful read not recorded: %v events=%d", err, len(events))
	}
}
