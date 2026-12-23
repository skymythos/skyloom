package documentsync

import (
	"context"
	"errors"
)

func (s *syncSession) finishFailure(ctx context.Context, cause, reported error) (SyncRun, error) {
	s.run.FinishedAt, s.run.Failure = s.finishedTime(s.run), cause.Error()
	s.run.Status = failureStatus(cause)
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeCleanupTimeout)
	defer cancel()
	write := func(scoped context.Context) error {
		current, err := s.coordinator.repository.GetRoot(scoped, s.root.ID)
		if err != nil {
			return err
		}
		if sameRootDefinition(current, s.root) {
			current.LastSyncAt, current.LastError = timePointer(s.run.FinishedAt), cause.Error()
			if s.run.Status == RunAuthorizationFailed {
				current.Status = RootAuthorizationFailed
			}
		}
		_, err = s.coordinator.repository.Commit(scoped, CommitRequest{Root: current, Run: s.run, Expected: current.Revision, Lease: s.guard.snapshot()})
		if errors.Is(err, ErrLeaseLost) {
			if recorder, ok := s.coordinator.repository.(stoppedRunRecorder); ok {
				return recorder.RecordStoppedRun(scoped, s.run, s.guard.snapshot())
			}
		}
		return err
	}
	var err error
	if repository, ok := s.coordinator.repository.(TaskRepository); ok {
		err = repository.WithRootWrite(cleanup, s.root.ID, write)
	} else {
		err = write(cleanup)
	}
	return s.run, errors.Join(reported, err)
}

func failureStatus(cause error) RunStatus {
	if errors.Is(cause, ErrAuthorization) {
		return RunAuthorizationFailed
	}
	if errors.Is(cause, ErrStopped) || errors.Is(cause, ErrRevision) || errors.Is(cause, ErrLeaseLost) || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return RunStopped
	}
	return RunFailed
}
