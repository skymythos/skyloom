package project

import (
	"context"
	"errors"
)

// WithWorkspaceCheckpoint 只与文件 API 动作串行，不停止 Agent、终端或 IDE。
// action 从当前目录采集并接受执行；外部程序仍可写，由采集器检测内容变化。
func (e *WorkspaceEditor) WithWorkspaceCheckpoint(ctx context.Context, action func() error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("workspace editor closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return action()
}
