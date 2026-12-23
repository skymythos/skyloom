package application

import (
	"context"
	"log/slog"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// lifecycle 记录控制面装配过程登记的关闭函数和后台任务。
// 关闭函数按登记的相反顺序执行，与原来的 defer 语义一致；后台任务出错只记日志，不停止服务。
type lifecycle struct {
	mu         sync.Mutex
	ctx        context.Context
	cancel     context.CancelFunc
	stops      []func()
	background []string
	closed     bool
}

func newLifecycle() *lifecycle {
	ctx, cancel := context.WithCancel(context.Background())
	return &lifecycle{ctx: ctx, cancel: cancel}
}

// Context 返回随 lifecycle.Close 取消的应用生命周期上下文。
func (l *lifecycle) Context() context.Context {
	if l == nil || l.ctx == nil {
		return context.Background()
	}
	return l.ctx
}

func defaultContext(ctx context.Context) context.Context {
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

// OnStop 按参数顺序登记关闭函数，等同于依次写多条 defer。函数值在登记时求值，与 defer f(x) 相同。
func (l *lifecycle) OnStop(fns ...func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stops = append(l.stops, fns...)
}

// Go 立即在新的 goroutine 中运行 fn（带 panic 恢复），并记录任务名字。
func (l *lifecycle) Go(name string, fn func()) {
	l.mu.Lock()
	l.background = append(l.background, name)
	l.mu.Unlock()
	go safego.Run(name, fn)
}

// GoAndWait 立即启动 fn，并登记一个关闭函数：关闭时等待 fn 返回。
func (l *lifecycle) GoAndWait(name string, fn func()) {
	done := make(chan struct{})
	l.Go(name, func() {
		defer close(done)
		fn()
	})
	l.OnStop(func() { <-done })
}

// Close 按后进先出顺序执行全部关闭函数，只执行一次。
// 每个函数通过 defer 执行，所以某个函数 panic 时其余函数仍会执行，与原来的多个 defer 相同。
func (l *lifecycle) Close() {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	cancel := l.cancel
	stops := l.stops
	l.stops = nil
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, fn := range stops {
		defer fn()
	}
}

// discardError 把返回 error 的关闭函数转换为 OnStop 可接受的形式，并忽略错误，与原来的 defer x.Close() 相同。
// 方法值在调用 discardError 时求值，所以接收者与 defer 登记时相同。
func discardError(fn func() error) func() {
	return func() { _ = fn() }
}

// warnError 返回一个把后台任务错误记为 Warn 日志的回调，日志形状与原来的内联回调相同。
func warnError(message string) func(error) {
	return func(err error) { slog.Warn(message, "error", err) }
}
