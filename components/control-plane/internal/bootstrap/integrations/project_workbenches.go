package integrations

import (
	"context"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workbench"
)

// RunProjectWorkbenches 使用持久观察目标恢复读取投影，生命周期跟随应用关闭。
func RunProjectWorkbenches(ctx context.Context, app *workspaceagent.Application) {
	workbench.RunObserver(ctx, app.ObserveProjectWorkbench, app.SupportsProjectWorkbenchClaims())
}
