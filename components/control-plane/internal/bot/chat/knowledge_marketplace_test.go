package workspaceagent_test

import (
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

// 市场连接没有私人会话受众，不能借使用者身份读取其私人知识库。
func TestMarketplaceKnowledgeOnlyProjectsWorkspaceDocuments(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	private := knowledgeBaseFor(t, f, "user-a", "workspace-a", "org-a", knowledge.KnowledgeScopeSelf)
	resolver := &workspaceagent.KnowledgeTools{Service: f.service}
	ctx := iam.WithPrincipal(t.Context(), f.principal)
	tools, _, err := resolver.ResolveWorkspaceKnowledgeTools(ctx, f.principal, f.lease.Turn)
	if err != nil {
		t.Fatal(err)
	}
	listed := knowledgeCall(t, f, tools, "knowledge_bases_list__v1", map[string]any{})
	if listed["count"] != float64(1) {
		t.Fatal("marketplace exposed private knowledge", listed)
	}
	input := knowledgeSaveInput(f)
	input["knowledgeBaseId"] = private.ID
	denied := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
	if denied["code"] != "knowledge.forbidden" || f.backend.stores != 0 {
		t.Fatal("marketplace wrote private knowledge", denied)
	}
	personal, _, err := resolver.ResolveKnowledgeTools(ctx, f.principal, f.lease.Turn)
	if err != nil {
		t.Fatal(err)
	}
	if got := knowledgeCall(t, f, personal, "knowledge_bases_list__v1", map[string]any{}); got["count"] != float64(2) {
		t.Fatal("existing private conversation behavior changed", got)
	}
}

func TestMarketplaceWorkspaceKnowledgeSavePublishesDirectly(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	ctx := iam.WithPrincipal(t.Context(), f.principal)
	tools, _, err := (&workspaceagent.KnowledgeTools{Service: f.service}).ResolveWorkspaceKnowledgeTools(ctx, f.principal, f.lease.Turn)
	if err != nil {
		t.Fatal(err)
	}
	input := knowledgeSaveInput(f)
	created := knowledgeDocument(t, knowledgeCall(t, f, tools, "knowledge_document_save__v1", input))
	if created["revision"] != float64(1) || created["currentRevisionId"] == "" || f.backend.stores != 1 || f.backend.indexes != 1 {
		t.Fatal("workspace save did not publish and submit the first index", created)
	}
	input["documentId"] = created["id"]
	conflict := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
	if conflict["code"] != "knowledge.revision_conflict" || f.backend.stores != 1 {
		t.Fatal("stale version overwrote content", conflict)
	}
}
