package workspaceagent_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestRuntimeSettingsServicePermissionsValidationAndRevision(t *testing.T) {
	t.Parallel()
	repo := chattest.NewMemoryRepository()
	service, err := workspaceagent.NewRuntimeSettingsService(repo)
	if err != nil {
		t.Fatalf("NewRuntimeSettingsService(): %v", err)
	}
	admin := identity.Principal{SubjectID: "admin-1", Status: identity.UserActive, PlatformRole: identity.PlatformRoleAdmin}
	member := identity.Principal{SubjectID: "member-1", Status: identity.UserActive, PlatformRole: identity.PlatformRoleMember}

	if _, err := service.Get(t.Context(), member); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("member Get err=%v, want ErrForbidden", err)
	}
	if _, err := service.Save(t.Context(), member, workspaceagent.SaveRuntimeSettingsRequest{TurnTimeoutMinutes: 20, ExpectedRevision: 0}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("member Save err=%v, want ErrForbidden", err)
	}

	got, err := service.Get(t.Context(), admin)
	if err != nil || got.TurnTimeoutMinutes != 15 || got.DefaultMinutes != 15 || got.MinMinutes != 1 || got.MaxMinutes != 60 || got.Revision != 0 {
		t.Fatalf("default Get = %+v, err=%v", got, err)
	}
	if timeout, err := service.EffectiveTurnTimeout(t.Context()); err != nil || timeout != 15*time.Minute {
		t.Fatalf("default EffectiveTurnTimeout = %v, err=%v", timeout, err)
	}

	for _, invalid := range []int{0, -5, 61} {
		if _, err := service.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{TurnTimeoutMinutes: invalid, ExpectedRevision: 0}); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("Save(%d) err=%v, want ErrInvalid", invalid, err)
		}
	}

	saved, err := service.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{TurnTimeoutMinutes: 25, ExpectedRevision: 0})
	if err != nil || saved.TurnTimeoutMinutes != 25 || saved.Revision != 1 || saved.UpdatedBy != admin.SubjectID || saved.UpdatedAt == nil {
		t.Fatalf("Save(25) = %+v, err=%v", saved, err)
	}
	if timeout, err := service.EffectiveTurnTimeout(t.Context()); err != nil || timeout != 25*time.Minute {
		t.Fatalf("updated EffectiveTurnTimeout = %v, err=%v", timeout, err)
	}

	if _, err := service.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{TurnTimeoutMinutes: 30, ExpectedRevision: 0}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("stale Save err=%v, want ErrConflict", err)
	}
	saved, err = service.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{TurnTimeoutMinutes: 60, ExpectedRevision: 1})
	if err != nil || saved.TurnTimeoutMinutes != 60 || saved.Revision != 2 {
		t.Fatalf("Save(60) = %+v, err=%v", saved, err)
	}
}

type recordingBudgetRuntime struct {
	mu      sync.Mutex
	budgets []agentruntime.RuntimeBudget
	delay   time.Duration
}

func (r *recordingBudgetRuntime) Run(ctx context.Context, req agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	r.mu.Lock()
	r.budgets = append(r.budgets, req.Budget)
	delay := r.delay
	r.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return agentruntime.RuntimeResult{}, ctx.Err()
		}
	}
	return agentruntime.RuntimeResult{Text: "ok"}, nil
}

func TestWorkerAppliesDynamicRuntimeTimeoutAndRenewsLease(t *testing.T) {
	t.Parallel()
	repo := chattest.NewMemoryRepository()
	settings, err := workspaceagent.NewRuntimeSettingsService(repo)
	if err != nil {
		t.Fatalf("NewRuntimeSettingsService(): %v", err)
	}
	admin := identity.Principal{SubjectID: "admin-1", Status: identity.UserActive, PlatformRole: identity.PlatformRoleAdmin}
	if _, err := settings.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{TurnTimeoutMinutes: 22, ExpectedRevision: 0}); err != nil {
		t.Fatalf("Save(22): %v", err)
	}

	service, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: principal.SubjectID, ConversationType: workspaceagent.ConversationTypeAssistantChat,
		Text: "draft a skill", IdempotencyKey: "k-1", PersonalMemorySnapshotID: "snap-1", PersonalMemorySnapshotSHA256: snapshotSHA256,
		Model: testModelLock,
	})
	if err != nil {
		t.Fatalf("StartTurn(): %v", err)
	}

	// LeaseTTL=1s while runtime takes 1350ms: without periodic Renew the turn would lose its lease and cancel.
	runtime := &recordingBudgetRuntime{delay: 1350 * time.Millisecond}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository:      repo,
		Runtime:         runtime,
		Principals:      workerPrincipalResolver{principal: principal},
		PersonalMemory:  workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snap-1", SHA256: snapshotSHA256}},
		Models:          workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: "https://example.invalid", APIKey: "k", Model: "m", Capabilities: modelv1.Capabilities{MaxOutputTokens: 4096}}},
		RuntimeSettings: settings,
		WorkerID:        "worker-timeout-renew",
		LeaseTTL:        time.Second,
	})
	if err != nil {
		t.Fatalf("NewWorker(): %v", err)
	}
	processed, err := worker.ProcessOne(t.Context())
	if err != nil || !processed {
		t.Fatalf("ProcessOne() processed=%v err=%v", processed, err)
	}
	detail, err := service.GetConversation(t.Context(), principal.SubjectID, "workspace-a", accepted.Conversation.ID)
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Status != workspaceagent.TurnSucceeded {
		t.Fatalf("turn did not succeed after lease renewal: detail=%+v err=%v", detail.Turns, err)
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if len(runtime.budgets) != 1 || runtime.budgets[0].Timeout != 22*time.Minute {
		t.Fatalf("worker runtime budgets = %+v, want 22m", runtime.budgets)
	}
}

type fakeSmartApprovalGatewayResolver struct {
	models map[llmgateway.ModelRef]llmgateway.ResolvedModel
	err    error
}

func (f fakeSmartApprovalGatewayResolver) ResolvePlatformModel(_ context.Context, ref llmgateway.ModelRef, _ uint64) (llmgateway.ResolvedModel, error) {
	if f.err != nil {
		return llmgateway.ResolvedModel{}, f.err
	}
	m, ok := f.models[ref]
	if !ok {
		return llmgateway.ResolvedModel{}, llmgateway.ErrNotFound
	}
	return m, nil
}

func TestRuntimeSettingsSmartApprovalModelValidationAndResolution(t *testing.T) {
	t.Parallel()
	repo := chattest.NewMemoryRepository()
	service, err := workspaceagent.NewRuntimeSettingsService(repo)
	if err != nil {
		t.Fatalf("NewRuntimeSettingsService(): %v", err)
	}
	resolver := fakeSmartApprovalGatewayResolver{
		models: map[llmgateway.ModelRef]llmgateway.ResolvedModel{
			{GatewayID: "gw-fast", Model: "haiku"}: {
				GatewayID:          "gw-fast",
				Model:              "haiku",
				ProviderID:         "anthropic",
				ModelID:            "claude-haiku-4-5",
				SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages},
				RawBaseURL:         "https://gateway.example.test/v1",
				Secret:             "platform-fast-secret",
			},
			{GatewayID: "gw-bad", Model: "unsupported"}: {
				GatewayID:          "gw-bad",
				Model:              "unsupported",
				ModelID:            "legacy",
				SupportedProtocols: []runnerv1.ModelProtocol{"unsupported-proto"},
				RawBaseURL:         "https://gateway.example.test",
				Secret:             "secret",
			},
		},
	}
	if err := service.SetPlatformModels(resolver); err != nil {
		t.Fatalf("SetPlatformModels(): %v", err)
	}
	admin := identity.Principal{SubjectID: "admin-1", Status: identity.UserActive, PlatformRole: identity.PlatformRoleAdmin}

	if _, err := service.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{
		TurnTimeoutMinutes: 15,
		SmartApprovalModel: &workspaceagent.ModelRef{GatewayID: "gw-fast", Model: ""},
		ExpectedRevision:   0,
	}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("empty model err=%v, want ErrInvalid", err)
	}
	if _, err := service.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{
		TurnTimeoutMinutes: 15,
		SmartApprovalModel: &workspaceagent.ModelRef{GatewayID: "missing", Model: "haiku"},
		ExpectedRevision:   0,
	}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("unknown gateway err=%v, want ErrInvalid", err)
	}
	if _, err := service.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{
		TurnTimeoutMinutes: 15,
		SmartApprovalModel: &workspaceagent.ModelRef{GatewayID: "gw-bad", Model: "unsupported"},
		ExpectedRevision:   0,
	}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("unsupported protocol err=%v, want ErrInvalid", err)
	}

	saved, err := service.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{
		TurnTimeoutMinutes: 20,
		SmartApprovalModel: &workspaceagent.ModelRef{GatewayID: "gw-fast", Model: "haiku"},
		ExpectedRevision:   0,
	})
	if err != nil || saved.SmartApprovalModel == nil || saved.SmartApprovalModel.GatewayID != "gw-fast" || saved.SmartApprovalModel.Model != "haiku" {
		t.Fatalf("Save smartApprovalModel = %+v, err=%v", saved, err)
	}

	effective, err := service.EffectiveSmartApprovalModel(t.Context())
	if err != nil || effective == nil {
		t.Fatalf("EffectiveSmartApprovalModel() = (%+v, %v)", effective, err)
	}
	if effective.Protocol != string(runnerv1.ModelProtocolAnthropicMessages) || effective.BaseURL != "https://gateway.example.test" || effective.APIKey != "platform-fast-secret" || effective.ModelID != "claude-haiku-4-5" {
		t.Fatalf("effective smart approval model = %+v", effective)
	}

	// Resolution failure gracefully falls back to nil instead of blocking turns.
	if err := service.SetPlatformModels(fakeSmartApprovalGatewayResolver{err: errors.New("credential removed")}); err != nil {
		t.Fatalf("SetPlatformModels(fallback): %v", err)
	}
	fallback, err := service.EffectiveSmartApprovalModel(t.Context())
	if err != nil || fallback != nil {
		t.Fatalf("fallback EffectiveSmartApprovalModel() = (%+v, %v), want (nil, nil)", fallback, err)
	}

	// Clearing smartApprovalModel restores default follow-session behavior.
	cleared, err := service.Save(t.Context(), admin, workspaceagent.SaveRuntimeSettingsRequest{
		TurnTimeoutMinutes: 20,
		SmartApprovalModel: nil,
		ExpectedRevision:   1,
	})
	if err != nil || cleared.SmartApprovalModel != nil || cleared.Revision != 2 {
		t.Fatalf("cleared Save = %+v, err=%v", cleared, err)
	}
}
