package interaction

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Processor 领取并处理一个持久单元；空队列返回 false，不是运行故障。
type Processor interface {
	ProcessOne(context.Context) (bool, error)
}
type SourceScanner interface {
	ScanPage(context.Context, string, int) (string, error)
}

// Runtime 只调度已装配的来源与持久工作者。每页扫描有界，来源离线不阻塞操作回执恢复。
type Runtime struct {
	Operations    Processor
	Notifications Processor
	Deliveries    Processor
	Scanner       SourceScanner
}

// Start 返回取消并等待所有循环退出的函数；数据库必须在它完成之后关闭。
func (r Runtime) Start(parent context.Context) func() {
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	launch := func(fn func()) { wg.Add(1); go func() { defer wg.Done(); fn() }() }
	if r.Operations != nil {
		for range 4 {
			launch(func() { processLoop(ctx, "operations", r.Operations) })
		}
	}
	if r.Notifications != nil {
		launch(func() { processLoop(ctx, "notification_planning", r.Notifications) })
	}
	if r.Deliveries != nil {
		for range 2 {
			launch(func() { processLoop(ctx, "deliveries", r.Deliveries) })
		}
	}
	if r.Scanner != nil {
		launch(func() { scanLoop(ctx, r.Scanner) })
	}
	return func() { cancel(); wg.Wait() }
}
func processLoop(ctx context.Context, kind string, p Processor) {
	for ctx.Err() == nil {
		callCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
		worked, err := p.ProcessOne(callCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		delay := 100 * time.Millisecond
		if err != nil {
			slog.Warn("interaction worker deferred", "kind", kind)
			delay = 3 * time.Second
		} else if !worked {
			delay = time.Second
		}
		if !waitFor(ctx, delay) {
			return
		}
	}
}
func scanLoop(ctx context.Context, s SourceScanner) {
	cursor := ""
	for ctx.Err() == nil {
		scanCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		next, err := s.ScanPage(scanCtx, cursor, 10)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Warn("interaction source scan is partial")
		}
		// 错误页由下轮完整遍历补齐，不把临时失联变成已取消或完整覆盖。
		cursor = next
		delay := time.Second
		if cursor == "" {
			delay = 15 * time.Second
		}
		if !waitFor(ctx, delay) {
			return
		}
	}
}
func waitFor(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
