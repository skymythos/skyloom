package workspaceagent_test

import (
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

// 原问题发生在原生 CLI 只能看到 recall；通过真实 MCP 和真实知识服务验证完整文档合同。
func TestKnowledgeToolsMCPCreatePublishedDocumentInOneSave(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	_, prompt, closeBridge, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeBridge)
	if !strings.Contains(prompt, "主动沉淀") || !strings.Contains(prompt, "保存即发布") {
		t.Fatal("缺少主动沉淀与保存即发布策略")
	}
	session, err := platformmcp.NewSession(t.Context(), f.run.TurnID, f.run.WorkspaceID, f.bridge.tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	listed, err := session.CallTool(t.Context(), "knowledge_bases_list__v1", knowledgeArguments(t, map[string]any{"query": "common tools"}))
	if err != nil || !strings.Contains(string(listed), f.base.ID) {
		t.Fatalf("空知识库不可发现: %s, %v", listed, err)
	}
	saved, err := session.CallTool(t.Context(), "knowledge_document_save__v1", knowledgeArguments(t, knowledgeSaveInput(f)))
	if err != nil {
		t.Fatal(err)
	}
	document := knowledgeDocument(t, knowledgeOutput(t, saved))
	if document["revision"] != float64(1) || document["currentRevisionId"] == "" || f.backend.indexes != 1 || knowledgeOutput(t, saved)["searchable"] != true {
		t.Fatalf("单次保存未发布并提交索引: %#v, indexes=%d", document, f.backend.indexes)
	}
	read, err := session.CallTool(t.Context(), "knowledge_document_get__v1", knowledgeArguments(t, map[string]any{"knowledgeBaseId": f.base.ID, "documentId": document["id"]}))
	if err != nil {
		t.Fatal(err)
	}
	content := knowledgeDocument(t, knowledgeOutput(t, read))["content"].(string)
	if !strings.Contains(content, "conversation:"+f.lease.Turn.ConversationID+"/turn:"+f.lease.Turn.ID) {
		t.Fatalf("保存正文缺少可信的当前聊天来源: %s", content)
	}
}

func TestKnowledgeToolsUseAllHumanRuntimeEntrypoints(t *testing.T) {
	for _, entry := range []string{"native", "development", "runtime"} {
		t.Run(entry, func(t *testing.T) {
			f := newKnowledgeToolsFixture(t)
			tools, prompt := discoveryEntryTools(t, f.discoveryFixture, t.Context(), entry)
			if !strings.Contains(prompt, "knowledge_document_save__v1") || len(tools) < 5 {
				t.Fatalf("%s 丢失知识工具: %d, %s", entry, len(tools), prompt)
			}
			for _, tool := range tools {
				definition := tool.Definition()
				if strings.Contains(definition.Name, "save") || strings.Contains(definition.Name, "publish") {
					if definition.Kind != agentruntime.RuntimeToolCommand {
						t.Fatal("写工具被标记成只读查询")
					}
				}
				if entry == "native" && (strings.Contains(definition.Name, "save_draft") || strings.Contains(definition.Name, "publish")) {
					t.Fatalf("native 暴露旧发布工具: %s", definition.Name)
				}
			}
			output := knowledgeCall(t, f, tools, "knowledge_bases_list__v1", map[string]any{})
			if output["status"] != "ok" || output["count"] != float64(1) {
				t.Fatalf("知识查询失败: %#v", output)
			}
		})
	}
}

func TestKnowledgeSaveUpdateRejectsStaleVersionAndDuplicatePath(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
	input := knowledgeSaveInput(f)
	document := knowledgeDocument(t, knowledgeCall(t, f, tools, "knowledge_document_save__v1", input))
	duplicate := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
	if duplicate["code"] != "knowledge.conflict" || f.backend.stores != 1 || f.backend.indexes != 1 {
		t.Fatalf("同路径重试未被拒绝或额外写入: %#v stores=%d indexes=%d", duplicate, f.backend.stores, f.backend.indexes)
	}
	input["documentId"], input["expectedRevision"] = document["id"], 1
	input["content"] = "# 新版方案"
	updated := knowledgeDocument(t, knowledgeCall(t, f, tools, "knowledge_document_save__v1", input))
	if updated["revision"] != float64(2) || f.backend.indexes != 2 {
		t.Fatalf("更新没有发布新版本: %#v indexes=%d", updated, f.backend.indexes)
	}
	stale := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
	if stale["code"] != "knowledge.revision_conflict" || f.backend.stores != 2 || f.backend.indexes != 2 {
		t.Fatalf("旧版本覆盖成功: %#v", stale)
	}
	read := knowledgeCall(t, f, tools, "knowledge_document_get__v1", map[string]any{"knowledgeBaseId": f.base.ID, "documentId": document["id"]})
	if !strings.Contains(knowledgeDocument(t, read)["content"].(string), input["content"].(string)) {
		t.Fatalf("新保存内容被覆盖: %#v", read)
	}
}

func TestKnowledgePublishRejectsStaleVersionAndReportsPendingIndex(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	f.backend.status = "indexing"
	tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
	input := knowledgeSaveInput(f)
	saved := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
	document := knowledgeDocument(t, saved)
	if document["indexStatus"] != "processing" || saved["searchable"] != false || f.backend.indexes != 1 {
		t.Fatalf("在途保存状态错误: %#v indexes=%d", document, f.backend.indexes)
	}
	input["documentId"], input["expectedRevision"] = document["id"], 1
	input["content"] = "# while pending"
	conflict := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
	if conflict["code"] != "knowledge.revision_conflict" || f.backend.indexes != 1 {
		t.Fatalf("索引处理中更新仍写入: %#v indexes=%d", conflict, f.backend.indexes)
	}
	read := knowledgeCall(t, f, tools, "knowledge_document_get__v1", map[string]any{"knowledgeBaseId": f.base.ID, "documentId": document["id"]})
	if knowledgeDocument(t, read)["indexStatus"] != "processing" {
		t.Fatalf("没有暴露真实索引状态: %#v", read)
	}
}

func TestKnowledgeDocumentsListAndGetPreserveVersionAndBoundedContent(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
	input := knowledgeSaveInput(f)
	input["content"] = strings.Repeat("汉", 6000)
	document := knowledgeDocument(t, knowledgeCall(t, f, tools, "knowledge_document_save__v1", input))
	listed := knowledgeCall(t, f, tools, "knowledge_documents_list__v1", map[string]any{"knowledgeBaseId": f.base.ID, "query": "EASY-FILEBEAT"})
	if listed["count"] != float64(1) || len(listed["items"].([]any)) != 1 {
		t.Fatalf("文档路径查询失败: %#v", listed)
	}
	read := knowledgeCall(t, f, tools, "knowledge_document_get__v1", map[string]any{"knowledgeBaseId": f.base.ID, "documentId": document["id"]})
	preview := knowledgeDocument(t, read)["content"].(string)
	if read["contentTruncated"] != true || len(preview) > 16<<10 || !strings.HasSuffix(preview, "汉") {
		t.Fatalf("预览未有界或截断字符: %d, %#v", len(preview), read["contentTruncated"])
	}
}

func TestKnowledgeMemberCanEditOthersDocumentButViewerRemainsReadOnly(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
	// 同工作区普通成员可编辑管理员保存的文档；降为 Viewer 后只读。
	owner := knowledge.Principal{SubjectID: "user-admin", WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, OrganizationIDs: []string{"org-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	base, err := f.service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "Shared Tools"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Path: "forbidden.md", Title: "优化方案", Content: "# 优化方案\n先验证 Reader 行拼接。"})
	if err != nil {
		t.Fatal(err)
	}
	f.principal.PlatformRole = iam.PlatformRoleMember
	f.principal.Memberships[0].Role = iam.WorkspaceMember
	f.principals.principal = f.principal
	tools, _ = discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
	input := knowledgeSaveInput(f)
	input["knowledgeBaseId"] = base.ID
	saved := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
	savedDocument := knowledgeDocument(t, saved)
	read := knowledgeCall(t, f, tools, "knowledge_document_get__v1", map[string]any{"knowledgeBaseId": base.ID, "documentId": savedDocument["id"]})
	if saved["status"] != "ok" || read["status"] != "ok" || f.backend.stores != 2 {
		t.Fatalf("成员无法编辑工作区文档: %#v, %#v", saved, read)
	}
	if detail := knowledgeDocument(t, read); detail["createdBy"] != f.principal.SubjectID || detail["canManage"] != true || detail["canDelete"] != false {
		t.Fatalf("共享编辑权限与创建者投影: %#v", detail)
	}
	f.principal.Memberships[0].Role = iam.WorkspaceViewer
	f.principals.principal = f.principal
	tools, _ = discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
	input["documentId"], input["expectedRevision"] = savedDocument["id"], 1
	forbidden := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
	read = knowledgeCall(t, f, tools, "knowledge_document_get__v1", map[string]any{"knowledgeBaseId": base.ID, "documentId": savedDocument["id"]})
	if forbidden["code"] != "knowledge.forbidden" || read["status"] != "ok" || f.backend.stores != 2 {
		t.Fatalf("Viewer 写权限或已保存文档可读性错误: %#v, %#v", forbidden, read)
	}
	if detail := knowledgeDocument(t, read); detail["canManage"] != false || detail["canDelete"] != false {
		t.Fatalf("Viewer 获得写入或删除权限: %#v", detail)
	}
	actor := workspaceagent.KnowledgeToolPrincipal(f.principal, "workspace-a")
	visible, err := f.service.ListWorkspaceDocuments(t.Context(), actor, base.ID)
	if err != nil || len(visible) != 2 {
		t.Fatalf("已保存文档对成员不可见: %#v, %v", visible, err)
	}
}
