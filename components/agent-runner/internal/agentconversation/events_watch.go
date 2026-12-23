package agentconversation

import (
	"context"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// WatchEvents 保持 Events 的游标和 limit 合同，只在没有持久事件时等待提交唤醒。
// 先注册再读取可覆盖注册前后交错的提交；唤醒可合并，事件始终从持久日志完整追页。
// after=42,limit=256 → 最多 256 条 cursor>42 的原始事件；空闲 25 秒 → []，取消 → ctx 错误。
// 单个 Turn 终态只是一个持久事件，不关闭会话订阅，后续 Turn 仍能从相同 cursor 继续。
func (s *Store) WatchEvents(ctx context.Context, workspace, conversation string, after uint64, limit int) ([]api.Event, error) {
	return s.watchEvents(ctx, workspace, conversation, after, limit, 25*time.Second)
}

func (s *Store) watchEvents(ctx context.Context, workspace, conversation string, after uint64, limit int, idleTimeout time.Duration) ([]api.Event, error) {
	timer := time.NewTimer(idleTimeout)
	defer timer.Stop()
	for {
		wake, release := s.stateChanges.subscribeScope(wakeScope{"events", conversation})
		events, err := s.Events(ctx, workspace, conversation, after, limit)
		if err != nil || len(events) > 0 {
			release()
			return events, err
		}
		select {
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		case <-timer.C:
			release()
			return s.Events(ctx, workspace, conversation, after, limit)
		case <-wake:
		}
		release()
	}
}
