package application

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type workMergeRequestService struct {
	authority roleAutoAuthority
	store     taskqueue.Store
	git       *gitconnector.Registry
}

func (s workMergeRequestService) ReadWorkMergeRequests(ctx context.Context, p identity.Principal, q taskqueue.MergeRequestQuery) (taskqueue.MergeRequestReport, error) {
	if !q.Valid() {
		return taskqueue.MergeRequestReport{}, taskqueue.ErrInvalid
	}
	if _, err := taskReadOwner(ctx, s.authority, p, q.WorkspaceID); err != nil {
		return taskqueue.MergeRequestReport{}, err
	}
	credentials := map[string]gitconnector.ResolvedCredential{}
	authorize := func(ctx context.Context, source taskqueue.MergeRequestSource) error {
		if s.git == nil || source.CreatedByUserID == "" {
			return gitconnector.ErrSecretUnavailable
		}
		var selection *gitconnector.Selection
		if source.ConnectorID != "" {
			selection = &gitconnector.Selection{ConnectorID: source.ConnectorID}
		}
		credential, err := s.git.ResolveForTask(ctx, source.CreatedByUserID, source.Repository, selection)
		if err != nil {
			return err
		}
		if credential.Anonymous || credential.Secret == "" {
			return gitconnector.ErrSecretUnavailable
		}
		if string(credential.Provider) != source.Provider {
			return errors.New("publication provider mismatch")
		}
		credentials[source.TaskID] = credential
		return nil
	}
	reader := func(ctx context.Context, source taskqueue.MergeRequestSource) (gitconnector.MergeRequestState, error) {
		return s.git.ReadMergeRequest(ctx, credentials[source.TaskID], source.Repository, source.Number)
	}
	return (taskqueue.MergeRequestReporter{Repository: s.store, Authorize: authorize, Read: reader}).Report(ctx, q)
}
