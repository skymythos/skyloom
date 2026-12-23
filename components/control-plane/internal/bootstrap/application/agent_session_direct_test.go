package application

import (
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestAgentSessionModelConfigurationUsesDirectGateway(t *testing.T) {
	t.Parallel()
	models := newAgentSessionModels()
	input := native.Model{Protocol: "openai-responses", ProviderID: "openai", BaseURL: "https://gateway.example/v1", APIKey: "user-key", ModelID: "frozen-model", Identity: "frozen-identity"}
	got, closeModel, err := models.Open(t.Context(), "workspace", "conversation", "turn", input)
	if err != nil {
		t.Fatal(err)
	}
	defer closeModel()
	if !got.Equal(input) {
		t.Fatal("Sandbox model configuration was rewritten to a Control Plane proxy instead of the selected Gateway")
	}
}
