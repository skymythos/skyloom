package development

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimefeature"
)

// configureRuntimeFeatures 将可选功能故障限制在其自身入口，不阻止普通 Agent、终端和工作区启动。
func configureRuntimeFeatures(ctx context.Context, mux *http.ServeMux, owner string, generation uint64, activity *runtimeactivity.Tracker) func() {
	return configureRuntimeFeatureHandler(ctx, mux, owner, generation, activity, runtimefeature.Root("/home/fusion"), openBrowserFeature)
}

func openBrowserFeature(ctx context.Context, root string) (*runtimefeature.Manager, error) {
	driver, err := runtimefeature.NewBrowserDriver(root)
	if err != nil {
		return nil, err
	}
	return runtimefeature.Open(ctx, root, driver)
}

func configureRuntimeFeatureHandler(ctx context.Context, mux *http.ServeMux, owner string, generation uint64, activity *runtimeactivity.Tracker, root string, open func(context.Context, string) (*runtimefeature.Manager, error)) func() {
	manager, err := open(ctx, root)
	if err != nil {
		slog.Warn("optional browser feature unavailable")
		mux.Handle(runtimefeature.Prefix, runtimefeature.Handler(nil, owner, generation))
		return func() {}
	}
	mux.Handle(runtimefeature.Prefix, runtimefeature.Handler(manager, owner, generation))
	activity.AddSource(func() (bool, error) {
		status, err := manager.Status()
		return status.State == "downloading" || status.State == "starting" || status.State == "stopping" || status.State == "uninstalling", err
	})
	return manager.Close
}
