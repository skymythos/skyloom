package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type employeeModelsFixture struct {
	availableRuntime string
	failure          error
	calls            int
}

func (f *employeeModelsFixture) ListAvailableModels(_ context.Context, p iam.Principal, ws string, kind workspaceagent.ConversationType, runtimeID string) (workspaceagent.AvailableModels, error) {
	f.calls++
	if p.SubjectID != "owner" || ws != "ws" || kind != workspaceagent.ConversationTypeAgentSession {
		return workspaceagent.AvailableModels{}, workspaceagent.ErrForbidden
	}
	if _, valid := agentruntime.Lookup(runtimeID); !valid {
		return workspaceagent.AvailableModels{}, workspaceagent.ErrInvalid
	}
	if f.failure != nil {
		return workspaceagent.AvailableModels{}, f.failure
	}
	if runtimeID == f.availableRuntime {
		return workspaceagent.AvailableModels{Models: []workspaceagent.AvailableModel{{DisplayName: "compatible-model"}}}, nil
	}
	return workspaceagent.AvailableModels{}, nil
}

func TestEmployeeRootModelReadinessChecksCompatibleCLIs(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: "owner"}
	for _, runtime := range agentruntime.Catalog() {
		t.Run(runtime.RuntimeID, func(t *testing.T) {
			catalog := &employeeModelsFixture{availableRuntime: runtime.RuntimeID}
			state, err := employeeRootModelReadiness(t.Context(), p, "ws", catalog)
			if err != nil || state.State != employee.Ready || catalog.calls == 0 {
				t.Fatalf("compatible CLI rejected: state=%+v err=%v", state, err)
			}
		})
	}
}

func TestEmployeeRootModelReadinessNoModelAndCatalogFailure(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: "owner"}
	catalog := &employeeModelsFixture{}
	state, err := employeeRootModelReadiness(t.Context(), p, "ws", catalog)
	if err != nil || state.State != employee.Blocked || len(state.Reasons) != 1 || state.Reasons[0] != "model_unavailable" {
		t.Fatalf("missing model marked ready: state=%+v err=%v", state, err)
	}
	failure := errors.New("model catalog unavailable")
	catalog.failure = failure
	if _, err := employeeRootModelReadiness(t.Context(), p, "ws", catalog); !errors.Is(err, failure) {
		t.Fatalf("catalog failure swallowed: %v", err)
	}
}
