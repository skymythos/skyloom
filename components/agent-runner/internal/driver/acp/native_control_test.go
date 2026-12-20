package acpdriver

import (
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/cliaccess"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessiongateway"
)

func TestCodexOwnerAndRunnerTokenBoundary(t *testing.T) {
	d := Driver{config: Config{SessionGateway: &sessiongateway.Manager{}, AgentBridge: "/image/bridge", NativeCommands: map[string]string{"codex": "/image/codex"}}}
	if !d.ownerAccess().Enabled("codex") {
		t.Fatal("available owner was not selected")
	}
	parent := []string{"FUSION_RUNNER_TOKEN=parent-private", "KEEP=public", "FUSION_RUNNER_TOKEN=duplicate-private"}
	env := d.nativeControlEnvironment("codex", parent)
	for _, entry := range env {
		if strings.HasPrefix(entry, "FUSION_RUNNER_TOKEN=") && entry != "FUSION_RUNNER_TOKEN=" {
			t.Fatal("parent token leaked")
		}
	}
	if strings.Join(env, ";") != "KEEP=public;FUSION_RUNNER_TOKEN=" || parent[0] != "FUSION_RUNNER_TOKEN=parent-private" || parent[2] != "FUSION_RUNNER_TOKEN=duplicate-private" {
		t.Fatal("control environment changed caller input or lost non-secret entries")
	}
	d.config.SessionGateway = nil
	if d.ownerAccess().Enabled("codex") {
		t.Fatal("owner selected without gateway")
	}
}

func TestSelectedCLIClaudeReloadsSessionWithFreshProcessEnvironment(t *testing.T) {
	d := Driver{config: Config{SessionGateway: &sessiongateway.Manager{}, AgentBridge: "/image/bridge", NativeCommands: map[string]string{"claude": "/image/claude"}}}
	if !d.ownerAccess().Enabled("claude") {
		t.Fatal("unselected owner contract changed")
	}
	d.config.TaskCLI = &cliaccess.Client{ConnectionID: "selected"}
	if d.ownerAccess().Enabled("claude") {
		t.Fatal("old owner process would retain previous Turn lease")
	}
	values := map[string]string{}
	for _, entry := range d.nativeControlEnvironment("claude", []string{"FUSION_CLAUDE_OWNER_SOCKET=/private/old.sock", "CLAUDE_CODE_EXECUTABLE=/image/bridge"}) {
		k, v, _ := strings.Cut(entry, "=")
		values[k] = v
	}
	if values["FUSION_CLAUDE_OWNER_SOCKET"] != "" || values["CLAUDE_CODE_EXECUTABLE"] != "/image/claude" {
		t.Fatal("private owner or stale lease process reused")
	}
}
