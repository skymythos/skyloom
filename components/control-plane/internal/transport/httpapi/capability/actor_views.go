package capabilityhttp

import (
	"context"
	"strings"

	"github.com/google/uuid"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
)

type capabilityView struct {
	capabilityregistry.Capability
	OwnerDisplayName     string `json:"ownerDisplayName,omitempty"`
	UpdatedByDisplayName string `json:"updatedByDisplayName,omitempty"`
}

type skillDraftSummaryView struct {
	skillworkspace.DraftSummary
	OwnerDisplayName     string `json:"ownerDisplayName,omitempty"`
	UpdatedByDisplayName string `json:"updatedByDisplayName,omitempty"`
}

type actorIDs struct {
	ownerUserID string
	owner       string
	updatedBy   string
}

func resolveActorDisplayNames(ctx context.Context, lookup PublisherNames, rawIDs []string) map[string]string {
	if lookup == nil || len(rawIDs) == 0 {
		return map[string]string{}
	}
	seen := make(map[string]struct{}, len(rawIDs))
	ids := make([]string, 0, len(rawIDs))
	for _, id := range rawIDs {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if _, err := uuid.Parse(trimmed); err != nil {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		ids = append(ids, trimmed)
	}
	if len(ids) == 0 {
		return map[string]string{}
	}
	names, err := lookup.ResolveDisplayNames(ctx, ids)
	if err != nil || names == nil {
		return map[string]string{}
	}
	return names
}

func projectActorDisplayViews[T any, V any](
	ctx context.Context,
	lookup PublisherNames,
	items []T,
	extract func(T) actorIDs,
	build func(item T, ownerDisplayName, updatedByDisplayName string) V,
) []V {
	rawIDs := make([]string, 0, len(items)*3)
	for _, item := range items {
		ids := extract(item)
		rawIDs = append(rawIDs, ids.ownerUserID, ids.owner, ids.updatedBy)
	}
	names := resolveActorDisplayNames(ctx, lookup, rawIDs)
	views := make([]V, 0, len(items))
	for _, item := range items {
		ids := extract(item)
		ownerDisplayName := names[strings.TrimSpace(ids.ownerUserID)]
		if ownerDisplayName == "" {
			ownerDisplayName = names[strings.TrimSpace(ids.owner)]
		}
		views = append(views, build(item, ownerDisplayName, names[strings.TrimSpace(ids.updatedBy)]))
	}
	return views
}

func capabilityDisplayViews(ctx context.Context, lookup PublisherNames, items []capabilityregistry.Capability) []capabilityView {
	return projectActorDisplayViews(ctx, lookup, items,
		func(item capabilityregistry.Capability) actorIDs {
			return actorIDs{ownerUserID: item.OwnerUserID, owner: item.Owner, updatedBy: item.UpdatedBy}
		},
		func(item capabilityregistry.Capability, ownerDisplayName, updatedByDisplayName string) capabilityView {
			return capabilityView{Capability: item, OwnerDisplayName: ownerDisplayName, UpdatedByDisplayName: updatedByDisplayName}
		},
	)
}

type skillDraftDetailView struct {
	skillworkspace.Draft
	OwnerDisplayName     string `json:"ownerDisplayName,omitempty"`
	UpdatedByDisplayName string `json:"updatedByDisplayName,omitempty"`
}

func skillDraftDetailDisplayView(ctx context.Context, lookup PublisherNames, item skillworkspace.Draft) skillDraftDetailView {
	return projectActorDisplayViews(ctx, lookup, []skillworkspace.Draft{item},
		func(d skillworkspace.Draft) actorIDs {
			return actorIDs{ownerUserID: d.OwnerUserID, owner: d.Owner, updatedBy: d.UpdatedBy}
		},
		func(d skillworkspace.Draft, ownerDisplayName, updatedByDisplayName string) skillDraftDetailView {
			return skillDraftDetailView{Draft: d, OwnerDisplayName: ownerDisplayName, UpdatedByDisplayName: updatedByDisplayName}
		},
	)[0]
}

func skillDraftDisplayViews(ctx context.Context, lookup PublisherNames, items []skillworkspace.DraftSummary) []skillDraftSummaryView {
	return projectActorDisplayViews(ctx, lookup, items,
		func(item skillworkspace.DraftSummary) actorIDs {
			return actorIDs{ownerUserID: item.OwnerUserID, owner: item.Owner, updatedBy: item.UpdatedBy}
		},
		func(item skillworkspace.DraftSummary, ownerDisplayName, updatedByDisplayName string) skillDraftSummaryView {
			return skillDraftSummaryView{DraftSummary: item, OwnerDisplayName: ownerDisplayName, UpdatedByDisplayName: updatedByDisplayName}
		},
	)
}
