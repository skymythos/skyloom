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
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

type mutableInstructionResolver struct {
	content string
	calls   int
	err     error
}

func (r *mutableInstructionResolver) ResolveInstructions(_ context.Context, _ iam.Principal, _ string, _ workspaceagent.ConversationType) ([]workspaceagent.InstructionSource, error) {
	r.calls++
	return []workspaceagent.InstructionSource{{Kind: "personal", ID: "user-a", Name: "个人指令", Version: "1", Content: r.content, Enabled: true}}, r.err
}

func TestInstructionsFreezeAcrossSaveAndIdempotentRetry(t *testing.T) {
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot-1", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, Model: "model-a"}})
	resolver := &mutableInstructionResolver{content: "旧指令"}
	_ = app.SetInstructionResolver(resolver)
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "执行", IdempotencyKey: "one"}
	first, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	resolver.content = "新指令"
	retry, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	if resolver.calls != 1 || retry.Turn.Instructions.Sources[0].Content != "旧指令" || retry.Turn.ID != first.Turn.ID {
		t.Fatalf("retry did not retain frozen version: %+v", retry.Turn.Instructions)
	}
	first.Turn.Instructions.Sources[0].Content = "调用方篡改"
	detail, err := service.GetConversation(t.Context(), principal.SubjectID, "workspace-a", first.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Turns[0].Instructions.Sources[0].Content != "旧指令" {
		t.Fatal("repository aliases returned snapshot")
	}
	request.ConversationID = first.Conversation.ID
	request.IdempotencyKey = "two"
	next, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	if next.Turn.Instructions.Sources[0].Content != "新指令" {
		t.Fatal("new turn ignored saved instructions")
	}
	resolver.err = errors.New("settings unavailable")
	request.IdempotencyKey = "three"
	if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, resolver.err) {
		t.Fatalf("resolver failure hidden: %v", err)
	}
	detail, _ = service.GetConversation(t.Context(), principal.SubjectID, "workspace-a", first.Conversation.ID)
	if len(detail.Turns) != 2 {
		t.Fatal("failed resolution accepted a turn")
	}
}

func TestFrozenSkillReaderIsBoundedAndScoped(t *testing.T) {
	turn := workspaceagent.Turn{ID: "turn", WorkspaceID: "workspace", Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "system_skill", ID: "skill", Version: "2", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte(strings.Repeat("文", 16001))}}}, {Kind: "personal", ID: "private", Content: "private", Enabled: true}}}}
	tools, err := workspaceagent.FrozenSkillTools(turn)
	if err != nil {
		t.Fatal(err)
	}
	turn.Instructions.Sources[0].Files[0].Content[0] = 'x'
	call := agentruntime.RuntimeToolCall{TurnID: "turn", WorkspaceID: "workspace", Name: "system_skill_read__v1", Arguments: json.RawMessage(`{"skillId":"skill","path":"SKILL.md"}`)}
	result, err := tools[0].Execute(t.Context(), call)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Content    string
		NextOffset int
		Complete   bool
	}
	if err = json.Unmarshal(result, &page); err != nil {
		t.Fatal(err)
	}
	if len([]rune(page.Content)) != 16000 || page.NextOffset != 16000 || page.Complete || !strings.HasPrefix(page.Content, "文") {
		t.Fatal("snapshot not frozen or paging incorrect")
	}
	for _, args := range []string{`{"skillId":"private","path":"SKILL.md"}`, `{"skillId":"skill","path":"../SKILL.md"}`} {
		call.Arguments = json.RawMessage(args)
		if _, err := tools[0].Execute(t.Context(), call); err == nil {
			t.Fatal("reader escaped bundle scope")
		}
	}
	call.WorkspaceID = "other"
	if _, err := tools[0].Execute(t.Context(), call); err == nil {
		t.Fatal("reader crossed workspace")
	}
}

func TestNativePreparationReceivesOnlyEnabledFrozenRules(t *testing.T) {
	preparer := newPreparerFixture(t, &preparerTransport{}, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
	q := preparerAcceptRequest(true)
	q.Turn.Instructions = &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "personal", Content: "冻结个人习惯", Enabled: true}, {Kind: "personal", Content: "停用内容", Enabled: false}}}
	run, err := preparer.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run.Context, "冻结个人习惯") || strings.Contains(run.Context, "停用内容") {
		t.Fatal("native run did not receive active snapshot")
	}
}

func TestFrozenSkillReaderHydratesEmbeddedPlatformDocsWithoutPersistingFiles(t *testing.T) {
	meta := systemskills.PlatformDocsMeta()
	turn := workspaceagent.Turn{
		ID:          "turn-docs",
		WorkspaceID: "workspace-docs",
		Instructions: &workspaceagent.InstructionSnapshot{
			Sources: []workspaceagent.InstructionSource{{
				Kind:    "system_skill",
				ID:      systemskills.PlatformDocsSkillID,
				Name:    meta.Name,
				Version: meta.Version,
				Digest:  meta.Digest,
				Content: "平台文档索引",
				Enabled: true,
			}},
		},
	}
	if serialized := workspaceagent.InstructionsJSON(turn.Instructions); len(serialized) >= 1024 {
		t.Fatalf("platform docs metadata bloated persisted turn snapshot: %d bytes", len(serialized))
	}
	tools, err := workspaceagent.FrozenSkillTools(turn)
	if err != nil || len(tools) != 1 {
		t.Fatalf("frozenSkillTools = %v, %v", tools, err)
	}

	listOut, err := tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: "system_skill_read__v1",
		Arguments: json.RawMessage(`{"skillId":"builtin:skymythos-platform-docs"}`),
	})
	if err != nil {
		t.Fatalf("list platform docs failed: %v", err)
	}
	var listed struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(listOut, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Files) < 90 || listed.Files[0] != "SKILL.md" {
		t.Fatalf("unexpected listed files: %v", listed.Files[:min(5, len(listed.Files))])
	}

	indexOut, err := tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: "system_skill_read__v1",
		Arguments: json.RawMessage(`{"skillId":"builtin:skymythos-platform-docs","path":"SKILL.md"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var indexPage struct {
		Content  string `json:"content"`
		Complete bool   `json:"complete"`
	}
	if err := json.Unmarshal(indexOut, &indexPage); err != nil {
		t.Fatal(err)
	}
	if !indexPage.Complete || !strings.Contains(indexPage.Content, "zh/im-integration/feishu.md") {
		t.Fatalf("unexpected SKILL.md response: complete=%v", indexPage.Complete)
	}

	feishuOut, err := tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: "system_skill_read__v1",
		Arguments: json.RawMessage(`{"skillId":"builtin:skymythos-platform-docs","path":"zh/im-integration/feishu.md"}`),
	})
	if err != nil || !strings.Contains(string(feishuOut), "open.feishu.cn") {
		t.Fatalf("failed reading embedded feishu doc: %s %v", feishuOut, err)
	}

	if _, err := tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: "system_skill_read__v1",
		Arguments: json.RawMessage(`{"skillId":"builtin:skymythos-platform-docs","path":"../SKILL.md"}`),
	}); err == nil {
		t.Fatal("expected error for traversal path")
	}
}
