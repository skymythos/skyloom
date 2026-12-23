package application

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
	"time"
)

// runProjectThreadDispatches 的生命周期由应用监督；每次只领取一个动作，不依赖页面或模型请求。
func runProjectThreadDispatches(ctx context.Context, app *workspaceagent.Application) {
	backoff := pollbackoff.NewIdle(time.Second)
	var nextWarning time.Time
	for ctx.Err() == nil {
		err := app.ReconcileProjectDispatches(ctx)
		if err == nil {
			backoff.Reset()
		} else if !errors.Is(err, workspaceagent.ErrNotFound) && ctx.Err() == nil && time.Now().After(nextWarning) {
			nextWarning = time.Now().Add(30 * time.Second)
			slog.Warn("项目派发对账暂未完成，将按持久状态重试", "error", err)
		}
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
	}
}

func projectDispatchMachineResolver(pool *pgxpool.Pool) func(context.Context, string, string, string, string) (string, error) {
	return func(ctx context.Context, user, workspace, project, parent string) (string, error) {
		store := &environment.PostgresStore{Pool: pool}
		for _, resource := range []struct{ kind, id string }{{"conversation", parent}, {"project", project}} {
			binding, ok, err := store.Get(ctx, user, resource.kind, resource.id)
			if err != nil {
				return "", err
			}
			if ok {
				if binding.WorkspaceID != workspace {
					return "", workspaceagent.ErrForbidden
				}
				return binding.MachineID, nil
			}
		}
		machine, _ := environment.Selected(ctx)
		return machine, nil
	}
}
