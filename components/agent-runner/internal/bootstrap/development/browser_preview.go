package development

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/browserpreview"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimefeature"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// configureBrowserPreview 装配默认关闭的独立人工预览，不影响自动化浏览器与普通会话可用性。
func configureBrowserPreview(ctx context.Context, mux *http.ServeMux, owner string, generation uint64, activity *runtimeactivity.Tracker, files browserpreview.FileRootResolver) (*browserpreview.Service, func()) {
	cache, err := runtimefeature.NewBrowserDriver(runtimefeature.Root("/home/fusion"))
	if err != nil {
		slog.Warn("browser preview unavailable")
		mux.Handle(runnerv1.BrowserPreviewPrefix+"/", browserpreview.Handler(nil, owner, generation))
		return nil, func() {}
	}
	engine := &browserpreview.Engine{Cache: cache, Root: "/home/fusion/.fusion/browser-preview", ResolveFiles: files, ImportDownload: browserPreviewDownloadImporter(mux, owner, generation)}
	service, err := browserpreview.New(browserpreview.Config{Context: ctx, Driver: engine})
	if err != nil {
		slog.Warn("browser preview unavailable")
		mux.Handle(runnerv1.BrowserPreviewPrefix+"/", browserpreview.Handler(nil, owner, generation))
		return nil, func() {}
	}
	mux.Handle(runnerv1.BrowserPreviewPrefix+"/", browserpreview.Handler(service, owner, generation))
	trackBrowserPreview(service, activity)
	return service, service.Close
}

func trackBrowserPreview(service *browserpreview.Service, activity *runtimeactivity.Tracker) {
	activity.AddSource(func() (bool, error) {
		status := service.Status()
		return browserPreviewPreparing(status.State) || service.Active(), nil
	})
}

func browserPreviewPreparing(state string) bool {
	switch state {
	case "downloading", "starting", "stopping":
		return true
	default:
		return false
	}
}
