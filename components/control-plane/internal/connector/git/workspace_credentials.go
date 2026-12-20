package gitconnector

import (
	"context"
	"errors"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type WorkspaceCredentialStatus struct {
	CredentialStatus
	WorkspaceID string `json:"workspaceId"`
}

type SetWorkspaceCredentialRequest struct {
	SetCredentialRequest
	WorkspaceID string `json:"workspaceId"`
}

type DeleteWorkspaceCredentialRequest struct {
	DeleteCredentialRequest
	WorkspaceID string `json:"workspaceId"`
}

type EncryptedWorkspaceCredential = encryptedWorkspaceCredential

type encryptedWorkspaceCredential struct {
	WorkspaceID, ConnectorID, Ciphertext, WrappedDEK, KeyVersion string
	Configured                                                   bool
	Revision                                                     uint64
	UpdatedAt                                                    time.Time
}

func (r *Registry) SetWorkspace(ctx context.Context, request SetWorkspaceCredentialRequest) (WorkspaceCredentialStatus, error) {
	if err := r.requireWorkspaceAdmin(ctx, request.WorkspaceID); err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	if !idPattern.MatchString(request.ConnectorID) || request.Token == "" || strings.TrimSpace(request.Token) != request.Token || len(request.Token) > 16<<10 {
		return WorkspaceCredentialStatus{}, ErrInvalid
	}
	connector, err := r.repository.GetConnector(ctx, request.ConnectorID)
	if err != nil || !connector.Enabled {
		return WorkspaceCredentialStatus{}, ErrNotFound
	}
	revision := request.ExpectedRevision + 1
	ciphertext, wrapped, err := r.encryptBound(ctx, connector, request.Token, workspaceCredentialAAD(request.WorkspaceID, request.ConnectorID, revision))
	if err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	value := encryptedWorkspaceCredential{WorkspaceID: request.WorkspaceID, ConnectorID: request.ConnectorID, Ciphertext: ciphertext, WrappedDEK: wrapped, KeyVersion: r.keys.Version(), Configured: true, UpdatedAt: r.now().UTC()}
	saved, err := r.repository.SaveWorkspaceCredential(ctx, value, request.ExpectedRevision)
	return workspaceStatus(saved), err
}

func (r *Registry) StatusWorkspace(ctx context.Context, workspaceID, connectorID string) ([]WorkspaceCredentialStatus, error) {
	if err := r.requireWorkspaceAdmin(ctx, workspaceID); err != nil {
		return nil, err
	}
	connectors, err := r.repository.ListConnectors(ctx)
	if err != nil {
		return nil, err
	}
	values := []WorkspaceCredentialStatus{}
	for _, connector := range connectors {
		if connectorID != "" && connector.ID != connectorID {
			continue
		}
		value, err := r.workspaceCredentialStatus(ctx, workspaceID, connector)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	if connectorID != "" && len(values) == 0 {
		return nil, ErrNotFound
	}
	return values, nil
}

func (r *Registry) DeleteWorkspace(ctx context.Context, request DeleteWorkspaceCredentialRequest) (WorkspaceCredentialStatus, error) {
	if err := r.requireWorkspaceAdmin(ctx, request.WorkspaceID); err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	if !idPattern.MatchString(request.ConnectorID) || request.ExpectedRevision == 0 {
		return WorkspaceCredentialStatus{}, ErrInvalid
	}
	value := encryptedWorkspaceCredential{WorkspaceID: request.WorkspaceID, ConnectorID: request.ConnectorID, UpdatedAt: r.now().UTC()}
	saved, err := r.repository.SaveWorkspaceCredential(ctx, value, request.ExpectedRevision)
	return workspaceStatus(saved), err
}

func workspaceStatus(value encryptedWorkspaceCredential) WorkspaceCredentialStatus {
	return WorkspaceCredentialStatus{WorkspaceID: value.WorkspaceID, CredentialStatus: CredentialStatus{ConnectorID: value.ConnectorID, Configured: value.Configured, Revision: value.Revision, UpdatedAt: &value.UpdatedAt}}
}

func (r *Registry) requireWorkspaceAdmin(ctx context.Context, workspaceID string) error {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || !principal.CanManageWorkspace(workspaceID) {
		return ErrForbidden
	}
	if r.authority != nil {
		if err := r.authority.AuthorizeWorkspaceCredentials(ctx, workspaceID); err != nil {
			return ErrForbidden
		}
	}
	return nil
}

func workspaceCredentialAAD(workspaceID, connectorID string, revision uint64) []byte {
	return credentialAAD("workspace:"+workspaceID, connectorID, revision)
}

func (r *Registry) workspaceCredentialStatus(ctx context.Context, workspaceID string, connector Connector) (WorkspaceCredentialStatus, error) {
	credential, err := r.repository.GetWorkspaceCredential(ctx, workspaceID, connector.ID, 0)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return WorkspaceCredentialStatus{}, err
	}
	value := workspaceStatus(credential)
	value.WorkspaceID, value.ConnectorID = workspaceID, connector.ID
	value.NeedsReauthorization = credential.Configured && !bindingMatches(connector, credential.Ciphertext)
	value.Configured = value.Configured && !value.NeedsReauthorization
	return value, nil
}
