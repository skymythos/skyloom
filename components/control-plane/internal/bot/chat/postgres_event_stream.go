package workspaceagent

import (
	"context"
	"time"
)

// SetEventWake 在服务启动前注入实例共享 LISTEN 分发器；运行期间不能重新赋值。
// SubscribeEvents 先注册精确会话唤醒再读 cursor，避免提交落在快照与监听之间。
// 未配置时订阅返回 ErrInvalid；不恢复原先每条连接 100ms 查询的隐式路径。
func (r *PostgresRepository) SetEventWake(source func(context.Context, string) (<-chan struct{}, func(), error)) {
	r.eventWake = source
}

type conversationEventStream struct {
	userID, workspaceID, conversationID string
	cursor                              uint64
	wake                                <-chan struct{}
	release                             func()
	destination                         chan<- Event
}

// streamConversationEvents 仅在提交唤醒或 30 秒漏唤醒恢复时补读持久日志。
// 每批最多 256 条；满批继续读到尾，不把通知合并误解为可以丢弃正文事件。
func (r *PostgresRepository) streamConversationEvents(ctx context.Context, stream conversationEventStream) {
	defer close(stream.destination)
	defer stream.release()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		events, err := r.conversationEventsAfter(ctx, stream.userID, stream.workspaceID, stream.conversationID, stream.cursor)
		if err != nil {
			return
		}
		if !stream.deliver(ctx, events) {
			return
		}
		if len(events) == 256 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case _, ok := <-stream.wake:
			if !ok {
				return
			}
		case <-ticker.C:
		}
	}
}

func (stream *conversationEventStream) deliver(ctx context.Context, events []Event) bool {
	for _, event := range events {
		select {
		case stream.destination <- event:
			stream.cursor = event.Cursor
		case <-ctx.Done():
			return false
		}
	}
	return true
}
