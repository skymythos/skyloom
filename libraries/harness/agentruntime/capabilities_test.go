package agentruntime_test

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func TestRuntimeCapabilities(t *testing.T) {
	t.Parallel()

	if !agentruntime.SupportsPersonalSubscription("pi") || !agentruntime.SupportsPersonalSubscription("codex") {
		t.Fatal("expected pi and codex to support personal subscriptions")
	}
	if agentruntime.SupportsPersonalSubscription("claude") {
		t.Fatal("did not expect claude to support personal subscriptions")
	}
	if !agentruntime.SupportsPersonalChat("pi") || agentruntime.SupportsPersonalChat("codex") {
		t.Fatal("expected only pi for personal chat")
	}
	if !agentruntime.SupportsActiveTurnInput("pi") || agentruntime.SupportsActiveTurnInput("claude") {
		t.Fatal("expected only pi for active turn steering input")
	}
	if !agentruntime.UsesPrefixedMCPToolNames("pi") || agentruntime.UsesPrefixedMCPToolNames("claude") {
		t.Fatal("expected only pi to use prefixed MCP tool names")
	}
	for _, runtimeID := range []string{"pi", "deepseek", "qwen"} {
		if !agentruntime.SupportsCrossProtocolHandoff(runtimeID) {
			t.Fatalf("expected %s to support cross-protocol handoff", runtimeID)
		}
	}
	for _, runtimeID := range []string{"codex", "claude"} {
		if agentruntime.SupportsCrossProtocolHandoff(runtimeID) {
			t.Fatalf("did not expect %s to support cross-protocol handoff", runtimeID)
		}
	}
	for _, runtimeID := range []string{"pi", "codex", "claude", "deepseek", "qwen"} {
		if agentruntime.SupportsSkillsOverMCP(runtimeID) {
			t.Fatalf("expected %s to fall back to skill archive materialization until upstream SEP-2640 support lands", runtimeID)
		}
	}
}
