package pollbackoff

import (
	"context"
	"time"
)

// SleepContext 等待指定时长或直到上下文取消；d <= 0 时只检查 ctx.Err()。
func SleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
