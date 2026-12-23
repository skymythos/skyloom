package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestExecutionPreferencesLifecycleAndIsolation(t *testing.T) {
	ctx := context.Background()
	repo := chattest.NewMemoryRepository()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-1", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatalf("new context assembler: %v", err)
	}
	app, err := workspaceagent.NewApplication(turns, contexts, &selectableApplicationModels{workerModelResolver: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}}, nil)
	if err != nil {
		t.Fatalf("new application: %v", err)
	}
	alice := identity.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws-a", "ws-b"}}
	bob := identity.Principal{SubjectID: "bob", WorkspaceIDs: []string{"ws-a"}}
	outsider := identity.Principal{SubjectID: "outsider", WorkspaceIDs: []string{"ws-other"}}

	initial, err := app.GetExecutionPreferences(ctx, alice, "ws-a")
	if err != nil {
		t.Fatalf("initial get: %v", err)
	}
	if initial.Revision != 0 || initial.DefaultRuntimeID != "" || initial.DefaultModelRef != nil || len(initial.RuntimeModels) != 0 {
		t.Fatalf("expected zero initial preferences, got %#v", initial)
	}

	// 只切 CLI（Claude）后，defaultRuntimeId 持久化为 claude。
	afterRuntime, err := app.UpdateExecutionPreferences(ctx, alice, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID:      "ws-a",
		DefaultRuntimeID: "claude",
	})
	if err != nil {
		t.Fatalf("update runtime: %v", err)
	}
	if afterRuntime.DefaultRuntimeID != "claude" || afterRuntime.Revision != 1 {
		t.Fatalf("unexpected preferences after runtime update: %#v", afterRuntime)
	}

	// 为 claude 与 codex 分别保存模型，互不覆盖。
	afterClaudeModel, err := app.UpdateExecutionPreferences(ctx, alice, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID: "ws-a",
		RuntimeID:   "claude",
		ModelRef:    &workspaceagent.ModelRef{GatewayID: "gw-1", Model: "claude-sonnet-4-6"},
	})
	if err != nil {
		t.Fatalf("update claude model: %v", err)
	}
	if afterClaudeModel.DefaultRuntimeID != "claude" ||
		afterClaudeModel.DefaultModelRef == nil || afterClaudeModel.DefaultModelRef.Model != "claude-sonnet-4-6" ||
		afterClaudeModel.RuntimeModels["claude"].Model != "claude-sonnet-4-6" {
		t.Fatalf("unexpected claude model preferences: %#v", afterClaudeModel)
	}

	afterCodexModel, err := app.UpdateExecutionPreferences(ctx, alice, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID:      "ws-a",
		DefaultRuntimeID: "codex",
		RuntimeID:        "codex",
		ModelRef:         &workspaceagent.ModelRef{GatewayID: "gw-2", Model: "gpt-5.4"},
	})
	if err != nil {
		t.Fatalf("update codex model: %v", err)
	}
	if afterCodexModel.DefaultRuntimeID != "codex" ||
		afterCodexModel.RuntimeModels["claude"].Model != "claude-sonnet-4-6" ||
		afterCodexModel.RuntimeModels["codex"].Model != "gpt-5.4" {
		t.Fatalf("expected independent runtime models, got %#v", afterCodexModel)
	}

	// 跨用户、跨工作区完全隔离；无权主体被拒绝。
	otherWs, err := app.GetExecutionPreferences(ctx, alice, "ws-b")
	if err != nil || otherWs.Revision != 0 {
		t.Fatalf("expected isolated ws-b preferences, got %#v err=%v", otherWs, err)
	}
	otherUser, err := app.GetExecutionPreferences(ctx, bob, "ws-a")
	if err != nil || otherUser.Revision != 0 {
		t.Fatalf("expected isolated bob preferences, got %#v err=%v", otherUser, err)
	}
	if _, err := app.GetExecutionPreferences(ctx, outsider, "ws-a"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for outsider get, got %v", err)
	}
	if _, err := app.UpdateExecutionPreferences(ctx, outsider, workspaceagent.UpdateExecutionPreferencesRequest{WorkspaceID: "ws-a", DefaultRuntimeID: "pi"}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for outsider update, got %v", err)
	}

	// 非法输入校验（含清空互斥参数）。
	for _, invalid := range []workspaceagent.UpdateExecutionPreferencesRequest{
		{WorkspaceID: "ws-a"},
		{WorkspaceID: "ws-a", DefaultRuntimeID: "unknown-cli"},
		{WorkspaceID: "ws-a", DefaultRuntimeID: workspaceagent.ProjectMainPreferenceKey},
		{WorkspaceID: "ws-a", DefaultRuntimeID: "claude", ClearDefaultRuntime: true},
		{WorkspaceID: "ws-a", RuntimeID: "claude"},
		{WorkspaceID: "ws-a", RuntimeID: "unknown-cli", ModelRef: &workspaceagent.ModelRef{GatewayID: "gw", Model: "m"}},
		{WorkspaceID: "ws-a", RuntimeID: "unknown-cli", ClearRuntimeModel: true},
		{WorkspaceID: "ws-a", ClearRuntimeModel: true},
		{WorkspaceID: "ws-a", RuntimeID: "claude", ClearRuntimeModel: true, ModelRef: &workspaceagent.ModelRef{GatewayID: "gw", Model: "m"}},
		{WorkspaceID: "ws-a", RuntimeID: "claude", ModelRef: &workspaceagent.ModelRef{GatewayID: "", Model: "m"}},
		{WorkspaceID: "ws-a", DefaultRuntimeID: "claude", RuntimeID: workspaceagent.ProjectMainPreferenceKey, ModelRef: &workspaceagent.ModelRef{GatewayID: "gw", Model: "m"}},
		{WorkspaceID: "ws-a", DefaultRuntimeID: "claude", RuntimeID: workspaceagent.ProjectMainPreferenceKey, ClearRuntimeModel: true},
		{WorkspaceID: "ws-a", ClearDefaultRuntime: true, RuntimeID: workspaceagent.ProjectMainPreferenceKey, ClearRuntimeModel: true},
	} {
		if _, err := app.UpdateExecutionPreferences(ctx, alice, invalid); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("expected ErrInvalid for %#v, got %v", invalid, err)
		}
	}

	// 清空默认 CLI 与单个 CLI 模型槽位，应回到系统默认空值。
	clearedCodexModel, err := app.UpdateExecutionPreferences(ctx, alice, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID:       "ws-a",
		RuntimeID:         "codex",
		ClearRuntimeModel: true,
	})
	if err != nil {
		t.Fatalf("clear codex model: %v", err)
	}
	if clearedCodexModel.DefaultModelRef != nil || clearedCodexModel.RuntimeModels["claude"].Model != "claude-sonnet-4-6" {
		t.Fatalf("expected codex model cleared while keeping claude model, got %#v", clearedCodexModel)
	}
	if _, exists := clearedCodexModel.RuntimeModels["codex"]; exists {
		t.Fatalf("expected codex key removed from RuntimeModels, got %#v", clearedCodexModel.RuntimeModels)
	}

	clearedRuntime, err := app.UpdateExecutionPreferences(ctx, alice, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID:         "ws-a",
		ClearDefaultRuntime: true,
	})
	if err != nil {
		t.Fatalf("clear default runtime: %v", err)
	}
	if clearedRuntime.DefaultRuntimeID != "" {
		t.Fatalf("expected DefaultRuntimeID cleared, got %q", clearedRuntime.DefaultRuntimeID)
	}
}

func TestProjectMainSlotIsolationInExecutionPreferences(t *testing.T) {
	ctx := context.Background()
	repo := chattest.NewMemoryRepository()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-1", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatalf("new context assembler: %v", err)
	}
	app, err := workspaceagent.NewApplication(turns, contexts, &selectableApplicationModels{workerModelResolver: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}}, nil)
	if err != nil {
		t.Fatalf("new application: %v", err)
	}
	bob := identity.Principal{SubjectID: "bob", WorkspaceIDs: []string{"ws-a", "ws-b"}}
	mainModel := workspaceagent.ModelRef{GatewayID: "gw-main", Model: "claude-opus-4-6"}
	quickModel := workspaceagent.ModelRef{GatewayID: "gw-quick", Model: "gpt-5.4"}

	// 场景 1：首次使用仅在 Project Main 选型（DefaultModelRef == nil），写入 project_main 并种子化 DefaultModelRef，但不写入 DefaultRuntimeID。
	seeded, err := app.UpdateExecutionPreferences(ctx, bob, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID: "ws-a",
		RuntimeID:   workspaceagent.ProjectMainPreferenceKey,
		ModelRef:    &mainModel,
	})
	if err != nil {
		t.Fatalf("update project_main when empty: %v", err)
	}
	if seeded.DefaultRuntimeID != "" || seeded.RuntimeModels[workspaceagent.ProjectMainPreferenceKey] != mainModel || seeded.DefaultModelRef == nil || *seeded.DefaultModelRef != mainModel {
		t.Fatalf("unexpected seeded project_main preferences: %#v", seeded)
	}

	// 场景 2：用户在 Quick Chat 选定默认 CLI 与模型后，再更新 project_main 不得覆盖 DefaultRuntimeID 与 DefaultModelRef。
	quickUpdated, err := app.UpdateExecutionPreferences(ctx, bob, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID:      "ws-b",
		DefaultRuntimeID: "codex",
		RuntimeID:        "codex",
		ModelRef:         &quickModel,
	})
	if err != nil {
		t.Fatalf("seed quick chat preferences: %v", err)
	}
	if quickUpdated.DefaultRuntimeID != "codex" || *quickUpdated.DefaultModelRef != quickModel {
		t.Fatalf("unexpected quick chat preferences: %#v", quickUpdated)
	}
	afterMain, err := app.UpdateExecutionPreferences(ctx, bob, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID: "ws-b",
		RuntimeID:   workspaceagent.ProjectMainPreferenceKey,
		ModelRef:    &mainModel,
	})
	if err != nil {
		t.Fatalf("update project_main on existing quick preferences: %v", err)
	}
	if afterMain.DefaultRuntimeID != "codex" || afterMain.DefaultModelRef == nil || *afterMain.DefaultModelRef != quickModel ||
		afterMain.RuntimeModels["codex"] != quickModel || afterMain.RuntimeModels[workspaceagent.ProjectMainPreferenceKey] != mainModel {
		t.Fatalf("project_main overwrote quick preferences: %#v", afterMain)
	}

	// 清空 project_main 槽位不得清除 Quick Chat 的 DefaultModelRef 与 DefaultRuntimeID。
	clearedMain, err := app.UpdateExecutionPreferences(ctx, bob, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID:       "ws-b",
		RuntimeID:         workspaceagent.ProjectMainPreferenceKey,
		ClearRuntimeModel: true,
	})
	if err != nil {
		t.Fatalf("clear project_main model: %v", err)
	}
	if clearedMain.DefaultRuntimeID != "codex" || clearedMain.DefaultModelRef == nil || *clearedMain.DefaultModelRef != quickModel {
		t.Fatalf("clearing project_main affected quick defaults: %#v", clearedMain)
	}
	if _, exists := clearedMain.RuntimeModels[workspaceagent.ProjectMainPreferenceKey]; exists {
		t.Fatalf("expected project_main key removed, got %#v", clearedMain.RuntimeModels)
	}
}

func TestSessionsDoNotOverwriteExplicitUserExecutionPreferences(t *testing.T) {
	ctx := context.Background()
	repo := &projectAssociationAuthority{
		MemoryRepository: chattest.NewMemoryRepository(),
		project:          api.Project{ID: "proj-1", WorkspaceID: "ws-a", UserID: "alice"},
	}
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-1", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatalf("new context assembler: %v", err)
	}
	app, err := workspaceagent.NewApplication(turns, contexts, &selectableApplicationModels{workerModelResolver: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}}, nil)
	if err != nil {
		t.Fatalf("new application: %v", err)
	}
	if err := app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}); err != nil {
		t.Fatalf("set agent session resolver: %v", err)
	}
	if err := app.SetConversationWorkspace(&preparationWorkspace{}); err != nil {
		t.Fatalf("set conversation workspace: %v", err)
	}
	(*app.RepositoryCloneJobsPtrForTest()) = &preparationCloneQueue{}
	principal := identity.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws-a"}}
	quickSeedModel := workspaceagent.ModelRef{GatewayID: "gw-pref", Model: "claude-sonnet-4-6"}
	mainSeedModel := workspaceagent.ModelRef{GatewayID: "gw-main", Model: "gpt-5.4"}
	if _, err := app.UpdateExecutionPreferences(ctx, principal, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID:      "ws-a",
		DefaultRuntimeID: "claude",
		RuntimeID:        "claude",
		ModelRef:         &quickSeedModel,
	}); err != nil {
		t.Fatalf("seed quick preference: %v", err)
	}
	seeded, err := app.UpdateExecutionPreferences(ctx, principal, workspaceagent.UpdateExecutionPreferencesRequest{
		WorkspaceID: "ws-a",
		RuntimeID:   workspaceagent.ProjectMainPreferenceKey,
		ModelRef:    &mainSeedModel,
	})
	if err != nil {
		t.Fatalf("seed project_main preference: %v", err)
	}

	// 1. Project Main Chat 预准备与首轮发送临时切换其他模型，均不改写偏好。
	mainDetail, err := app.PrepareConversation(ctx, principal, workspaceagent.PrepareConversationRequest{
		WorkspaceID:    "ws-a",
		IdempotencyKey: "prepare-main-1",
		ProjectID:      "proj-1",
		ProjectRole:    "main",
		RuntimeID:      "pi",
	})
	if err != nil {
		t.Fatalf("prepare main conversation: %v", err)
	}
	if _, err := app.SubmitTurn(ctx, principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      "ws-a",
		ConversationID:   mainDetail.Conversation.ID,
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		ProjectID:        "proj-1",
		ProjectRole:      "main",
		Text:             "主会话临时切换模型",
		IdempotencyKey:   "turn-main-first-1",
		RuntimeID:        "pi",
		ModelRef:         &workspaceagent.ModelRef{GatewayID: "gw-temp", Model: "temp-main-model"},
	}); err != nil {
		t.Fatalf("submit turn on main conversation: %v", err)
	}

	// 2. Quick Chat 临时切换 codex 及其他模型（Prepare 与直接 SubmitTurn 新建），均不改写偏好。
	if _, err := app.PrepareConversation(ctx, principal, workspaceagent.PrepareConversationRequest{
		WorkspaceID:    "ws-a",
		IdempotencyKey: "prepare-quick-1",
		RuntimeID:      "codex",
	}); err != nil {
		t.Fatalf("prepare quick conversation: %v", err)
	}
	if _, err := app.SubmitTurn(ctx, principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      "ws-a",
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text:             "新建 Quick Chat 临时切换 CLI 与模型",
		IdempotencyKey:   "turn-quick-temp-1",
		RuntimeID:        "codex",
		ModelRef:         &workspaceagent.ModelRef{GatewayID: "gw-temp", Model: "temp-quick-model"},
	}); err != nil {
		t.Fatalf("submit turn on new quick conversation: %v", err)
	}

	prefs, err := app.GetExecutionPreferences(ctx, principal, "ws-a")
	if err != nil {
		t.Fatalf("get preferences: %v", err)
	}
	if prefs.Revision != seeded.Revision || prefs.DefaultRuntimeID != "claude" ||
		prefs.RuntimeModels["claude"] != quickSeedModel || prefs.RuntimeModels[workspaceagent.ProjectMainPreferenceKey] != mainSeedModel {
		t.Fatalf("sessions modified explicit user execution preferences: got %#v want %#v", prefs, seeded)
	}
}
