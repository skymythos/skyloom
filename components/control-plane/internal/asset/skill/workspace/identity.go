package skillworkspace

import (
	"context"
	"errors"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

func (s *Service) savedIdentity(ctx context.Context, principal identity.Principal, value Draft) (string, error) {
	id, err := s.workspaceIdentity(ctx, value)
	if err != nil {
		return "", err
	}
	if id != "" {
		return id, nil
	}
	if s.registry == nil {
		return value.ID, nil
	}
	current, err := s.registry.GetManaged(ctx, principal, value.Scope, value.WorkspaceID, registry.KindSkill, value.Name)
	if errors.Is(err, registry.ErrNotFound) {
		otherScope := registry.ScopePublic
		if value.Scope == registry.ScopePublic {
			otherScope = registry.ScopeWorkspace
		}
		current, err = s.registry.GetManaged(ctx, principal, otherScope, value.WorkspaceID, registry.KindSkill, value.Name)
	}
	if errors.Is(err, registry.ErrNotFound) {
		return value.ID, nil
	}
	if err != nil {
		return "", err
	}
	if current.Deleted {
		return value.ID + ":" + uuid.NewString(), nil
	}
	return current.ID, nil
}

func (s *Service) workspaceIdentity(ctx context.Context, value Draft) (string, error) {
	values, err := s.repository.List(ctx, value.WorkspaceID)
	if err != nil {
		return "", err
	}
	for _, current := range values {
		if current.Name == value.Name && current.Scope == value.Scope && current.WorkspaceID == value.WorkspaceID {
			return current.ID, nil
		}
	}
	return "", nil
}

func (s *Service) publishedOrigin(ctx context.Context, principal identity.Principal, value Draft) (Draft, error) {
	if s.registry == nil {
		return value, nil
	}
	current, err := s.registry.GetManaged(ctx, principal, value.Scope, value.WorkspaceID, registry.KindSkill, value.Name)
	if errors.Is(err, registry.ErrNotFound) {
		otherScope := registry.ScopePublic
		if value.Scope == registry.ScopePublic {
			otherScope = registry.ScopeWorkspace
		}
		current, err = s.registry.GetManaged(ctx, principal, otherScope, value.WorkspaceID, registry.KindSkill, value.Name)
	}
	if errors.Is(err, registry.ErrNotFound) {
		return value, nil
	}
	if err != nil {
		return Draft{}, err
	}
	if current.ID == value.ID {
		value.OwnerUserID, value.CreatedAt = current.OwnerUserID, current.CreatedAt
		value.RuntimeRevision = current.SourceRevision
	}
	return value, nil
}
