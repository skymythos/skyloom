package application

import (
	"context"
	"log/slog"
	"time"
)

// coworkEventWorkers 是 Cowork 事件队列的两个后台 Worker。
type coworkEventWorkers interface {
	Worker(context.Context)
	DeliveryWorker(context.Context)
}

// coworkRunWorker 是执行 Cowork 流程运行的后台 Worker。
type coworkRunWorker interface{ Worker(context.Context) }

// startCoworkBackground 用 coworkCtx 启动 Cowork 事件处理、事件投递和流程运行 Worker。
func startCoworkBackground(life *lifecycle, coworkCtx context.Context, events coworkEventWorkers, runs coworkRunWorker) {
	life.Go("cowork-events-worker", func() { events.Worker(coworkCtx) })
	life.Go("cowork-events-delivery-worker", func() { events.DeliveryWorker(coworkCtx) })
	life.Go("cowork-worker", func() { runs.Worker(coworkCtx) })
}

// larkControllerLoop 是飞书长连接控制器。kick 收到信号时控制器立即重新读取配置。
type larkControllerLoop interface {
	Run(ctx context.Context, interval time.Duration, kick <-chan struct{})
}

// connectorLoops 是连接器域的后台任务。lark 和 documents 为 nil 时不启动对应任务。
type connectorLoops struct {
	lark      larkControllerLoop
	signal    *larkConfigSignal
	documents errorContextRunner
}

// startConnectorBackground 启动飞书控制器和文档同步调度器。
// 飞书控制器在关闭时被等待；文档同步调度器意外退出时调用 stop 停止整个进程。
// 飞书控制器只在 ctx 结束时返回，所以在等待之后登记 stop：关闭时先取消 ctx，再等待控制器，
// 否则没有收到停止信号就关闭时（例如 Console 端口被占用）会永远阻塞。
func startConnectorBackground(life *lifecycle, ctx context.Context, stop func(), loops connectorLoops) {
	if loops.lark != nil {
		life.GoAndWait("lark-controller", func() { loops.lark.Run(ctx, 15*time.Second, loops.signal.kicks) })
		life.OnStop(stop)
	}
	if loops.documents != nil {
		life.Go("document-sync-scheduler", func() {
			if syncErr := loops.documents.Run(ctx); syncErr != nil && ctx.Err() == nil {
				slog.Error("document sync scheduler stopped", "error", syncErr)
				stop()
			}
		})
	}
}

// developmentReconcilers 是个人开发环境的生命周期和托管服务健康协调器。
type developmentReconcilers interface {
	RunLifecycleReconciler(ctx context.Context, interval time.Duration, report func(error))
	RunManagedServiceHealthReconciler(ctx context.Context, interval time.Duration, report func(error))
}

// startDevelopmentBackground 启动个人开发环境的两个协调器。
func startDevelopmentBackground(life *lifecycle, ctx context.Context, development developmentReconcilers) {
	life.Go("development-environment-lifecycle-reconciler", func() {
		development.RunLifecycleReconciler(ctx, time.Minute, warnError("reconcile personal Development Environment lifecycle"))
	})
	life.Go("development-environment-health-reconciler", func() {
		development.RunManagedServiceHealthReconciler(ctx, 15*time.Second, warnError("probe personal Development Environment managed services"))
	})
}

// intervalRunner 是按固定间隔运行、把错误交给回调的后台循环。
type intervalRunner interface {
	Run(ctx context.Context, interval time.Duration, onError func(error))
}

// batchRelay 是按固定间隔、每次最多处理 limit 条记录的后台中继。
type batchRelay interface {
	Run(ctx context.Context, interval time.Duration, limit uint, onError func(error))
}

// startMemoryBackground 启动记忆蒸馏、对话记忆证据中继和任务记忆贡献中继。
func startMemoryBackground(life *lifecycle, ctx context.Context, evidence, contributions batchRelay) {
	life.Go("memory-evidence-relay", func() {
		evidence.Run(ctx, time.Second, 20, warnError("relay Workspace Agent Memory Evidence"))
	})
	life.Go("task-memory-contribution-relay", func() {
		contributions.Run(ctx, time.Second, 20, warnError("relay Task Memory Contribution"))
	})
}
