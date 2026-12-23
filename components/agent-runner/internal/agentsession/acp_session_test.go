package agentsession

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/dshconfig"
	acp "github.com/coder/acp-go-sdk"
)

func TestResumeOnlyAgentCanQuiesceWithoutLosingConversation(t *testing.T) {
	t.Parallel()
	native := &runtime{exited: make(chan struct{}), session: resumeSession{allowed: true}}
	if native.prepareWorkspaceEdit() != nil {
		t.Fatal("resume-only runtime was treated as unrecoverable")
	}
	if _, err := harness.RestoreACP(t.Context(), nil, acp.AgentCapabilities{}, "persisted", t.TempDir(), nil); err == nil {
		t.Fatal("unsupported restore created a replacement session")
	}
	if agentruntime.ModelValue("deepseek", "model") != dshconfig.ModelValue("model") || agentruntime.ModelValue("pi", "model") != "model" {
		t.Fatal("runtime model identities were mixed")
	}
}

type resumeSession struct {
	port.Session
	allowed bool
}

func (s resumeSession) CanResume() bool { return s.allowed }
