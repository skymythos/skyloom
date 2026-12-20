package application

import (
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 最新启动模块必须给生产 Worker 绑定助手委托，同时为独立助手提供诊断与日志工具。
func TestAssembleCollaborationInstallsPlatformAssistantDelegation(t *testing.T) {
	setSmokeEnvironment(t)
	st := smokeCollaboration(t)
	defer closeWithin(t, st.life, 30*time.Second)
	config := newWorkspaceAgentWorkerConfig(st.rt.foundation, st.rt.services, st.c)
	if config.PlatformAssistant != st.c.workspace.application {
		t.Fatal("生产 Worker 没有绑定平台智能助手")
	}
	principal := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	tools, err := config.QueryTools.ResolveForTurn(identity.WithPrincipal(t.Context(), principal), config.ToolAuthorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn", WorkspaceID: "workspace"})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, tool := range tools {
		seen[tool.Definition().Name] = true
	}
	if !seen[workspaceagent.AssistantPageResourceToolName] || !seen[workspaceagent.AssistantTaskLogsToolName] {
		t.Fatalf("独立助手缺少诊断工具: %v", seen)
	}
}
