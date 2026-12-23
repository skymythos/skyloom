package personalmemory

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type SourceAuthorizer interface {
	AuthorizeLearningScope(context.Context, identity.Principal, string, Scope, string) error
}

func SetSourceAuthorizer(target Service, access SourceAuthorizer) error {
	s, ok := target.(*service)
	if !ok || access == nil {
		return ErrInvalid
	}
	s.sourceAccess = access
	return nil
}

type memoryEvidenceReader interface {
	GetEvidence(context.Context, string, string) (MemoryEvidence, error)
}

func (s *service) readableMemory(ctx context.Context, p identity.Principal, value Memory) (bool, error) {
	if value.Source.WorkspaceID != "" && !p.CanAccessWorkspace(value.Source.WorkspaceID) {
		return false, nil
	}
	if value.Provenance == nil {
		return true, nil
	}
	repository, ok := s.repository.(memoryEvidenceReader)
	if !ok {
		return false, ErrUnavailable
	}
	for _, id := range value.Provenance.EvidenceIDs {
		allowed, err := s.readableEvidence(ctx, p, repository, id)
		if err != nil || !allowed {
			return false, err
		}
	}
	return true, nil
}

func (s *service) readableEvidence(ctx context.Context, p identity.Principal, repository memoryEvidenceReader, id string) (bool, error) {
	evidence, err := repository.GetEvidence(ctx, p.SubjectID, id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if evidence.WorkspaceID == "" {
		return true, nil
	}
	if !p.CanAccessWorkspace(evidence.WorkspaceID) {
		return false, nil
	}
	if s.sourceAccess == nil {
		return false, ErrUnavailable
	}
	err = s.sourceAccess.AuthorizeLearningScope(ctx, p, evidence.WorkspaceID, evidence.Scope, evidence.ScopeID)
	if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
