package application

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 运行真实的运行时层和协作层装配，验证生产 Worker 配置获得项目发现工具；不启动后台任务。
func TestAssembleCollaborationInstallsProjectDiscoveryTools(t *testing.T) {
	setSmokeEnvironment(t)
	st := smokeCollaboration(t)
	defer closeWithin(t, st.life, 30*time.Second)
	config := newWorkspaceAgentWorkerConfig(st.rt.foundation, st.rt.services, st.c)
	if config.ProjectTools == nil {
		t.Fatal("生产 Worker 配置缺少项目发现端口")
	}
	principal := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	tools, prompt, err := config.ProjectTools.ResolveProjectTools(t.Context(), principal, workspaceagent.Turn{ID: "turn", WorkspaceID: "workspace", UserID: "user"})
	if err != nil || len(tools) != 2 || !strings.Contains(prompt, "project_lookup__v1") {
		t.Fatalf("生产项目工具不可装配: %q, %d, %v", prompt, len(tools), err)
	}
	for _, tool := range tools {
		var schema any
		if json.Unmarshal(tool.Definition().InputSchema, &schema) != nil {
			t.Fatalf("工具 %s 的输入合同无效", tool.Definition().Name)
		}
	}
}
