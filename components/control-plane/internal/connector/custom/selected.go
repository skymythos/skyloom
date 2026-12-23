package customconnector

import (
	"context"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// selected 复用既有 OAuth 配置与本人授权；未选择的连接不会被解密或刷新。
func (s *service) selected(ctx context.Context, p identity.Principal, ws, id string) (connectorRecord, authorizationRecord, error) {
	if p.SubjectID == "" || !p.CanAccessWorkspace(ws) {
		return connectorRecord{}, authorizationRecord{}, ErrForbidden
	}
	connector, err := s.repository.GetConnector(ctx, ws, strings.TrimSpace(id))
	if err != nil {
		return connector, authorizationRecord{}, err
	}
	grant, err := s.repository.GetAuthorization(ctx, p.SubjectID, ws, connector.ID)
	if err != nil {
		return connector, grant, err
	}
	if !connector.Exposed || !grant.Configured || grant.OwnerUserID != p.SubjectID || grant.WorkspaceID != ws || grant.EnvironmentName != connector.EnvironmentName {
		return connector, grant, ErrAuthorization
	}
	return connector, grant, nil
}

func selectedRef(c connectorRecord, a authorizationRecord) SelectedConnection {
	return SelectedConnection{ID: c.ID, Revision: c.Revision, AuthorizationRevision: a.Revision, EnvironmentName: c.EnvironmentName}
}

func (s *service) SelectedAuthorization(ctx context.Context, p identity.Principal, ws, id string) (SelectedConnection, error) {
	c, a, err := s.selected(ctx, p, ws, id)
	if err != nil {
		return SelectedConnection{}, err
	}
	return selectedRef(c, a), nil
}

func (s *service) ResolveSelected(ctx context.Context, owner, ws, id string) (SelectedConnection, sandbox.SecretMaterial, error) {
	p, ok := identity.PrincipalFromContext(ctx)
	if !ok || p.SubjectID != owner {
		return SelectedConnection{}, nil, ErrForbidden
	}
	c, a, err := s.selected(ctx, p, ws, id)
	if err != nil {
		return SelectedConnection{}, nil, err
	}
	connectorRevision := c.Revision
	grant, err := s.unwrapGrant(ctx, a)
	if err != nil {
		return SelectedConnection{}, nil, err
	}
	if grant.ExpiresAt != nil && !s.now().Before(*grant.ExpiresAt) {
		if _, err = s.refresh(ctx, c, a, grant); err != nil {
			return SelectedConnection{}, nil, err
		}
		// 刷新通过原 CAS 写入后再读权威版本；撤权或并发修改不能复用旧令牌。
		c, a, err = s.selected(ctx, p, ws, id)
		if err != nil {
			return SelectedConnection{}, nil, err
		}
		if c.Revision != connectorRevision {
			return SelectedConnection{}, nil, ErrAuthorization
		}
		grant, err = s.unwrapGrant(ctx, a)
		if err != nil {
			return SelectedConnection{}, nil, err
		}
	}
	return s.selectedMaterial(ctx, p, ws, selectedRef(c, a), grant.AccessToken)
}

// 解密后复核授权和配置代际；期间发生撤权、重授权或配置变化时，不交付旧令牌。
func (s *service) selectedMaterial(ctx context.Context, p identity.Principal, ws string, expected SelectedConnection, token string) (SelectedConnection, sandbox.SecretMaterial, error) {
	c, a, err := s.selected(ctx, p, ws, expected.ID)
	if err != nil {
		return SelectedConnection{}, nil, err
	}
	current := selectedRef(c, a)
	if current != expected {
		return SelectedConnection{}, nil, ErrAuthorization
	}
	return current, sandbox.SecretMaterial{current.EnvironmentName: []byte(token)}, nil
}
