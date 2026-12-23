package integrations

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

// runRunnerDispatchPreparations 只处理 Runner 已领取的授权准备，不领取平台旧账本。
func RunRunnerDispatchPreparations(ctx context.Context, app *workspaceagent.Application) {
	backoff := pollbackoff.NewIdle(time.Second)
	var nextWarning time.Time
	for ctx.Err() == nil {
		worked, err := reconcileRunnerDispatchPreparationsPass(ctx, app)
		if err != nil && ctx.Err() == nil && time.Now().After(nextWarning) {
			nextWarning = time.Now().Add(30 * time.Second)
			slog.Warn("项目本地派发准备未完成，将重试", "error", err)
		}
		if worked {
			backoff.Reset()
		}
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
	}
}

func ReconcileRunnerDispatchPreparations(ctx context.Context, app *workspaceagent.Application) error {
	_, err := reconcileRunnerDispatchPreparationsPass(ctx, app)
	return err
}

func reconcileRunnerDispatchPreparationsPass(ctx context.Context, app *workspaceagent.Application) (bool, error) {
	authorities, err := app.RunnerDispatchAuthorities(ctx)
	if err != nil {
		return false, err
	}
	if len(authorities) == 0 {
		return false, nil
	}
	var result error
	var mu sync.Mutex
	var jobs sync.WaitGroup
	limit := make(chan struct{}, 4)
	for _, authority := range authorities {
		select {
		case limit <- struct{}{}:
		case <-ctx.Done():
			jobs.Wait()
			return true, errors.Join(result, ctx.Err())
		}
		jobs.Go(func() {
			defer func() { <-limit }()
			callCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
			defer cancel()
			callErr := app.ReconcileRunnerDispatchPreparation(callCtx, authority)
			if callErr == nil || errors.Is(callErr, workspaceagent.ErrNotFound) {
				return
			}
			mu.Lock()
			result = errors.Join(result, callErr)
			mu.Unlock()
		})
	}
	jobs.Wait()
	return true, result
}
