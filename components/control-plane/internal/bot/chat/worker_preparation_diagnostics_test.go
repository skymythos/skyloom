package workspaceagent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type preparationMustNotRunRuntime struct{ t *testing.T }

func (r preparationMustNotRunRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	r.t.Fatal("runtime called during preparation failure")
	return agentruntime.RuntimeResult{}, nil
}

func (r preparationFailureTools) ResolveKnowledgeTools(ctx context.Context, principal identity.Principal, turn workspaceagent.Turn) ([]agentruntime.RuntimeTool, string, error) {
	return r.ResolveProjectTools(ctx, principal, turn)
}

type preparationFailureTools struct{ preparation bool }

func (r preparationFailureTools) ResolveProjectTools(context.Context, identity.Principal, workspaceagent.Turn) ([]agentruntime.RuntimeTool, string, error) {
	if r.preparation {
		return nil, "", fmt.Errorf("secret preparation")
	}
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{workspaceagent.ProposalRuntimeToolDefinition()}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) { return nil, nil }))
	return tools, "", err
}

func TestWorkerPreparationDiagnosticsSurviveDurableTurn(t *testing.T) {
	for _, tc := range []struct {
		name        string
		preparation bool
		want        string
	}{
		{"base tools", true, "运行工具准备失败，请检查会话工具配置后重试。"},
		{"final tools", false, "运行工具装配失败，请检查工具定义与名称冲突后重试。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := chattest.NewMemoryRepository()
			service, _ := workspaceagent.New(repo)
			worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repo, Runtime: preparationMustNotRunRuntime{t: t}, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "test"}}, ProjectTools: preparationFailureTools{preparation: tc.preparation}, KnowledgeTools: preparationFailureTools{preparation: tc.preparation}, WorkerID: "diagnostics", LeaseTTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "help", IdempotencyKey: "diagnostics", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = worker.ProcessOne(t.Context()); err != nil {
				t.Fatal(err)
			}
			detail, err := repo.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
			if err != nil {
				t.Fatal(err)
			}
			turn := detail.Turns[0]
			if turn.Status != workspaceagent.TurnFailed || turn.FailureMessage != tc.want {
				t.Fatalf("status=%s message=%q, want %q", turn.Status, turn.FailureMessage, tc.want)
			}
			var data struct {
				Presentation agentruntime.RuntimePresentation `json:"presentation"`
			}
			event := detail.Events[len(detail.Events)-1]
			if err = json.Unmarshal(event.Data, &data); err != nil {
				t.Fatal(err)
			}
			if data.Presentation.FailureStage != "runtime_setup" || data.Presentation.FailureReason == "" {
				t.Fatalf("missing preparation diagnostics: %+v", data.Presentation)
			}

			if strings.Contains(string(event.Data), "secret") || strings.Contains(turn.FailureMessage, "secret") || strings.Contains(string(event.Data), "do-not-persist") || strings.Contains(turn.FailureMessage, "do-not-persist") {
				t.Fatal("raw error leaked")
			}
		})
	}
}

func TestHistoryPreparationFailureHasDistinctReason(t *testing.T) {
	_, _, err := workspaceagent.RuntimeContextAndTools(workspaceagent.ConversationDetail{}, "missing-message", 1000, workspaceagent.TurnRuntimeTools{})
	if err == nil || workspaceagent.PreparationFailureReason(err) != "history_failed" {
		t.Fatalf("history failure misclassified: %v", err)
	}
}
