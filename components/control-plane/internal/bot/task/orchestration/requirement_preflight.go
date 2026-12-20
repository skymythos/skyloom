package remotetask

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
)

// RequirementSourceIntent is the explicit preflight input. Legacy Documents
// remain supported and are converted deterministically for backend-tdd.
type RequirementSourceIntent = requirement.SourceIntent

// NewRequirementSnapshotResolver composes the preflight seam used by local
// filesystems today and object/connector-backed adapters later. The resolver
// itself never falls back to a live source: unavailable external adapters
// fail the Task before a Sandbox is created.
func NewRequirementSnapshotResolver(store requirement.Store, external requirement.ExternalResolver) RequirementSnapshotResolver {
	resolver := requirement.NewResolver(store, external)
	return func(ctx context.Context, request CreateRequest, taskID string) (requirement.Snapshot, error) {
		if request.RequirementSnapshot != nil {
			return *request.RequirementSnapshot, nil
		}
		return resolver.Freeze(ctx, requirement.Request{TaskID: taskID, Sources: requirementSourceIntents(request)})
	}
}

func (m *Manager) resolveRequirementSnapshot(ctx context.Context, request *CreateRequest, taskID string) error {
	if request == nil || !requiresRequirementSnapshot(request.FlowID, request.FlowVersion) {
		return nil
	}
	if m.resolveRequirements == nil {
		return errors.New("backend-tdd requires a configured requirement snapshot resolver")
	}
	snapshot, err := m.resolveRequirements(ctx, *request, taskID)
	if err != nil {
		return fmt.Errorf("freeze task requirements: %w", err)
	}
	if snapshot.Ref.SnapshotID == "" || snapshot.Ref.SHA256 == "" || len(snapshot.Documents) == 0 {
		return errors.New("requirement snapshot resolver returned an incomplete snapshot")
	}
	request.RequirementSnapshot = &snapshot
	return nil
}

func requiresRequirementSnapshot(flowID, flowVersion string) bool {
	if flowID != "backend-tdd" {
		return false
	}
	major, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(flowVersion), "v"), ".")
	value, err := strconv.Atoi(major)
	return err == nil && value >= 2
}

func requirementSourceIntents(request CreateRequest) []requirement.SourceIntent {
	if request.RequirementSnapshot != nil {
		return nil
	}
	result := make([]requirement.SourceIntent, 0, len(request.Documents)+len(request.WorkItems))
	for index, document := range request.Documents {
		role := requirement.Role(strings.ToLower(strings.TrimSpace(document.Role)))
		if role == "" {
			if index == 0 {
				role = requirement.RolePrimary
			} else {
				role = requirement.RoleSupplemental
			}
		}
		result = append(result, requirement.SourceIntent{ID: fmt.Sprintf("document-%d", index+1), Role: role, Kind: document.Kind, Title: document.Title, Source: document.Source, URI: document.URI, Version: document.Version, Content: document.Content})
	}
	for index, item := range request.WorkItems {
		role := requirement.RoleSupplemental
		if len(result) == 0 && index == 0 {
			role = requirement.RolePrimary
		}
		result = append(result, requirement.SourceIntent{ID: fmt.Sprintf("work-item-%d", index+1), Role: role, Kind: "work-item", Title: item.Title, Source: item.Provider, URI: item.URI, Version: item.Status})
	}
	return result
}
