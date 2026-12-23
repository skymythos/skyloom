package conversationworkspace

import (
	"context"
	"time"
)

// grantLifetime 将授权生命周期与接收 RPC 分离。显式正数期限仍有固定上限；
// 零值不限制任务总时长，只在持续无法确认任务仍活动时回收授权，防止丢失接收响应后泄漏。
// confirmActive 只能在已复验身份、权限且读到同一 Turn 仍 queued/running 后调用。
func (c *AgentConversationClient) grantLifetime(ctx context.Context, seconds int) (context.Context, context.CancelFunc, func()) {
	grace := 30 * time.Second
	if seconds > 0 {
		duration := time.Duration(seconds)*time.Second + grace
		if c.lifetimeLimit > 0 && c.lifetimeLimit < duration {
			duration = c.lifetimeLimit
		}
		lifetime, cancel := context.WithTimeout(context.WithoutCancel(ctx), duration)
		return lifetime, cancel, func() {}
	}
	if c.lifetimeLimit > 0 && c.lifetimeLimit < grace {
		grace = c.lifetimeLimit
	}
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	timer := time.AfterFunc(grace, cancel)
	stop := func() { timer.Stop(); cancel() }
	confirm := func() {
		if lifetime.Err() == nil {
			timer.Reset(grace)
		}
	}
	return lifetime, stop, confirm
}
