package remotetask

import (
	"testing"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestMixedTaskFreezesEachStageProtocol(t *testing.T) {
	flow := protocolFlow("deepseek", "codex", "pi", "claude")
	model, err := freezeTaskModelProtocol(CreateRequest{ExecutableFlow: flow}, multiProtocolTaskModel())
	if err != nil {
		t.Fatal(err)
	}
	record := validV1PersistedRecord()
	record.Model, record.ModelBaseURL = modelSelection(model), model.BaseURL
	record.Request.ExecutableFlow = flow
	manifest, err := buildExecutionManifest(record)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"anthropic-messages", "openai-responses", "anthropic-messages", "anthropic-messages"} {
		stage := manifest.Spec.Flow.WorkNodes[i]
		if stage.Agent.Runtime.Name != flow.WorkNodes[i].AgentRuntime.Name || stage.Agent.Model.Protocol != want {
			t.Fatalf("stage %s changed runtime or protocol: %#v", stage.ID, stage.Agent)
		}
		if got := stage.Agent.Model.Gateway.Address; got != llmgateway.RuntimeBaseURL(model.BaseURL, runnerv1.ModelProtocol(want)) {
			t.Fatalf("stage %s gateway = %q", stage.ID, got)
		}
	}
}
