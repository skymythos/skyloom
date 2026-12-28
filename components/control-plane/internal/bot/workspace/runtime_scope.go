package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"sync"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type requestScopeKey struct{}

type runtimeCacheKey struct {
	service *Service
	userID  string
}

type requestScope struct {
	mu         sync.Mutex
	closed     bool
	principals map[string]iam.Principal
	runtimes   map[runtimeCacheKey]RuntimeEndpoint
}

func WithRequestScope(ctx context.Context) (context.Context, func()) {
	if existing := activeRequestScope(ctx); existing != nil {
		return ctx, func() {}
	}
	scope := &requestScope{
		principals: make(map[string]iam.Principal),
		runtimes:   make(map[runtimeCacheKey]RuntimeEndpoint),
	}
	closeFn := func() {
		scope.mu.Lock()
		scope.closed = true
		clear(scope.principals)
		clear(scope.runtimes)
		scope.mu.Unlock()
	}
	return context.WithValue(ctx, requestScopeKey{}, scope), closeFn
}

func WithoutRequestScope(ctx context.Context) context.Context {
	if ctx.Value(requestScopeKey{}) == nil {
		return ctx
	}
	return context.WithValue(ctx, requestScopeKey{}, (*requestScope)(nil))
}

func activeRequestScope(ctx context.Context) *requestScope {
	if ctx == nil {
		return nil
	}
	scope, _ := ctx.Value(requestScopeKey{}).(*requestScope)
	if scope == nil {
		return nil
	}
	scope.mu.Lock()
	closed := scope.closed
	scope.mu.Unlock()
	if closed {
		return nil
	}
	return scope
}

func resolveScopedPrincipal(ctx context.Context, user string, resolve func(context.Context, string) (iam.Principal, error)) (iam.Principal, error) {
	scope := activeRequestScope(ctx)
	if scope != nil {
		scope.mu.Lock()
		cached, ok := scope.principals[user]
		scope.mu.Unlock()
		if ok {
			return cached, nil
		}
	}
	principal, err := resolve(ctx, user)
	if err != nil {
		return iam.Principal{}, err
	}
	if scope != nil && principal.SubjectID == user {
		scope.mu.Lock()
		if !scope.closed {
			scope.principals[user] = principal
		}
		scope.mu.Unlock()
	}
	return principal, nil
}

func invalidateRequestScopeRuntime(ctx context.Context, s *Service, userID string) {
	scope := activeRequestScope(ctx)
	if scope == nil || s == nil || userID == "" {
		return
	}
	scope.mu.Lock()
	delete(scope.runtimes, runtimeCacheKey{service: s, userID: userID})
	scope.mu.Unlock()
}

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
	scope := activeRequestScope(ctx)
	key := runtimeCacheKey{service: s, userID: p.SubjectID}
	if scope != nil && p.SubjectID != "" {
		scope.mu.Lock()
		cached, ok := scope.runtimes[key]
		scope.mu.Unlock()
		if ok {
			return RuntimeAccess{RuntimeEndpoint: cached}, nil
		}
	}
	access, err := s.resolveRuntime(ctx, p)
	if err == nil && scope != nil && p.SubjectID != "" && access.Close == nil && access.GroupID == "" {
		scope.mu.Lock()
		if !scope.closed {
			scope.runtimes[key] = access.RuntimeEndpoint
		}
		scope.mu.Unlock()
	}
	return access, err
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
