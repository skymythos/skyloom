package application

import (
	"context"
	"errors"
	"sync"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// Fusion Agents 只在运行创建和结束时发出事件，执行中、待审批和节点完成都没有事件。
// 所以运行卡用扫描刷新：只看还没结束的运行卡，比对运行状态摘要，有变化时登记一次刷新任务。
// 卡片本身就是绑定关系，不另建绑定表；刷新任务由 Bot 引擎以卡片所有人的身份重新鉴权和渲染。
const (
	larkAgentRunScanInterval = 3 * time.Second
	larkAgentRunScanPage     = 100
)

type larkAgentRunCardStore interface {
	ListOpenAgentRunCards(context.Context, string, string, string, time.Time, int) ([]botchannel.Reply, error)
	EnqueueOperation(context.Context, botchannel.Job) error
}

type larkAgentRunDigests interface {
	RunDigest(context.Context, string, string) (string, error)
}

type larkAgentRunWatcher struct {
	store            larkAgentRunCardStore
	runs             larkAgentRunDigests
	provider, tenant string
	now              func() time.Time
	after            string
}

// agentRunWatcher 为一个飞书连接创建运行卡扫描；存储不支持运行卡时返回 nil。
func (channel *larkPlatformChannel) agentRunWatcher(provider, tenant string) *larkAgentRunWatcher {
	store, ok := channel.store.(larkAgentRunCardStore)
	if !ok || channel.agentRuns == nil {
		return nil
	}
	return &larkAgentRunWatcher{store: store, runs: channel.agentRuns, provider: provider, tenant: tenant, now: func() time.Time { return time.Now().UTC() }}
}

// Run 按固定间隔扫描，直到 ctx 结束。nil 扫描器立即返回。
func (watcher *larkAgentRunWatcher) Run(ctx context.Context, interval time.Duration, onError func(error)) {
	if watcher == nil {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := watcher.Scan(ctx); err != nil && ctx.Err() == nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Scan 读取一页未结束的运行卡；运行摘要与卡片展示的摘要不同时登记刷新任务。
// 同一卡片与同一摘要只登记一次，多副本或重复扫描不会重复刷新。
func (watcher *larkAgentRunWatcher) Scan(ctx context.Context) error {
	cards, err := watcher.store.ListOpenAgentRunCards(ctx, watcher.provider, watcher.tenant, watcher.after, watcher.now(), larkAgentRunScanPage)
	if err != nil {
		return err
	}
	watcher.after = ""
	if len(cards) == larkAgentRunScanPage {
		watcher.after = cards[len(cards)-1].ID
	}
	var errs []error
	for _, card := range cards {
		errs = append(errs, watcher.refresh(ctx, card))
	}
	return errors.Join(errs...)
}

func (watcher *larkAgentRunWatcher) refresh(ctx context.Context, card botchannel.Reply) error {
	view := card.View.AgentRun
	digest, err := watcher.runs.RunDigest(ctx, view.WorkspaceID, view.RunID)
	if errors.Is(err, agentsservice.ErrNotFound) {
		return nil
	}
	if err != nil || digest == view.Digest {
		return err
	}
	job, ok := botchannel.AgentRunRefreshJob(card, digest, watcher.now())
	if !ok {
		return nil
	}
	return watcher.store.EnqueueOperation(ctx, job)
}

// runPlatformBot 启动平台 Bot 的任务处理、回复投递和运行卡扫描。
func runPlatformBot(ctx context.Context, wg *sync.WaitGroup, engine *botchannel.Engine, watcher *larkAgentRunWatcher, onError func(error)) {
	safego.Go(wg, "lark.bot.jobs", func() { engine.RunJobs(ctx, onError) })
	safego.Go(wg, "lark.bot.replies", func() { engine.RunReplies(ctx, onError) })
	safego.Go(wg, "lark.bot.run_watcher", func() { watcher.Run(ctx, larkAgentRunScanInterval, onError) })
}
