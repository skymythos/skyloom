package autopilot

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
)

type memoryPublication struct {
	digest  string
	version ManagedAgentVersion
}

func (cmd publicationCommand) scopeKey() string {
	return publicationDigest([3]string{cmd.WorkspaceID, cmd.ActorID, cmd.Key})
}

func cloneManagedAgentVersion(version ManagedAgentVersion) ManagedAgentVersion {
	version.Snapshot = cloneManagedAgent(version.Snapshot)
	if version.ExecutionSpec != nil {
		spec := *version.ExecutionSpec
		spec.Capabilities = slices.Clone(spec.Capabilities)
		spec.MCPBindings = slices.Clone(spec.MCPBindings)
		for i := range spec.MCPBindings {
			spec.MCPBindings[i].Binding.ToolPolicies = maps.Clone(spec.MCPBindings[i].Binding.ToolPolicies)
		}
		version.ExecutionSpec = &spec
	}
	return version
}

func (s *MemoryStore) findPublication(ctx context.Context, cmd publicationCommand) (ManagedAgentVersion, error) {
	if err := ctx.Err(); err != nil {
		return ManagedAgentVersion{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.findPublicationLocked(cmd)
}

func (s *MemoryStore) findPublicationLocked(cmd publicationCommand) (ManagedAgentVersion, error) {
	receipt, ok := s.publications[cmd.scopeKey()]
	if !ok {
		return ManagedAgentVersion{}, ErrNotFound
	}
	if receipt.digest != cmd.RequestDigest {
		return ManagedAgentVersion{}, ErrIdempotencyKey
	}
	entry, ok := s.agents[scopedKey(cmd.WorkspaceID, cmd.AgentID)]
	if !ok || entry.deletedAt != nil {
		return ManagedAgentVersion{}, ErrNotFound
	}
	return cloneManagedAgentVersion(receipt.version), nil
}

func (s *MemoryStore) publishRelease(ctx context.Context, cmd publicationCommand, version ManagedAgentVersion) (ManagedAgentVersion, error) {
	if err := ctx.Err(); err != nil {
		return ManagedAgentVersion{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	known, err := s.findPublicationLocked(cmd)
	if !errors.Is(err, ErrNotFound) {
		return known, err
	}
	published, err := s.publishVersionLocked(version)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	s.publications[cmd.scopeKey()] = memoryPublication{digest: cmd.RequestDigest, version: cloneManagedAgentVersion(published)}
	return published, nil
}

func (s *MemoryStore) listPublishedAgents(ctx context.Context, workspaceID, search string, after publishedCursor, limit int) ([]publishedAgentCandidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]publishedAgentCandidate, 0)
	for key, versions := range s.versions {
		entry := s.agents[key]
		if entry.agent.WorkspaceID != workspaceID || entry.deletedAt != nil {
			continue
		}
		for _, ver := range versions {
			if publishedCandidateAfter(ver, after, search) {
				list = append(list, s.publishedCandidateLocked(workspaceID, ver))
			}
		}
	}
	slices.SortFunc(list, func(a, b publishedAgentCandidate) int {
		if a.AgentID == b.AgentID {
			return b.Version - a.Version
		}
		return strings.Compare(a.AgentID, b.AgentID)
	})
	return list[:min(len(list), limit)], nil
}

func publishedCandidateAfter(version ManagedAgentVersion, after publishedCursor, search string) bool {
	inOrder := version.AgentID > after.AgentID || version.AgentID == after.AgentID && version.Version < after.Version
	return inOrder && strings.Contains(strings.ToLower(version.Snapshot.Name), search)
}

func (s *MemoryStore) publishedCandidateLocked(workspaceID string, ver ManagedAgentVersion) publishedAgentCandidate {
	summary := PublishedAgentSummary{
		AgentID: ver.AgentID, Name: ver.Snapshot.Name, Version: ver.Version, ExecutionDigest: ver.ExecutionDigest,
		EnvironmentID: ver.Snapshot.EnvironmentID,
	}
	if ver.AutomationAvailable && ver.ExecutionSpec != nil {
		summary.Compatibility = "available"
	}
	switch s.availability[releaseKey{workspaceID, ver.AgentID, ver.Version}] {
	case ReleaseDraining:
		summary.Compatibility, summary.Reason = "unavailable", "version_closed_to_new_bindings"
	case ReleaseRevoked:
		summary.Compatibility, summary.Reason = "unavailable", "version_revoked"
	case ReleaseAvailable, "":
	}
	candidate := publishedAgentCandidate{PublishedAgentSummary: summary, PublishedBy: ver.PublishedBy}
	if ver.ExecutionSpec != nil {
		spec := *ver.ExecutionSpec
		spec.Instructions = ""
		candidate.ValidationSpec = &spec
	}
	return candidate
}
