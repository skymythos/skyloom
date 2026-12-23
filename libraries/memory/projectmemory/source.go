package projectmemory

import (
	"encoding/json"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// projectSource 只投影采集时保存的来源；引用存在不代表来源现在仍可读取。
func projectSource(scope Scope, doc store.Document, value api.ProjectMemory) (api.ProjectMemory, error) {
	value.SourceKind, value.SourceURI = "", ""
	rawSource := any(doc.SourceRef)
	if doc.SourceRef == nil {
		rawSource = doc.Metadata["source"]
	}
	if rawSource == nil {
		return value, nil
	}
	var source struct{ Kind, URI, WorkspaceID string }
	raw, err := json.Marshal(rawSource)
	if err != nil || json.Unmarshal(raw, &source) != nil {
		return api.ProjectMemory{}, ErrUnavailable
	}
	if source.WorkspaceID != "" && source.WorkspaceID != scope.WorkspaceID {
		return api.ProjectMemory{}, ErrForbidden
	}
	value.SourceKind, value.SourceURI = source.Kind, source.URI
	if source.Kind == "conversation_ref" {
		conversation, turn, err := conversationReference(source.URI)
		if err != nil {
			return api.ProjectMemory{}, err
		}
		value.SourceConversationID, value.SourceTurnID = conversation, turn
	}
	return value, nil
}

func conversationReference(uri string) (string, string, error) {
	conversation, turn, ok := strings.Cut(strings.TrimPrefix(uri, "conversation:"), "/turn:")
	if !strings.HasPrefix(uri, "conversation:") || !ok || !validPart(conversation) || !validPart(turn) {
		return "", "", ErrUnavailable
	}
	return conversation, turn, nil
}
