package workspaceagent

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

func (scope knowledgeToolScope) listBases(ctx context.Context, actor knowledge.Principal, input knowledgeToolInput) (map[string]any, error) {
	bases, err := scope.service.ListWorkspace(ctx, actor, scope.turn.WorkspaceID)
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for _, base := range bases {
		if !scope.baseInScope(actor, base) || !knowledgeQueryMatches(input.Query, base.Name) {
			continue
		}
		detail, detailErr := scope.service.GetDetail(ctx, actor, base.ID)
		if detailErr != nil {
			return nil, detailErr
		}
		items = append(items, map[string]any{"knowledgeBaseId": base.ID, "name": base.Name, "scope": base.Scope, "canManage": detail.CanManage})
	}
	return knowledgePage(items, input), nil
}

func (scope knowledgeToolScope) executeDocument(ctx context.Context, actor knowledge.Principal, name string, input knowledgeToolInput) (map[string]any, error) {
	switch name {
	case "knowledge_documents_list__v1":
		return scope.listDocuments(ctx, actor, input)
	case "knowledge_document_get__v1":
		return scope.getDocument(ctx, actor, input)
	case "knowledge_document_save__v1":
		return scope.saveDocument(ctx, actor, input)
	default:
		return nil, knowledge.ErrInvalid
	}
}

func (scope knowledgeToolScope) listDocuments(ctx context.Context, actor knowledge.Principal, input knowledgeToolInput) (map[string]any, error) {
	documents, err := scope.service.ListWorkspaceDocuments(ctx, actor, input.KnowledgeBaseID)
	if err != nil {
		return nil, err
	}
	items := []knowledge.DocumentSummary{}
	for _, document := range documents {
		if knowledgeQueryMatches(input.Query, document.Title+"\n"+document.Path) {
			items = append(items, document)
		}
	}
	return knowledgePage(items, input), nil
}

func (scope knowledgeToolScope) getDocument(ctx context.Context, actor knowledge.Principal, input knowledgeToolInput) (map[string]any, error) {
	document, err := scope.service.GetWorkspaceDocument(ctx, actor, input.KnowledgeBaseID, input.DocumentID)
	if err != nil {
		return nil, err
	}
	const previewBytes = 16 << 10
	truncated := len(document.Content) > previewBytes
	if truncated {
		document.Content = document.Content[:previewBytes]
		for !utf8.ValidString(document.Content) {
			document.Content = document.Content[:len(document.Content)-1]
		}
	}
	return map[string]any{"status": "ok", "document": document, "contentTruncated": truncated}, nil
}

// saveDocument 将模型内容和服务端冻结的来源一起保存，不能由模型指定其它聊天的身份。
// 例如新建 runbook.md、expectedRevision=0 → 版本 1；旧版本更新 → revision_conflict。
func (scope knowledgeToolScope) saveDocument(ctx context.Context, actor knowledge.Principal, input knowledgeToolInput) (map[string]any, error) {
	if len(input.Content) > 128<<10 || input.DocumentID == "" && strings.TrimSpace(input.Path) == "" {
		return nil, knowledge.ErrInvalid
	}
	content := scope.withChatSource(input.Content)
	document, err := scope.service.SaveDocument(ctx, actor, knowledge.SaveDocumentInput{KnowledgeBaseID: input.KnowledgeBaseID, DocumentID: input.DocumentID, Path: input.Path, Title: input.Title, Content: content, ContentType: "text/markdown", ExpectedRevision: input.ExpectedRevision})
	if err != nil {
		return nil, err
	}
	return map[string]any{"status": "ok", "document": document.DocumentSummary, "searchable": knowledgeDocumentSearchable(document)}, nil
}

func (scope knowledgeToolScope) withChatSource(content string) string {
	if scope.turn.ConversationID == "" {
		return content
	}
	source := "<!-- fusion-knowledge-source: conversation:" + scope.turn.ConversationID + "/turn:" + scope.turn.ID + " -->"
	if strings.Contains(content, source) {
		return content
	}
	return strings.TrimRight(content, "\n") + "\n\n" + source + "\n"
}

func knowledgeDocumentSearchable(document knowledge.DocumentDetail) bool {
	return document.IndexStatus == "ready" && document.Indexing != nil && document.Indexing.CurrentRevision && document.Indexing.Status == "ready"
}

func knowledgeQueryMatches(query, value string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(strings.TrimSpace(query)))
}

func knowledgePage[T any](items []T, input knowledgeToolInput) map[string]any {
	limit := input.Limit
	if limit == 0 {
		limit = 20
	}
	start := min(input.Offset, len(items))
	end := min(start+limit, len(items))
	result := map[string]any{"status": "ok", "items": items[start:end], "count": len(items)}
	if end < len(items) {
		result["nextOffset"] = end
	}
	return result
}
