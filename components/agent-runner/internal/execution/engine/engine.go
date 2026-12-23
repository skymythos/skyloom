// Package engine 统一 Runner 的依赖推进、并发准入和 worker 回收。
// 通用 DAG 调度循环由 libraries/dagengine 持有，这里通过类型别名保持既有调用边界稳定。
package engine

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
)

// State 是调用方权威状态在一次调度观察中的投影，不参与持久化。
type State = dagengine.State

const (
	Pending   = dagengine.Pending
	Running   = dagengine.Running
	Succeeded = dagengine.Succeeded
	Failed    = dagengine.Failed
	Blocked   = dagengine.Blocked
	Canceled  = dagengine.Canceled
)

// Node 只包含调度依赖；产物引用的祖先校验仍由 contracts 承担。
type Node = dagengine.Node

// Policy 决定完成结果何时可解锁下一轮准入。
type Policy = dagengine.Policy

// Hooks 的状态操作均由调度协程串行调用，只有 Prepare 返回的工作函数并发执行。
type Hooks[T any] = dagengine.Hooks[T]

// Run 使用同一个完成驱动循环推进冻结图，返回前回收所有已启动工作。
func Run[T any](ctx context.Context, nodes []Node, policy Policy, hooks Hooks[T]) error {
	return dagengine.Run(ctx, nodes, policy, hooks)
}
