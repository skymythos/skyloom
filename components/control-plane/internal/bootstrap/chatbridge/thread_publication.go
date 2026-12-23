package chatbridge

import (
	"context"
	"errors"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

type ThreadMergeRequestPublisher struct{ Registry *gitconnector.Registry }

func (p ThreadMergeRequestPublisher) PublishThreadMergeRequest(ctx context.Context, user string, publication workspaceagent.ThreadPublication) (workspaceagent.ThreadPublicationResult, error) {
	if p.Registry == nil {
		return workspaceagent.ThreadPublicationResult{}, workspaceagent.ErrCapabilityUnavailable
	}
	credential, err := p.Registry.ResolveForClone(ctx, user, publication.RepositoryURL, publication.ConnectorID)
	if err != nil || credential.Anonymous || credential.Secret == "" {
		return workspaceagent.ThreadPublicationResult{}, workspaceagent.ErrCapabilityUnavailable
	}
	state, err := p.Registry.CreateMergeRequest(ctx, credential, gitconnector.MergeRequestPublication{
		RepositoryURL: publication.RepositoryURL, Branch: publication.Branch, BaseBranch: publication.BaseBranch,
		Head: publication.Head, Title: publication.Title, Body: publication.Body,
	})
	if err != nil {
		if errors.Is(err, gitconnector.ErrRevisionConflict) {
			return workspaceagent.ThreadPublicationResult{}, workspaceagent.ErrConflict
		}
		return workspaceagent.ThreadPublicationResult{}, workspaceagent.ErrCapabilityUnavailable
	}
	return workspaceagent.ThreadPublicationResult{Provider: string(state.Provider), Number: state.Number, URL: state.URL,
		Branch: publication.Branch, BaseBranch: publication.BaseBranch, Head: publication.Head}, nil
}
