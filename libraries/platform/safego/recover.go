// Package safego 为后台协程提供统一的 panic 恢复与 WaitGroup 托管启动工具。
package safego

import (
	"log/slog"
	"runtime/debug"
	"sync"
)

// Run 执行 fn 并捕获任何未处理 panic，记录任务名称与堆栈防止击穿进程。
func Run(name string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("background task panicked", "task", name, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	fn()
}

// Go 通过 wg.Go 启动受 panic 恢复保护的后台协程。
func Go(wg *sync.WaitGroup, name string, fn func()) {
	wg.Go(func() {
		Run(name, fn)
	})
}
