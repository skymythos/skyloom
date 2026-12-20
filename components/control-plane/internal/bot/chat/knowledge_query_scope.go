package workspaceagent

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	knowledgeRetrievalScopeKind   = "knowledge_retrieval_scope"
	workspaceWideRetrievalScopeID = "*"
)

type assistantRetrievalResource struct{ Kind, ID string }

type assistantRetrievalContext struct {
	Association string `json:"association"`
	Feature     string `json:"feature"`
	Page        struct {
		PageID    string                       `json:"pageId"`
		Resources []assistantRetrievalResource `json:"resources"`
		View      map[string]string            `json:"view"`
	} `json:"page"`
}

// freezeKnowledgeRetrievalScope 将本次页面选择冻结到 Turn；它只收窄查询，不授予资源权限。
// 例如库 A 的测试消息排队后切到库 B，执行和重试仍只能检索库 A。
func freezeKnowledgeRetrievalScope(snapshot *InstructionSnapshot, text string, kind ConversationType, at time.Time) (*InstructionSnapshot, error) {
	if kind != ConversationTypeAssistantChat {
		return snapshot, nil
	}
	id, err := assistantRetrievalBase(text)
	if err != nil || id == "" {
		return snapshot, err
	}
	result := cloneInstructions(snapshot)
	if result == nil {
		result = &InstructionSnapshot{CapturedAt: at}
	}
	result.Sources = append(result.Sources, knowledgeRetrievalInstructionSource(id))
	return result, nil
}

func knowledgeRetrievalInstructionSource(id string) InstructionSource {
	if id == workspaceWideRetrievalScopeID {
		return InstructionSource{
			Kind: knowledgeRetrievalScopeKind, ID: workspaceWideRetrievalScopeID, Name: "当前工作区知识检索范围", Version: "1", Enabled: true,
			Content: "本轮知识检索覆盖当前用户在当前工作区可访问且索引就绪的全部知识库；调用 knowledge_recall__v1 时省略 knowledgeBaseId 即可跨全部可访问知识库检索。若需指定单库，必须传入页面上下文列出的真实知识库 ID，切勿传入知识库展示名称；权限由平台逐次校验。",
		}
	}
	return InstructionSource{
		Kind: knowledgeRetrievalScopeKind, ID: id, Name: "当前知识库检索范围", Version: "1", Enabled: true,
		Content: "本轮测试检索限定到当前关联的知识库。范围由平台固定，不能扩大到其它库；资源权限仍逐次校验。",
	}
}

func assistantRetrievalBase(text string) (string, error) {
	start := strings.LastIndex(text, assistantPageContextStart)
	if start < 0 || !strings.HasSuffix(text, assistantPageContextEnd) {
		return "", nil
	}
	raw := text[start+len(assistantPageContextStart) : len(text)-len(assistantPageContextEnd)]
	value, valid := decodeAssistantRetrievalContext(raw)
	if !valid || value.Association == "none" || value.Page.View["operation"] != "retrieval_test" {
		return "", nil
	}
	if value.Feature != "knowledge" {
		return "", ErrInvalid
	}
	if len(value.Page.Resources) == 0 && (value.Page.PageID == "knowledge.search" || value.Page.PageID == "knowledge.home") {
		return workspaceWideRetrievalScopeID, nil
	}
	if len(value.Page.Resources) != 1 || !validAssistantRetrievalResource(value.Page.Resources[0]) {
		return "", ErrInvalid
	}
	return value.Page.Resources[0].ID, nil
}

func decodeAssistantRetrievalContext(raw string) (assistantRetrievalContext, bool) {
	var value assistantRetrievalContext
	valid := json.Unmarshal([]byte(raw), &value) == nil
	return value, valid
}

func validAssistantRetrievalResource(resource assistantRetrievalResource) bool {
	return resource.Kind == "knowledge_base" && resource.ID != "" && len(resource.ID) <= 200 && !strings.ContainsAny(resource.ID, "/\\ \r\n\t")
}

func knowledgeRetrievalScopeID(turn Turn) string {
	if turn.Instructions != nil {
		for _, source := range turn.Instructions.Sources {
			if source.Kind == knowledgeRetrievalScopeKind && source.Enabled {
				return source.ID
			}
		}
	}
	return ""
}

func hasKnowledgeRetrievalScope(turn Turn) bool {
	return knowledgeRetrievalScopeID(turn) != ""
}

func knowledgeRetrievalBase(turn Turn) string {
	id := knowledgeRetrievalScopeID(turn)
	if id == workspaceWideRetrievalScopeID {
		return ""
	}
	return id
}

func queryAuthorizationForTurn(turn Turn, kind ConversationType) QueryToolAuthorizationRequest {
	return QueryToolAuthorizationRequest{
		TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID,
		KnowledgeBaseID: knowledgeRetrievalBase(turn), ExecutionKind: string(kind),
	}
}
