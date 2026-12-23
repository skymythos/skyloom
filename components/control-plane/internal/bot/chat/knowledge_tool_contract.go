package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

const knowledgeToolOutputSchema = `{"type":"object","required":["status"],"properties":{"status":{"enum":["ok","error"]},"code":{"type":"string"},"items":{"type":"array","items":{"type":"object"}},"count":{"type":"integer","minimum":0},"nextOffset":{"type":"integer","minimum":0},"document":{"type":"object"},"contentTruncated":{"type":"boolean"},"revision":{"type":"object"},"searchable":{"type":"boolean"}},"additionalProperties":false}`

func knowledgeToolDefinitions() []agentruntime.RuntimeToolDefinition {
	return []agentruntime.RuntimeToolDefinition{
		knowledgeToolDefinition("knowledge_bases_list", agentruntime.RuntimeToolQuery, "查找当前 Workspace 可见的知识库，包括空库。按名称筛选，返回真实 ID、范围和可编辑状态；同名须消歧，nextOffset 表示仍有候选。", `{"type":"object","additionalProperties":false,"properties":{"query":{"type":"string","maxLength":200},"limit":{"type":"integer","minimum":1,"maximum":50},"offset":{"type":"integer","minimum":0,"maximum":1000000}}}`),
		knowledgeToolDefinition("knowledge_documents_list", agentruntime.RuntimeToolQuery, "列举指定知识库当前可见的已保存文档及版本。写入前按路径检查已有文档，避免重复创建；只返回当前用户可见的版本。", `{"type":"object","additionalProperties":false,"required":["knowledgeBaseId"],"properties":{"knowledgeBaseId":{"type":"string","minLength":1,"maxLength":200},"query":{"type":"string","maxLength":1000},"limit":{"type":"integer","minimum":1,"maximum":50},"offset":{"type":"integer","minimum":0,"maximum":1000000}}}`),
		knowledgeToolDefinition("knowledge_document_get", agentruntime.RuntimeToolQuery, "读取当前用户可见的最新保存正文、revision 和当前版本的索引状态；contentTruncated=true 时内容只是预览，不能据此覆盖整篇文档。", `{"type":"object","additionalProperties":false,"required":["knowledgeBaseId","documentId"],"properties":{"knowledgeBaseId":{"type":"string","minLength":1,"maxLength":200},"documentId":{"type":"string","minLength":1,"maxLength":200}}}`),
		knowledgeToolDefinition("knowledge_document_save", agentruntime.RuntimeToolCommand, "主动保存有聊天依据的可复用知识，保存即发布并提交索引。新建传 path 和 expectedRevision=0；更新传 documentId 和读取到的 revision，并保留原文。工具自动记录当前聊天来源。禁止覆盖外部同步文档，版本冲突须重新读取；searchable=false 不代表可检索。", `{"type":"object","additionalProperties":false,"required":["knowledgeBaseId","title","content","expectedRevision"],"properties":{"knowledgeBaseId":{"type":"string","minLength":1,"maxLength":200},"documentId":{"type":"string","minLength":1,"maxLength":200},"path":{"type":"string","minLength":1,"maxLength":1000},"title":{"type":"string","minLength":1,"maxLength":200},"content":{"type":"string","minLength":1,"maxLength":65536},"expectedRevision":{"type":"integer","minimum":0}},"anyOf":[{"required":["path"]},{"required":["documentId"]}]}`),
	}
}

func knowledgeToolDefinition(name string, kind agentruntime.RuntimeToolKind, description, input string) agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{Kind: kind, Name: name, Version: "v1", Description: description, InputSchema: json.RawMessage(input), OutputSchema: json.RawMessage(knowledgeToolOutputSchema), Timeout: 30 * time.Second, MaxOutputBytes: 256 << 10}
}

type knowledgeToolInput struct {
	KnowledgeBaseID  string `json:"knowledgeBaseId"`
	DocumentID       string `json:"documentId"`
	Query            string `json:"query"`
	Limit            int    `json:"limit"`
	Offset           int    `json:"offset"`
	Path             string `json:"path"`
	Title            string `json:"title"`
	Content          string `json:"content"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// knowledgeToolResult 返回稳定业务错误，避免把拒绝或冲突伪装成成功空结果。
// 存储故障和取消仍向 Runtime 传播，不向模型暴露底层地址、凭据或错误文本。
func knowledgeToolResult(value map[string]any, err error) (json.RawMessage, error) {
	if err != nil {
		code := knowledgeToolErrorCode(err)
		if code == "" {
			return nil, err
		}
		value = map[string]any{"status": "error", "code": code}
	}
	output, marshalErr := json.Marshal(value)
	if marshalErr != nil {
		return nil, marshalErr
	}
	if len(output) > 256<<10 {
		return json.Marshal(map[string]any{"status": "error", "code": "knowledge.result_too_large"})
	}
	return output, nil
}

func knowledgeToolErrorCode(err error) string {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return ""
	case errors.Is(err, knowledge.ErrForbidden):
		return "knowledge.forbidden"
	case errors.Is(err, knowledge.ErrNotFound):
		return "knowledge.not_found"
	case errors.Is(err, knowledge.ErrRevisionConflict):
		return "knowledge.revision_conflict"
	case errors.Is(err, knowledge.ErrConflict):
		return "knowledge.conflict"
	case errors.Is(err, knowledge.ErrRuntimeNotConfigured):
		return "knowledge.runtime_not_configured"
	case errors.Is(err, knowledge.ErrReleasePending):
		return "knowledge.release_pending"
	case errors.Is(err, knowledge.ErrBackendUnavailable):
		return "knowledge.backend_unavailable"
	case errors.Is(err, knowledge.ErrInvalid):
		return "request.invalid"
	default:
		return ""
	}
}
