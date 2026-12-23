package remotetask

import (
	"context"
	"errors"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
)

func TestCreateTaskValidatesFlowInputsBeforeSandboxOrRunnerSideEffects(t *testing.T) {
	provider := &fakeProvider{}
	validatorCalls := 0
	manager := &Manager{authorizeCreation: allowTaskCreationForTest, modelPolicies: allowTaskModelsForTest{},
		provider: provider,
		validateFlowInputs: func(_ context.Context, request CreateRequest) error {
			validatorCalls++
			if request.FlowID != "published-flow" || request.FlowVersion != "1.2.3" {
				t.Fatalf("validator request = %#v", request)
			}
			return &flowregistry.InputValidationError{Input: "confirmed", Expected: "boolean", Reason: "value must be true or false"}
		},
	}
	_, err := manager.createTask(t.Context(), CreateRequest{
		CreatedByUserID: "user-a", WorkspaceID: "workspace-a", Title: "invalid input",
		FlowID: "published-flow", FlowVersion: "1.2.3", Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main",
		FlowInputs: map[string]string{"confirmed": "yes"},
	})
	var validationErr *flowregistry.InputValidationError
	if !errors.Is(err, executioncore.ErrInvalidIntent) || !errors.As(err, &validationErr) || validationErr.Input != "confirmed" || validationErr.Expected != "boolean" {
		t.Fatalf("createTask() error = %#v, want actionable invalid Flow input", err)
	}
	if validatorCalls != 1 || provider.createCount != 0 {
		t.Fatalf("invalid input side effects: validator calls=%d Sandbox creates=%d", validatorCalls, provider.createCount)
	}
}
