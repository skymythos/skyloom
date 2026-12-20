package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type presentationRuntime struct{ failed bool }

func (r presentationRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	result := agentruntime.RuntimeResult{Text: "answer", Presentation: agentruntime.RuntimePresentation{Reasoning: "visible reason", TraceIDs: []string{"trace-123"}}}
	if r.failed {
		result.Presentation.FailureReason = "rate_limited"
		return result, errors.New("provider failed")
	}
	return result, nil
}
func TestWorkerPersistsPresentationOnSuccessAndFailure(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[failed], func(t *testing.T) {
			repository := chattest.NewMemoryRepository()
			service, _ := workspaceagent.New(repository)
			worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: presentationRuntime{failed: failed}, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "test"}}, WorkerID: "presentation", LeaseTTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "help", IdempotencyKey: "presentation", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = worker.ProcessOne(t.Context()); err != nil {
				t.Fatal(err)
			}
			detail, err := repository.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
			if err != nil {
				t.Fatal(err)
			}
			var data struct {
				Presentation agentruntime.RuntimePresentation `json:"presentation"`
			}
			if err = json.Unmarshal(detail.Events[len(detail.Events)-1].Data, &data); err != nil {
				t.Fatal(err)
			}
			if data.Presentation.Reasoning != "visible reason" || len(data.Presentation.TraceIDs) != 1 || data.Presentation.TraceIDs[0] != "trace-123" {
				t.Fatalf("presentation=%#v", data.Presentation)
			}
			if failed && detail.Turns[0].FailureMessage != "模型服务限流，请稍后重试。" {
				t.Fatalf("failureMessage=%q", detail.Turns[0].FailureMessage)
			}
			if failed && data.Presentation.FailureReason != "rate_limited" {
				t.Fatalf("failureReason=%q", data.Presentation.FailureReason)
			}
			for _, message := range detail.Messages {
				if strings.Contains(message.Text, "visible reason") {
					t.Fatal("reasoning entered model history")
				}
			}
		})
	}
}
func TestPresentationBoundsAndDeduplicatesProviderData(t *testing.T) {
	p := agentruntime.RuntimePresentation{}
	p.Append(strings.Repeat("界", 12000), "trace")
	p.Append("more", "trace")
	p.Append("", "bad\nheader")
	if len(p.Reasoning) > 32<<10 || !utf8.ValidString(p.Reasoning) || !p.ReasoningTruncated || len(p.TraceIDs) != 1 {
		t.Fatalf("invalid bounded presentation: bytes=%d traces=%v", len(p.Reasoning), p.TraceIDs)
	}
}
