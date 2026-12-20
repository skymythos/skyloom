package autopilot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type PublishedAgentSummary struct {
	AgentID         string `json:"agentId"`
	Name            string `json:"name"`
	Version         int    `json:"version"`
	ExecutionDigest string `json:"executionDigest"`
	Compatibility   string `json:"compatibility"`
	Reason          string `json:"reason,omitempty"`
	EnvironmentID   string `json:"environmentId,omitempty"`
}

type publishedAgentCandidate struct {
	PublishedAgentSummary
	PublishedBy    string                  `json:"publishedBy"`
	ValidationSpec *PublishedExecutionSpec `json:"validationSpec"`
}

type publishedCursor struct {
	AgentID string
	Version int
}

func (s *Service) ListPublishedAgents(ctx context.Context, p iam.Principal, workspaceID, search, cursor string) ([]PublishedAgentSummary, string, error) {
	if strings.TrimSpace(workspaceID) == "" || len(search) > 200 || len(cursor) > 512 {
		return nil, "", ErrInvalid
	}
	if err := s.requireAgentAccess(p, workspaceID, false); err != nil {
		return nil, "", err
	}
	after, err := decodePublishedCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	const pageSize = 50
	list, err := s.Store.listPublishedAgents(ctx, workspaceID, strings.ToLower(strings.TrimSpace(search)), after, pageSize+1)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(list) > pageSize {
		last := list[pageSize-1]
		next = base64.RawURLEncoding.EncodeToString(mustJSON(publishedCursor{AgentID: last.AgentID, Version: last.Version}))
		list = list[:pageSize]
	}
	out, err := s.projectPublishedCatalog(ctx, p, workspaceID, list)
	return out, next, err
}

func decodePublishedCursor(cursor string) (publishedCursor, error) {
	var after publishedCursor
	if cursor == "" {
		return after, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || json.Unmarshal(raw, &after) != nil || after.AgentID == "" || after.Version < 1 {
		return publishedCursor{}, ErrInvalid
	}
	return after, nil
}

func (s *Service) projectPublishedCatalog(ctx context.Context, p iam.Principal, workspaceID string, list []publishedAgentCandidate) ([]PublishedAgentSummary, error) {
	out := make([]PublishedAgentSummary, 0, len(list))
	for _, candidate := range list {
		summary, err := s.projectPublishedCandidate(ctx, p, workspaceID, candidate)
		if err != nil {
			return nil, err
		}
		out = append(out, summary)
	}
	return out, nil
}

func (s *Service) projectPublishedCandidate(ctx context.Context, p iam.Principal, workspaceID string, candidate publishedAgentCandidate) (PublishedAgentSummary, error) {
	summary := candidate.PublishedAgentSummary
	if summary.Compatibility != "available" || candidate.ValidationSpec == nil {
		summary.Compatibility = "unavailable"
		if summary.Reason == "" {
			summary.Reason = "execution_spec_unavailable"
		}
		return summary, nil
	}
	if err := s.checkCatalogEligibility(ctx, p, workspaceID, candidate); err != nil {
		if errors.Is(err, ErrUnavailable) || ctx.Err() != nil {
			return PublishedAgentSummary{}, ErrUnavailable
		}
		summary.Compatibility = "unavailable"
		summary.Reason = "execution_dependency_unavailable"
	}
	return summary, nil
}

func (s *Service) checkCatalogEligibility(ctx context.Context, p iam.Principal, workspaceID string, candidate publishedAgentCandidate) error {
	if candidate.ValidationSpec.Schema != publishedExecutionSchema {
		return ErrReleaseUnavailable
	}
	if err := s.checkPublisherAuthority(ctx, workspaceID, candidate.PublishedBy); err != nil {
		return err
	}
	if _, err := s.resolveReleaseResources(ctx, workspaceID, *candidate.ValidationSpec); err != nil {
		return err
	}
	return s.verifySkillLocks(ctx, p, workspaceID, candidate.ValidationSpec.Capabilities)
}
