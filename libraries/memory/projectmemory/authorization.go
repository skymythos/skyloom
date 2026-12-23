package projectmemory

import (
	"context"
	"net/http"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type ScopeAuthorizer func(context.Context, Scope) error
type authorizedBackend struct {
	Backend
	authorize ScopeAuthorizer
}

// NewAuthorizedHTTPHandler 在派生凭据之外重新核对当前账号及工作区权限。
func NewAuthorizedHTTPHandler(backend Backend, master []byte, authorize ScopeAuthorizer) (http.Handler, error) {
	if backend == nil || authorize == nil {
		return nil, ErrInvalid
	}
	return NewHTTPHandler(authorizedBackend{Backend: backend, authorize: authorize}, master)
}
func (b authorizedBackend) ListProjectMemories(ctx context.Context, scope Scope, disabled bool) ([]api.ProjectMemory, error) {
	if err := b.authorize(ctx, scope); err != nil {
		return nil, err
	}
	return b.Backend.ListProjectMemories(ctx, scope, disabled)
}

func (b authorizedBackend) PageProjectMemories(ctx context.Context, scope Scope, query PageQuery) (Page, error) {
	if err := b.authorize(ctx, scope); err != nil {
		return Page{}, err
	}
	pager, ok := b.Backend.(Pager)
	if !ok {
		return Page{}, ErrUnavailable
	}
	return pager.PageProjectMemories(ctx, scope, query)
}
func (b authorizedBackend) ApplyProjectMemory(ctx context.Context, command Command) (api.ProjectMemory, error) {
	if err := b.authorize(ctx, command.Scope); err != nil {
		return api.ProjectMemory{}, err
	}
	return b.Backend.ApplyProjectMemory(ctx, command)
}
func (b authorizedBackend) PurgeProjectMemories(ctx context.Context, scope Scope, key string) error {
	if err := b.authorize(ctx, scope); err != nil {
		return err
	}
	backend, ok := b.Backend.(Purger)
	if !ok {
		return ErrUnavailable
	}
	return backend.PurgeProjectMemories(ctx, scope, key)
}
func (b authorizedBackend) Recall(ctx context.Context, scope Scope, query string, limit int) ([]api.ProjectMemory, error) {
	if err := b.authorize(ctx, scope); err != nil {
		return nil, err
	}
	backend, ok := b.Backend.(Recaller)
	if !ok {
		return nil, ErrUnavailable
	}
	return backend.Recall(ctx, scope, query, limit)
}
