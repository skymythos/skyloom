package workspaceagent_test

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func businessTools(t *testing.T, tools []agentruntime.RuntimeTool) []agentruntime.RuntimeTool {
	t.Helper()
	var result []agentruntime.RuntimeTool
	count := 0
	for _, tool := range tools {
		if tool.Definition().ProviderName() == "skymythos_ui_present__v1" {
			count++
			continue
		}
		result = append(result, tool)
	}
	if count != 1 {
		t.Fatalf("expected exactly one presentation tool, got %d", count)
	}
	return result
}
