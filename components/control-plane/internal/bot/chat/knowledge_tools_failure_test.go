package workspaceagent_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
)

func TestKnowledgeFailuresReturnBusinessCodesWithoutFalseSuccess(t *testing.T) {
	for _, failure := range []string{"missing-base", "unavailable", "blank-title", "blank-path", "content-bytes"} {
		t.Run(failure, func(t *testing.T) {
			f := newKnowledgeToolsFixture(t)
			tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
			input := knowledgeSaveInput(f)
			code := "request.invalid"
			switch failure {
			case "missing-base":
				input["knowledgeBaseId"], code = "missing", "knowledge.not_found"
			case "unavailable":
				f.backend.err, code = knowledge.ErrBackendUnavailable, "knowledge.backend_unavailable"
			case "blank-title":
				input["title"] = " "
			case "blank-path":
				input["path"] = " "
			case "content-bytes":
				input["content"] = strings.Repeat("汉", 50000)
			}
			output := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
			if output["status"] != "error" || output["code"] != code || f.backend.stores != 0 {
				t.Fatalf("失败被当成成功: %#v", output)
			}
		})
	}
}

func TestKnowledgeMissingRuntimeIsReportedBeforeAnySourceWrite(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	repository := knowledgetest.NewMemoryRepository()
	if err := repository.CreateKnowledgeBase(t.Context(), f.base); err != nil {
		t.Fatal(err)
	}
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: f.backend, Cipher: knowledgeToolsCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	f.worker.ConfigPtrForTest().KnowledgeTools = &workspaceagent.KnowledgeTools{Service: service}
	tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
	output := knowledgeCall(t, f, tools, "knowledge_document_save__v1", knowledgeSaveInput(f))
	if output["status"] != "error" || output["code"] != "knowledge.runtime_not_configured" || f.backend.stores != 0 {
		t.Fatalf("配置缺失未在写入前拒绝: %#v", output)
	}
}

func TestKnowledgeUnknownDependencyErrorsAndCancellationDoNotLeakDetails(t *testing.T) {
	for _, dependencyErr := range []error{errors.New("private storage credential"), context.Canceled, context.DeadlineExceeded} {
		f := newKnowledgeToolsFixture(t)
		f.backend.err = dependencyErr
		tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
		call := discoveryCall(f.discoveryFixture, "knowledge_document_save__v1", knowledgeArguments(t, knowledgeSaveInput(f)))
		output, err := localTool(tools, call.Name).Execute(t.Context(), call)
		if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || len(output) != 0 || strings.Contains(err.Error(), "credential") || f.backend.stores != 0 {
			t.Fatalf("依赖错误泄漏或被吞掉: %s, %v", output, err)
		}
	}
}

func TestKnowledgeIndexSubmissionFailureReturnsSavedDocumentWithoutClaimingSearchable(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
	f.backend.publishErr = knowledge.ErrBackendUnavailable
	output := knowledgeCall(t, f, tools, "knowledge_document_save__v1", knowledgeSaveInput(f))
	document := knowledgeDocument(t, output)
	if output["searchable"] != false || document["revision"] != float64(1) || document["currentRevisionId"] == "" || document["indexStatus"] != "failed" || f.backend.stores != 1 || f.backend.indexes != 1 {
		t.Fatalf("索引提交失败未返回已保存文档状态: %#v stores=%d indexes=%d", output, f.backend.stores, f.backend.indexes)
	}
	read := knowledgeCall(t, f, tools, "knowledge_document_get__v1", map[string]any{"knowledgeBaseId": f.base.ID, "documentId": document["id"]})
	retained := knowledgeDocument(t, read)
	content := retained["content"].(string)
	if retained["revision"] != float64(1) || !strings.Contains(content, "先验证 Reader 行拼接。") || !strings.Contains(content, "conversation:"+f.lease.Turn.ConversationID+"/turn:"+f.lease.Turn.ID) {
		t.Fatalf("索引失败破坏正文或缺少当前聊天来源: %#v", retained)
	}
}

func TestKnowledgePaginationAndOversizedLegacyMetadataStayBounded(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	knowledgeBaseFor(t, f, "user-a", "workspace-a", "org-a", knowledge.KnowledgeScopeSelf)
	tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
	first := knowledgeCall(t, f, tools, "knowledge_bases_list__v1", map[string]any{"limit": 1})
	last := knowledgeCall(t, f, tools, "knowledge_bases_list__v1", map[string]any{"limit": 1, "offset": 1})
	empty := knowledgeCall(t, f, tools, "knowledge_bases_list__v1", map[string]any{"offset": 99})
	if first["count"] != float64(2) || first["nextOffset"] != float64(1) || last["nextOffset"] != nil || len(empty["items"].([]any)) != 0 {
		t.Fatalf("分页边界不正确: %#v, %#v, %#v", first, last, empty)
	}
	actor := workspaceagent.KnowledgeToolPrincipal(f.principal, "workspace-a")
	if _, err := f.service.CreateKnowledgeBase(t.Context(), actor, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: strings.Repeat("legacy", 50000)}); err != nil {
		t.Fatal(err)
	}
	output := knowledgeCall(t, f, tools, "knowledge_bases_list__v1", map[string]any{})
	if output["status"] != "error" || output["code"] != "knowledge.result_too_large" {
		t.Fatalf("超大元数据未被拒绝: %#v", output)
	}
}
