package flowcatalog

import (
	"context"
	"fmt"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
)

func (catalog *Catalog) visibleFlow(ctx context.Context, workspaceID string, reference flowplanner.ReleaseReference) (flowregistry.Definition, error) {
	if reference.WorkspaceID == "" {
		return catalog.flows.GetPublished(ctx, workspaceID, reference.Name)
	}
	definitions, err := catalog.flows.ListPublished(ctx, workspaceID)
	if err != nil {
		return flowregistry.Definition{}, err
	}
	return flowregistry.SelectDefinition(definitions, workspaceID, reference.Name, reference.WorkspaceID)
}

func referencedWorkNodeRelease(definition stageregistry.Definition, reference flowspec.WorkNodeReference) (stageregistry.Release, error) {
	version := reference.Version
	alias := version == "" || version == "latest"
	if alias {
		version = definition.Tags["latest"]
	}
	if version == "" {
		return stageregistry.Release{}, fmt.Errorf("%w: WorkNode %s has no latest tag", ErrReleaseNotFound, reference.Name)
	}
	for _, release := range definition.Releases {
		if release.Version != version {
			continue
		}
		if !alias && release.Digest != reference.Digest {
			return stageregistry.Release{}, fmt.Errorf("%w: WorkNode %s@%s", ErrReleaseDigestChanged, reference.Name, version)
		}
		return release, nil
	}
	return stageregistry.Release{}, fmt.Errorf("%w: WorkNode %s@%s", ErrReleaseNotFound, reference.Name, version)
}

func visibleWorkNodeCandidate(definition stageregistry.Definition, release stageregistry.Release, workspaceID string) flowplanner.WorkNodeCandidate {
	candidate := workNodeCandidate(definition.Name, release)
	if definition.WorkspaceID != workspaceID {
		candidate.Reference.WorkspaceID = definition.WorkspaceID
	}
	return candidate
}
