package gitconnector

import (
	"context"
	"errors"
)

type CredentialSource string

const (
	CredentialAnonymous CredentialSource = "anonymous"
	CredentialUser      CredentialSource = "user"
	CredentialWorkspace CredentialSource = "workspace"
)

type CredentialAuthority interface {
	AuthorizeWorkspaceCredentials(context.Context, string) error
	AuthorizePersonalCredentials(context.Context, string, string) error
}

type ReadOnlySyncRequest struct {
	Source             CredentialSource
	UserID             string
	WorkspaceID        string
	ConnectorID        string
	ConnectorRevision  uint64
	CredentialRevision uint64
}

type ResolvedSyncCredential struct {
	Connector          Connector `json:"-"`
	CredentialRevision uint64    `json:"-"`
	Secret             string    `json:"-"`
}

func (r *Registry) SetCredentialAuthority(authority CredentialAuthority) error {
	if authority == nil {
		return ErrInvalid
	}
	r.authority = authority
	return nil
}

// ResolveReadOnlySync 仅供已配置的后台只读同步使用，不作为个人仓库操作的回退。
func (r *Registry) ResolveReadOnlySync(ctx context.Context, request ReadOnlySyncRequest) (ResolvedSyncCredential, error) {
	if err := r.authorizeSync(ctx, request); err != nil {
		return ResolvedSyncCredential{}, err
	}
	connector, err := r.repository.GetConnector(ctx, request.ConnectorID)
	if err != nil || !connector.Enabled {
		return ResolvedSyncCredential{}, ErrNotFound
	}
	if request.ConnectorRevision != 0 && request.ConnectorRevision != connector.Revision {
		return ResolvedSyncCredential{}, ErrRevisionConflict
	}
	if request.Source == CredentialAnonymous {
		return ResolvedSyncCredential{Connector: connector}, nil
	}
	value, err := r.readSyncCredential(ctx, request)
	if err != nil || !value.Configured {
		return ResolvedSyncCredential{}, ErrSecretUnavailable
	}
	var secret string
	if request.Source == CredentialWorkspace {
		secret, err = r.decryptBound(ctx, connector, value.Ciphertext, value.WrappedDEK, value.KeyVersion, credentialAAD(value.UserID, connector.ID, value.Revision))
	} else {
		secret, err = r.personalCredentialSecret(ctx, connector, value)
	}
	return ResolvedSyncCredential{Connector: connector, CredentialRevision: value.Revision, Secret: secret}, err
}

func (r *Registry) readSyncCredential(ctx context.Context, request ReadOnlySyncRequest) (encryptedCredential, error) {
	if request.Source != CredentialWorkspace {
		return r.repository.GetCredential(ctx, request.UserID, request.ConnectorID, request.CredentialRevision)
	}
	value, err := r.repository.GetWorkspaceCredential(ctx, request.WorkspaceID, request.ConnectorID, request.CredentialRevision)
	return encryptedCredential{UserID: "workspace:" + request.WorkspaceID, ConnectorID: value.ConnectorID, Ciphertext: value.Ciphertext, WrappedDEK: value.WrappedDEK, KeyVersion: value.KeyVersion, Configured: value.Configured, Revision: value.Revision, UpdatedAt: value.UpdatedAt}, err
}

func (r *Registry) authorizeSync(ctx context.Context, request ReadOnlySyncRequest) error {
	if r.authority == nil || !idPattern.MatchString(request.ConnectorID) {
		return ErrForbidden
	}
	switch request.Source {
	case CredentialAnonymous:
		return r.authorizeAnonymousSync(ctx, request)
	case CredentialUser:
		if request.UserID == "" {
			return ErrInvalid
		}
		return r.authority.AuthorizePersonalCredentials(ctx, request.UserID, request.WorkspaceID)
	case CredentialWorkspace:
		if request.WorkspaceID == "" || request.UserID != "" {
			return ErrInvalid
		}
		return r.authority.AuthorizeWorkspaceCredentials(ctx, request.WorkspaceID)
	default:
		return errors.Join(ErrInvalid, ErrForbidden)
	}
}

func (r *Registry) authorizeAnonymousSync(ctx context.Context, request ReadOnlySyncRequest) error {
	if request.UserID != "" || request.CredentialRevision != 0 {
		return ErrInvalid
	}
	if request.WorkspaceID != "" {
		return r.authority.AuthorizeWorkspaceCredentials(ctx, request.WorkspaceID)
	}
	return nil
}
