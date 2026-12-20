package agentconversation

import (
	"context"
	"log/slog"
	"time"
)

// 释放结果未知时先记录失败，再取消原生执行；不能在 handler 内等待自身退出。
func (scope *localSessionTools) failInteractionRelease(ctx context.Context) {
	failCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	request := scope.request
	err := scope.store.failDirectOrInterrupted(failCtx, request.WorkspaceID, request.ConversationID, request.TurnID, "session_interaction_release_failed", "会话交互授权无法安全释放；执行已停止，请稍后重试。")
	if err != nil {
		slog.Error("persist session interaction release failure", "turn", request.TurnID, "error", err)
	}
	scope.server.mu.Lock()
	stop := scope.server.running[request.TurnID]
	scope.server.mu.Unlock()
	if stop != nil {
		stop()
	}
}
