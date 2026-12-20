package documentsync

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"
)

type CoordinatorOptions struct {
	WorkerID          string
	LeaseDuration     time.Duration
	HeartbeatInterval time.Duration
	Now               func() time.Time
	NewID             func(string) string
	CheckCurrent      func(context.Context, SourceRoot) error
}

type BatchResult struct {
	RootID string
	Run    SyncRun
	Error  string
	Err    error
}

type Coordinator struct {
	repository    Repository
	provider      Provider
	importer      Importer
	workerID      string
	leaseDuration time.Duration
	heartbeat     time.Duration
	now           func() time.Time
	newID         func(string) string
	checkCurrent  func(context.Context, SourceRoot) error
}

func NewCoordinator(repository Repository, provider Provider, importer Importer, options CoordinatorOptions) (*Coordinator, error) {
	if repository == nil || provider == nil || importer == nil {
		return nil, ErrInvalid
	}
	if blank(options.WorkerID) {
		options.WorkerID = randomID("worker")
	}
	if options.LeaseDuration == 0 {
		options.LeaseDuration = 2 * time.Minute
	}
	if options.LeaseDuration <= 0 || options.HeartbeatInterval < 0 {
		return nil, ErrInvalid
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.NewID == nil {
		options.NewID = randomID
	}
	if options.HeartbeatInterval == 0 {
		options.HeartbeatInterval = min(options.LeaseDuration/3, time.Second)
	}
	return &Coordinator{repository: repository, provider: provider, importer: importer, workerID: options.WorkerID, leaseDuration: options.LeaseDuration, heartbeat: max(options.HeartbeatInterval, time.Nanosecond), now: options.Now, newID: options.NewID, checkCurrent: options.CheckCurrent}, nil
}

func (c *Coordinator) SyncRoots(ctx context.Context, rootIDs []string) []BatchResult {
	results := make([]BatchResult, 0, len(rootIDs))
	for _, id := range rootIDs {
		run, err := c.SyncRoot(ctx, id)
		result := BatchResult{RootID: id, Run: run, Err: err}
		if err != nil {
			result.Error = err.Error()
		}
		results = append(results, result)
	}
	return results
}

func (c *Coordinator) SyncRoot(ctx context.Context, rootID string) (run SyncRun, finalErr error) {
	if blank(rootID) {
		return SyncRun{}, ErrInvalid
	}
	lease, err := c.repository.AcquireLease(ctx, rootID, c.workerID, c.now().UTC(), c.leaseDuration)
	if err != nil {
		return SyncRun{}, err
	}
	defer func() { finalErr = errors.Join(finalErr, c.releaseLease(ctx, lease)) }()
	root, err := c.repository.GetRoot(ctx, rootID)
	if err != nil {
		return SyncRun{}, err
	}
	if err = root.Validate(); err != nil {
		return SyncRun{}, err
	}
	if _, err = c.currentRoot(ctx, root); err != nil {
		return SyncRun{}, err
	}
	running, cancel := context.WithCancelCause(ctx)
	guard := c.startHeartbeat(running, cancel, root, lease)
	defer guard.cancel(nil)
	defer guard.stop()
	session, err := c.openSession(running, root, guard)
	if err != nil {
		return SyncRun{}, err
	}
	err = session.execute(running)
	guard.stop()
	if err != nil {
		cause := context.Cause(running)
		if cause == nil {
			cause = err
		}
		return session.finishFailure(ctx, cause, errors.Join(err, cause))
	}
	return session.run, nil
}

func (c *Coordinator) currentRoot(ctx context.Context, expected SourceRoot) (SourceRoot, error) {
	if err := ctx.Err(); err != nil {
		return SourceRoot{}, err
	}
	current, err := c.repository.GetRoot(ctx, expected.ID)
	if err != nil {
		return SourceRoot{}, err
	}
	if current.Paused || inactiveTask(current.Task) {
		return SourceRoot{}, fmt.Errorf("%w: source is paused or requires configuration", ErrStopped)
	}
	if !sameRootDefinition(expected, current) {
		return SourceRoot{}, fmt.Errorf("%w: source definition changed", ErrStopped)
	}
	if c.checkCurrent != nil {
		if err = c.checkCurrent(ctx, current); err != nil {
			return SourceRoot{}, err
		}
	}
	return current, nil
}

func inactiveTask(task *TaskConfig) bool {
	return task != nil && (task.Deleted || task.MigrationRequired)
}

func sameRootDefinition(left, right SourceRoot) bool {
	return left.ConnectionID == right.ConnectionID && left.Provider == right.Provider && left.WorkspaceID == right.WorkspaceID && left.ProjectID == right.ProjectID && left.ExternalRootID == right.ExternalRootID && left.PollInterval == right.PollInterval && reflect.DeepEqual(left.Task, right.Task)
}

func (c *Coordinator) releaseLease(ctx context.Context, lease Lease) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeCleanupTimeout)
	defer cancel()
	if err := c.repository.ReleaseLease(cleanup, lease); err != nil && !errors.Is(err, ErrLeaseLost) {
		return err
	}
	return nil
}

var _ SourceSyncer = (*Coordinator)(nil)
