package application

import (
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 用真实装配验证知识服务进入生产 Worker，避免工具只在测试配置中可用。
func TestAssembleCollaborationInstallsKnowledgeDocumentTools(t *testing.T) {
	setSmokeEnvironment(t)
	st := smokeCollaboration(t)
	defer closeWithin(t, st.life, 30*time.Second)
	config := newWorkspaceAgentWorkerConfig(st.rt.foundation, st.rt.services, st.c)
	if config.KnowledgeTools == nil {
		t.Fatal("生产 Worker 缺少知识文档端口")
	}
	principal := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	tools, prompt, err := config.KnowledgeTools.ResolveKnowledgeTools(t.Context(), principal, workspaceagent.Turn{ID: "turn", WorkspaceID: "workspace", UserID: "user"})
	if err != nil || len(tools) != 4 || !strings.Contains(prompt, "保存即发布") {
		t.Fatalf("生产知识工具不可装配: %d, %q, %v", len(tools), prompt, err)
	}
}
