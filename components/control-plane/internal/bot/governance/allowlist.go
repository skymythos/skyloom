// Package botgovernance owns the Workspace chat allowlist: the switch and the
// chats a Workspace may serve through a bound Lark chat. The Lark channel, the
// shared group chat and flow result delivery read it through ChatAllowed.
//
// The Console API that edited the allowlist belonged to the retired Agent
// Cowork assistant. The stored policy stays in force; this package only reads it.
package botgovernance

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrInvalid     = errors.New("invalid chat allowlist request")
	ErrNotFound    = errors.New("chat allowlist record not found")
	ErrUnavailable = errors.New("chat allowlist dependency unavailable")
)

// WorkspacePolicy is the Workspace-level governance switch. EnforceChatAllowlist
// is explicit: an empty list with enforcement on blocks every chat, and a
// non-empty list with enforcement off blocks nothing.
type WorkspacePolicy struct {
	WorkspaceID          string
	EnforceChatAllowlist bool
}

// Repository reads the allowlist and the Workspace policy.
type Repository interface {
	AllowlistEntryExists(ctx context.Context, workspaceID, provider, externalChatID string) (bool, error)
	// GetPolicy returns ErrNotFound for a Workspace that has no policy row.
	GetPolicy(ctx context.Context, workspaceID string) (WorkspacePolicy, error)
}

type Service struct {
	repository Repository
}

func New(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository}, nil
}

// ChatAllowed answers the channel adapter's port: may this Workspace bind, and
// keep serving, this chat? Enforcement off answers true without reading the
// list. The tenant is accepted for provider-boundary symmetry with the channel
// and must be present; the allowlist itself is keyed by Workspace, provider and
// chat, because one Workspace serves one tenant per provider.
func (s *Service) ChatAllowed(ctx context.Context, provider, tenantID, workspaceID, externalChatID string) (bool, error) {
	provider, tenantID = strings.TrimSpace(provider), strings.TrimSpace(tenantID)
	workspaceID, externalChatID = strings.TrimSpace(workspaceID), strings.TrimSpace(externalChatID)
	if s == nil || s.repository == nil {
		return false, ErrUnavailable
	}
	if provider == "" || tenantID == "" || workspaceID == "" || externalChatID == "" {
		return false, ErrInvalid
	}
	policy, err := s.repository.GetPolicy(ctx, workspaceID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return false, err
	}
	if !policy.EnforceChatAllowlist {
		return true, nil
	}
	return s.repository.AllowlistEntryExists(ctx, workspaceID, provider, externalChatID)
}
