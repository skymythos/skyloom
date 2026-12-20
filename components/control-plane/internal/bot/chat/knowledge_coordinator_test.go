package workspaceagent_test

import (
	"context"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type knowledgeCoordinatorTools struct{}

func (knowledgeCoordinatorTools) ResolveProjectTools(context.Context, iam.Principal, workspaceagent.Turn) ([]agentruntime.RuntimeTool, string, error) {
	return nil, "", nil
}

func (knowledgeCoordinatorTools) IsProjectCoordinator(context.Context, iam.Principal, workspaceagent.Turn) (bool, error) {
	return true, nil
}

// 主会话可直接沉淀知识，仍不能借知识保存权限执行文件、命令或任务。
func TestCoordinatorCanSaveKnowledgeThroughAuthorizedSessionTools(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	f.worker.ConfigPtrForTest().ProjectTools = knowledgeCoordinatorTools{}
	tracker := workspaceagent.NewDesignEventTrackerForTest(workspaceagent.TestDesignEventTracker{Repository: f.repo, Lease: f.lease})
	ctx := iam.WithPrincipal(t.Context(), f.principal)
	tools, prompt, err := f.worker.SessionToolsForTest(ctx, f.principal, tracker, workspaceagent.DevelopmentToolProfile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "主动沉淀") || !strings.Contains(prompt, "保存即发布") {
		t.Fatal("协调主会话缺少主动沉淀合同")
	}
	output := knowledgeCall(t, f, tools, "knowledge_document_save__v1", knowledgeSaveInput(f))
	document := knowledgeDocument(t, output)
	if document["revision"] != float64(1) || output["searchable"] != true || f.backend.indexes != 1 {
		t.Fatalf("知识保存未直接生效: %#v", output)
	}
	for _, name := range []string{"fixture_execute__v1", "prepare_workflow__v1", "knowledge_document_save_draft__v1", "knowledge_document_publish__v1"} {
		if workspaceagent.CoordinatorCommand(name) {
			t.Fatalf("知识保存放宽了其它动作: %s", name)
		}
	}
}
