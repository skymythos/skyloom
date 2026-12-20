package acpdriver

import (
	"strings"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
)

func TestDriverKeepsPerNodeProtocolAndModelLock(t *testing.T) {
	base := model.Resolved{GatewayID: "gateway", Model: "coding", ProviderID: "provider", ModelID: "model", Protocol: "openai-responses", BaseURL: "https://gateway.example/v1"}
	stage := base
	stage.Protocol, stage.BaseURL = "anthropic-messages", "https://gateway.example"
	models := map[string]model.Resolved{"review": stage}
	driver, err := New(Config{Model: base, WorkNodeModels: models, Adapters: map[string]Adapter{"claude": {RuntimeID: "claude", Version: "1", Command: []string{"claude"}}}})
	if err != nil {
		t.Fatal(err)
	}
	models["review"] = base
	resolved := driver.workNodeModel("review")
	if resolved.Protocol != stage.Protocol || driver.workNodeModel("legacy").Protocol != base.Protocol {
		t.Fatal("node protocol changed after caller mutated configuration")
	}
	if env := strings.Join(driver.environmentForWorkNode("claude", "review"), "\n"); !strings.Contains(env, "ANTHROPIC_BASE_URL=https://gateway.example\n") {
		t.Fatal("node inherited the task default endpoint")
	}
	request := dagrun.StageRequest{Model: dagrun.ModelSelection{GatewayID: "gateway", Profile: "coding", ProviderID: "provider", ModelID: "model", Protocol: "anthropic-messages"}}
	if err := enforceModelLock(request, resolved); err != nil {
		t.Fatal(err)
	}
	request.Model.Protocol = "openai-responses"
	if err := enforceModelLock(request, resolved); err == nil {
		t.Fatal("node changed its frozen protocol")
	}
}
