package application

import "context"

// contextRunner 是一个运行到 ctx 结束的后台循环。
type contextRunner interface{ Run(context.Context) }

// errorContextRunner 是一个运行到 ctx 结束、并可能返回错误的后台循环。
type errorContextRunner interface{ Run(context.Context) error }

// backgroundWorker 是自己管理 goroutine 的后台 Worker：Start 启动，Close 等待退出。
type backgroundWorker interface {
	Start(context.Context)
	Close()
}

// roleLoops 是角色域的后台任务。automatic 为 nil 时不启动对应任务。
type roleLoops struct {
	automatic     contextRunner
	contributions contextRunner
	chatWorker    backgroundWorker
	cloneWorker   backgroundWorker
	cloneRecovery func(context.Context)
}

// startRoleBackground 按原顺序启动角色自动协作、角色记忆贡献、对话 Worker 和仓库克隆 Worker。
func startRoleBackground(life *lifecycle, ctx context.Context, loops roleLoops) {
	if loops.automatic != nil {
		life.Go("role-automatic", func() { loops.automatic.Run(ctx) })
	}
	life.Go("role-memory-contributions", func() { loops.contributions.Run(ctx) })
	loops.chatWorker.Start(ctx)
	life.OnStop(loops.chatWorker.Close)
	if loops.cloneRecovery != nil {
		life.Go("local-clone-recovery", func() { loops.cloneRecovery(ctx) })
	}
	loops.cloneWorker.Start(ctx)
	life.OnStop(loops.cloneWorker.Close)
}

// learningLoops 是协作回执、对话学习、任务学习、群聊回复和员工形成的后台循环。
// bindSources 在对话学习启动前把来源加载器绑定到记忆蒸馏服务。
type learningLoops struct {
	continuations func(context.Context)
	bindSources   func() error
	conversations func(context.Context)
	tasks         func(context.Context)
	groupReplies  func(context.Context)
	formation     func(context.Context)
}

// startLearningBackground 按原顺序启动学习相关的后台循环。群聊回复使用 coworkCtx，其余使用信号 ctx。
// bindSources 失败时返回启动失败，此时协作回执循环已经启动，与原来的顺序相同。
func startLearningBackground(life *lifecycle, ctx, coworkCtx context.Context, loops learningLoops) error {
	life.Go("collaboration-continuations", func() { loops.continuations(ctx) })
	if err := loops.bindSources(); err != nil {
		return failStartup(1, "configure conversation learning", err)
	}
	life.Go("conversation-learning", func() { loops.conversations(ctx) })
	life.Go("task-learning", func() { loops.tasks(ctx) })
	life.Go("group-chat-replies", func() { loops.groupReplies(coworkCtx) })
	life.Go("employee-formation", func() { loops.formation(ctx) })
	return nil
}
