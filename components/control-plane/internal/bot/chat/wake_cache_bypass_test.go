package workspaceagent_test

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
)

func TestShouldBypassSandboxWakeCache(t *testing.T) {
	t.Parallel()

	if workspaceagent.ShouldBypassSandboxWakeCache(func(string) (string, bool) { return "", false }) {
		t.Fatal("default must keep legacy wake cache until PG cutover flag is enabled")
	}
	if !workspaceagent.ShouldBypassSandboxWakeCache(func(string) (string, bool) { return "true", true }) {
		t.Fatal("expected bypass true when FUSION_CONVERSATION_PG_AUTHORITY=true")
	}
	if workspaceagent.ShouldBypassSandboxWakeCache(func(string) (string, bool) { return "false", true }) {
		t.Fatal("expected bypass false when FUSION_CONVERSATION_PG_AUTHORITY=false")
	}
}
