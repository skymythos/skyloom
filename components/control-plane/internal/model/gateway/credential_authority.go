package llmgateway

import "context"

type CredentialAuthority interface {
	AuthorizeWorkspaceCredentials(context.Context, string) error
	AuthorizePersonalCredentials(context.Context, string, string) error
}

func (r *Registry) SetCredentialAuthority(authority CredentialAuthority) error {
	if authority == nil {
		return ErrInvalid
	}
	r.authority = authority
	return nil
}

func (r *Registry) authorizeWorkspaceCredentials(ctx context.Context, workspaceID string) error {
	if r.authority != nil {
		if err := r.authority.AuthorizeWorkspaceCredentials(ctx, workspaceID); err != nil {
			return ErrForbidden
		}
	}
	return nil
}

func (r *Registry) authorizePersonalCredentials(ctx context.Context, userID string) error {
	if r.authority != nil {
		workspaceID, _ := ctx.Value(workspaceModelScope{}).(string)
		if err := r.authority.AuthorizePersonalCredentials(ctx, userID, workspaceID); err != nil {
			return ErrForbidden
		}
	}
	return nil
}
