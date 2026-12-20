package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type runtimeCatalogModelStub struct {
	workerModelResolver
	byRuntime map[string]workspaceagent.AvailableModels
	errByRT   map[string]error
}

func (s *runtimeCatalogModelStub) ListAvailableModels(_ context.Context, conversationType workspaceagent.ConversationType, runtimeID string) (workspaceagent.AvailableModels, error) {
	if conversationType != workspaceagent.ConversationTypeAgentSession {
		return workspaceagent.AvailableModels{}, workspaceagent.ErrInvalid
	}
	if err := s.errByRT[runtimeID]; err != nil {
		return workspaceagent.AvailableModels{}, err
	}
	return s.byRuntime[runtimeID], nil
}

func newRuntimeCatalogFixture(t *testing.T, models workspaceagent.ModelResolver) *threadToolFixture {
	t.Helper()
	f := newThreadToolFixture(t)
	service, _ := workspaceagent.New(f.repo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, err := workspaceagent.NewApplication(service, contexts, models)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = app.SetInstructionResolver(&mutableInstructionResolver{content: "个人设置"})
	f.app = app
	return f
}

func TestProjectRuntimeCatalogReturnsAllAndSingleRuntimeAndHandlesUnavailable(t *testing.T) {
	claudeDefault := workspaceagent.ModelRef{GatewayID: "gw-a", Model: "claude-sonnet"}
	codexDefault := workspaceagent.ModelRef{GatewayID: "gw-b", Model: "gpt-codex"}
	stub := &runtimeCatalogModelStub{
		byRuntime: map[string]workspaceagent.AvailableModels{
			"claude": {
				DefaultModelRef: &claudeDefault,
				Models:          []workspaceagent.AvailableModel{{ModelRef: claudeDefault, DisplayName: "Claude Sonnet", ModelID: "claude-sonnet-id"}},
			},
			"codex": {
				DefaultModelRef: &codexDefault,
				Models:          []workspaceagent.AvailableModel{{ModelRef: codexDefault, DisplayName: "GPT Codex", ModelID: "gpt-codex-id"}},
			},
			"pi": {Models: []workspaceagent.AvailableModel{}},
		},
		errByRT: map[string]error{
			"deepseek": workspaceagent.ErrPersonalCredentialUnavailable,
		},
	}
	f := newRuntimeCatalogFixture(t, stub)
	raw, err := f.call(t, "project_runtime_catalog__v1", `{}`, "catalog-all")
	if err != nil {
		t.Fatal(err)
	}
	var all workspaceagent.ProjectRuntimeCatalogResult
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Runtimes) != 5 {
		t.Fatalf("expected 5 runtimes, got %d: %s", len(all.Runtimes), raw)
	}
	gotOrder := []string{all.Runtimes[0].RuntimeID, all.Runtimes[1].RuntimeID, all.Runtimes[2].RuntimeID, all.Runtimes[3].RuntimeID, all.Runtimes[4].RuntimeID}
	if !slices.Equal(gotOrder, []string{"pi", "claude", "codex", "deepseek", "qwen"}) {
		t.Fatalf("unexpected runtime order: %v", gotOrder)
	}
	byID := map[string]workspaceagent.ProjectRuntimeCatalogEntry{}
	for _, entry := range all.Runtimes {
		byID[entry.RuntimeID] = entry
	}
	if byID["pi"].Available || byID["pi"].Models == nil || len(byID["pi"].Models) != 0 {
		t.Fatalf("pi should be unavailable with empty slice: %+v", byID["pi"])
	}
	if byID["deepseek"].Available || byID["deepseek"].Models == nil || len(byID["deepseek"].Models) != 0 {
		t.Fatalf("deepseek credential error should be unavailable with empty slice: %+v", byID["deepseek"])
	}
	if !byID["claude"].Available || byID["claude"].DefaultModelRef == nil || *byID["claude"].DefaultModelRef != claudeDefault || len(byID["claude"].Models) != 1 {
		t.Fatalf("claude entry mismatch: %+v", byID["claude"])
	}
	if !byID["codex"].Available || byID["codex"].DefaultModelRef == nil || *byID["codex"].DefaultModelRef != codexDefault || len(byID["codex"].Models) != 1 {
		t.Fatalf("codex entry mismatch: %+v", byID["codex"])
	}
	var rawDecoded struct {
		Runtimes []map[string]json.RawMessage `json:"runtimes"`
	}
	if err := json.Unmarshal(raw, &rawDecoded); err != nil || string(rawDecoded.Runtimes[0]["models"]) != "[]" || string(rawDecoded.Runtimes[3]["models"]) != "[]" {
		t.Fatalf("unavailable runtimes must serialize empty models array, got %s", raw)
	}
	// Query single runtimeId
	singleRaw, err := f.call(t, "project_runtime_catalog__v1", `{"runtimeId":"claude"}`, "catalog-single")
	if err != nil {
		t.Fatal(err)
	}
	var single workspaceagent.ProjectRuntimeCatalogResult
	if err := json.Unmarshal(singleRaw, &single); err != nil {
		t.Fatal(err)
	}
	if len(single.Runtimes) != 1 || single.Runtimes[0].RuntimeID != "claude" || !single.Runtimes[0].Available {
		t.Fatalf("single runtime result mismatch: %s", singleRaw)
	}
}

func TestProjectRuntimeCatalogAllowedInPlanAndConfirmEachAndRejectsBadArgs(t *testing.T) {
	stub := &runtimeCatalogModelStub{byRuntime: map[string]workspaceagent.AvailableModels{}}
	for _, mode := range []workspaceagent.WorkMode{workspaceagent.WorkModePlan, workspaceagent.WorkModeDefault} {
		f := newRuntimeCatalogFixture(t, stub)
		f.turn.WorkMode = mode
		if mode == workspaceagent.WorkModeDefault {
			_, _ = f.repo.UpdateConversationActionMode(t.Context(), "user-a", "workspace-a", "main", workspaceagent.ActionModeConfirmEach, 1)
		}
		if _, err := f.call(t, "project_runtime_catalog__v1", `{}`, "read-"+string(mode)); err != nil {
			t.Fatalf("read-only catalog blocked in %s: %v", mode, err)
		}
	}
	f := newRuntimeCatalogFixture(t, stub)
	for _, bad := range []string{`{"runtimeId":"unknown"}`, `{"extra":"field"}`} {
		if _, err := f.call(t, "project_runtime_catalog__v1", bad, "bad-"+bad); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
			t.Fatalf("bad args %s expected schema error, got %v", bad, err)
		}
	}
	// Propagates authorization error when principal loses workspace access
	f.principal = iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"other-workspace"}}
	if _, err := f.call(t, "project_runtime_catalog__v1", `{}`, "forbidden"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for foreign workspace, got %v", err)
	}
	// Confirm non-coordinator thread does not receive project_runtime_catalog__v1
	f2 := newRuntimeCatalogFixture(t, stub)
	f2.turn.ConversationID = "thread-a"
	f2.repo.thread.State = api.ThreadActive
	tools, _, err := f2.app.ProjectThreadToolsForTest(t.Context(), f2.principal, f2.turn)
	if err != nil || len(tools) != 0 {
		t.Fatalf("non-coordinator received project thread tools: %v %v", tools, err)
	}
	// Cover empty raw arguments, foreign workspaceId, invalid runtimeId, and context cancellation
	if runtimes, parseErr := workspaceagent.ParseProjectRuntimeCatalogRuntimes(nil, "workspace-a"); parseErr != nil || len(runtimes) != 5 {
		t.Fatalf("empty raw args failed: %v %v", runtimes, parseErr)
	}
	if _, parseErr := workspaceagent.ParseProjectRuntimeCatalogRuntimes(json.RawMessage(`{"workspaceId":"other"}`), "workspace-a"); !errors.Is(parseErr, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign workspaceId expected ErrForbidden, got %v", parseErr)
	}
	if _, parseErr := workspaceagent.ParseProjectRuntimeCatalogRuntimes(json.RawMessage(`{"runtimeId":"unknown"}`), "workspace-a"); !errors.Is(parseErr, workspaceagent.ErrInvalid) {
		t.Fatalf("unknown runtimeId expected ErrInvalid, got %v", parseErr)
	}
	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, callErr := f2.app.ProjectRuntimeCatalogToolForTest(cancelledCtx, f.principal, f.turn, json.RawMessage(`{}`)); !errors.Is(callErr, context.Canceled) {
		t.Fatalf("cancelled context expected context.Canceled, got %v", callErr)
	}
}
