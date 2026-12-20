package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// SetConversationRuntimeResolver binds the group router after application assembly.
func (s *Service) SetConversationRuntimeResolver(resolve ConversationRuntimeResolver) error {
	if resolve == nil {
		return ErrInvalid
	}
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	if s.conversationRuntime != nil {
		return ErrConflict
	}
	s.conversationRuntime = resolve
	return nil
}

func (s *Service) scopedRuntime(ctx context.Context, p iam.Principal, q api.Request) (RuntimeAccess, error) {
	s.routeMu.RLock()
	resolve := s.conversationRuntime
	s.routeMu.RUnlock()
	if resolve != nil {
		access, matched, err := resolve(ctx, p, runtimeRequestScope(q))
		if matched || err != nil {
			return access, err
		}
	}
	return s.resolveRuntime(ctx, p)
}

func runtimeRequestScope(q api.Request) api.Request {
	if q.ConversationID != "" {
		return q
	}
	if q.Native != nil {
		q.ConversationID = q.Native.ConversationID
	} else if q.Operation == "prepare" {
		var conversation api.Conversation
		if json.Unmarshal(q.Value, &conversation) == nil {
			q.ConversationID = conversation.ID
		}
	}
	return q
}

func (a RuntimeAccess) release() {
	if a.Close != nil {
		a.Close()
	}
}

func workspaceRuntimeRequest(workspaceID, conversationID string) api.Request {
	return api.Request{WorkspaceID: workspaceID, ConversationID: conversationID}
}

func (s *Service) workspaceRuntime(ctx context.Context, p iam.Principal, query url.Values, body *io.Reader) (RuntimeAccess, error) {
	var scope api.Request
	if *body != nil {
		payload, err := io.ReadAll(io.LimitReader(*body, (12<<20)+1))
		if err != nil || len(payload) > 12<<20 {
			return RuntimeAccess{}, ErrInvalid
		}
		*body = bytes.NewReader(payload)
		// HTTP workspace bodies are JSON objects, while GET operations use query scope.
		if len(payload) > 0 && json.Unmarshal(payload, &scope) != nil {
			return RuntimeAccess{}, ErrInvalid
		}
	}
	if scope.WorkspaceID == "" {
		scope.WorkspaceID = query.Get("workspaceId")
	}
	if scope.ConversationID == "" {
		scope.ConversationID = query.Get("conversationId")
	}
	return s.scopedRuntime(ctx, p, scope)
}
