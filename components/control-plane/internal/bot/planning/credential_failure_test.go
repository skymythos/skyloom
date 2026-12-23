package flowplanner

import (
	"context"
	"errors"
	"testing"

	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestPlanningPreservesMissingCredentialReasonWithoutStartingModel(t *testing.T) {
	factory := &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}
	models := PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
		return modelconfig.FrozenModel{}, llmgateway.ErrSecretUnavailable
	})
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtimeAgentRuntime{}, Models: models, ToolSessions: factory})
	if err != nil {
		t.Fatal(err)
	}
	_, err = agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if !errors.Is(err, ErrPlanningFailed) || !errors.Is(err, llmgateway.ErrSecretUnavailable) || factory.calls != 0 {
		t.Fatalf("planning masked credential failure or started tools: %v calls=%d", err, factory.calls)
	}
}
