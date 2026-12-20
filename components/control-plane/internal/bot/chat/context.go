package workspaceagent

import (
	"context"
	"fmt"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

// PersonalMemoryService is the existing platform Memory authority consumed by
// ContextAssembler. It intentionally exposes snapshot creation only: a
// Workspace Agent runtime cannot confirm, overwrite, or delete long-term
// Memory through this port.
type PersonalMemoryService interface {
	CreateSnapshot(context.Context, identity.Principal, personalmemory.CreateSnapshotRequest) (personalmemory.Snapshot, error)
}

type AssembleContextRequest struct {
	Principal identity.Principal
	Query     string
	ProfileID string
	Scope     personalmemory.Scope
	ScopeID   string
}

// PersonalContext is the immutable projection referenced by an Agent Turn.
// Summary is passed to the runtime; ID and SHA256 are persisted with the Turn
// so later Memory edits cannot silently change an accepted request.
type PersonalContext struct {
	SnapshotID string
	SHA256     string
	Paused     bool
	Summary    string
}

type ContextAssembler struct {
	personalMemory PersonalMemoryService
}

func NewContextAssembler(personalMemory PersonalMemoryService) (*ContextAssembler, error) {
	if personalMemory == nil {
		return nil, ErrInvalid
	}
	return &ContextAssembler{personalMemory: personalMemory}, nil
}

func (a *ContextAssembler) Assemble(ctx context.Context, request AssembleContextRequest) (PersonalContext, error) {
	if a == nil || a.personalMemory == nil || strings.TrimSpace(request.Principal.SubjectID) == "" {
		return PersonalContext{}, ErrInvalid
	}
	snapshot, err := a.personalMemory.CreateSnapshot(ctx, request.Principal, personalmemory.CreateSnapshotRequest{
		Query:     strings.TrimSpace(request.Query),
		ProfileID: strings.TrimSpace(request.ProfileID),
		Scope:     request.Scope,
		ScopeID:   strings.TrimSpace(request.ScopeID),
	})
	if err != nil {
		return PersonalContext{}, fmt.Errorf("freeze Workspace Agent Personal Memory: %w", err)
	}
	if strings.TrimSpace(snapshot.ID) == "" || !validSHA256(snapshot.SHA256) {
		return PersonalContext{}, fmt.Errorf("freeze Workspace Agent Personal Memory: %w", ErrInvalid)
	}
	return PersonalContext{SnapshotID: snapshot.ID, SHA256: snapshot.SHA256, Paused: snapshot.Paused, Summary: snapshot.Summary}, nil
}
