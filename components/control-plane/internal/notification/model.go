// Package notification 以持久 topic 水位驱动控制台失效，不传递业务正文。
package notification

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrInvalid 表示缺少身份、依赖或不支持的 topic。
	ErrInvalid = errors.New("invalid notification input")
	// ErrForbidden 表示当前用户已失去工作区或账号访问权。
	ErrForbidden = errors.New("notification access revoked")
	// ErrClosed 表示实例尚未启动或已停止，调用方应重新建连。
	ErrClosed = errors.New("notification service closed")
	// ErrLimit 表示实例订阅预算耗尽，调用方应退避重试。
	ErrLimit = errors.New("notification subscription limit reached")
)

// Scope 必须由认证主体派生；客户端不能指定 UserID。
type Scope struct {
	UserID      string `json:"userId"`
	WorkspaceID string `json:"workspaceId"`
}

// Snapshot 是指定权限范围的完整水位，版本用十进制字符串避免浏览器整数截断。
// Epoch 在建表时生成且重启不变；ConfigEpoch 随共享模式变更递增。
type Snapshot struct {
	Epoch       string            `json:"epoch"`
	ConfigEpoch string            `json:"configEpoch"`
	Versions    map[string]string `json:"versions"`
	Modes       map[string]string `json:"modes"`
	enabled     map[string]bool
	baseModes   map[string]string
}

// Update 携带完整快照或终止原因；Err 非空后本订阅关闭。
// 只保留最新完整向量，所以慢消费者合并也不会遗漏其他 topic 的变化。
type Update struct {
	Snapshot Snapshot
	Err      error
}

// Options 限定实例资源预算；零值使用 1024 个订阅及 30 秒版本对账。
type Options struct {
	MaxSubscriptions  int
	ReconcileInterval time.Duration
	// FollowScope 在首个订阅时启动；最后订阅取消时 ctx 取消，Close 等待其退出。
	// 回调负责完成外部基线后首次调用 SetScopeModes；Subscribe 等待该决定或回调提前退出。
	// 不可脱离 ctx 启动无人回收任务；最后订阅取消及实例停止都会取消 ctx。
	// 回调收到的 Service handle 固定其 scope 代次，旧回调 SetScopeModes 返回 ErrClosed。
	FollowScope func(context.Context, Scope, *Service)
}

// Subscription 注册监听后再读 Initial，避免快照与监听之间的空窗。
// Initial 之后必须继续比较 Updates；Close 可重复调用并立即释放实例预算。
type Subscription struct {
	Initial Snapshot
	Updates <-chan Update
	close   func()
}

// Close 取消本订阅；例如浏览器断开后调用会释放缓冲和订阅名额。
func (s *Subscription) Close() { s.close() }
