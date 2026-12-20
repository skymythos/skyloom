package acpbot

import (
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

func TestConnectionFingerprintChangesWhenInputModalitiesChange(t *testing.T) {
	base := agentbotv1.Model{
		Protocol: "openai-responses",
		BaseURL:  "https://gateway.invalid/v1",
		APIKey:   "fixture-secret",
		ModelID:  "kimi-k2.5",
		Capabilities: modelv1.Capabilities{
			ContextWindowTokens: 128000,
			MaxOutputTokens:     8192,
			InputModalities:     []string{"text"},
		},
	}
	withImage := base
	withImage.InputModalities = []string{"text", "image"}

	for _, runtimeID := range []string{"pi", "codex", "deepseek", "qwen"} {
		fpText := connectionFingerprint(runtimeID, base, nil, nil)
		fpImage := connectionFingerprint(runtimeID, withImage, nil, nil)
		if fpText == fpImage {
			t.Fatalf("%s fingerprint did not change when inputModalities changed", runtimeID)
		}
	}
}
