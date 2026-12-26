package application

import (
	"context"
	"errors"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

func (r conversationRuntimeResolver) resolve(ctx context.Context, principal identity.Principal) (conversationworkspace.RuntimeAccess, error) {
	if machine, _ := executionenvironment.Selected(ctx); machine != "" {
		return conversationworkspace.RuntimeAccess{}, conversationworkspace.ErrUnavailable
	}
	if r.development == nil {
		return conversationworkspace.RuntimeAccess{}, conversationworkspace.ErrUnavailable
	}
	baseURL, generation, resolveErr := r.endpoint(ctx, principal)
	if errors.Is(resolveErr, developmentenvironment.ErrForbidden) {
		return conversationworkspace.RuntimeAccess{}, conversationworkspace.ErrForbidden
	}
	if resolveErr != nil {
		return conversationworkspace.RuntimeAccess{}, conversationworkspace.ErrUnavailable
	}
	var bearer string
	if tokens, ok := r.development.(interface {
		DaemonBearerToken(context.Context, identity.Principal, uint64) string
	}); ok {
		bearer = tokens.DaemonBearerToken(ctx, principal, generation)
	}
	return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: baseURL, Generation: generation, BearerToken: bearer}}, nil
}
