package lifecycle

import (
	"context"
	"net/http"
	"time"
)

const (
	// DefaultClockWatchInterval 是检测系统墙钟跳变的默认采样周期。
	DefaultClockWatchInterval = 5 * time.Second
	// DefaultClockJumpThreshold 是触发恢复回调的默认正向墙钟跳变阈值。
	DefaultClockJumpThreshold = 2 * time.Minute
)

// WatchWallClockJump 周期性检测系统墙钟正向跳变并在触发时执行回调，直至 ctx 取消。
func WatchWallClockJump(ctx context.Context, interval, threshold time.Duration, onJump func()) {
	watchWallClockJump(ctx, interval, threshold, time.Now, onJump)
}

// WallClockJumpHandler 返回用于在检测到时钟跳变后清理传输连接并刷新活动时间的回调。
func WallClockJumpHandler(activity interface{ Touch() }, transports ...*http.Transport) func() {
	registered := append([]*http.Transport(nil), transports...)
	return func() {
		CloseIdleTransports(registered...)
		if activity != nil {
			activity.Touch()
		}
	}
}

func watchWallClockJump(ctx context.Context, interval, threshold time.Duration, now func() time.Time, onJump func()) {
	if ctx == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultClockWatchInterval
	}
	if threshold <= 0 {
		threshold = DefaultClockJumpThreshold
	}
	if now == nil {
		now = time.Now
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	prevRaw := now()
	prevWall := prevRaw.Round(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			currRaw := now()
			currWall := currRaw.Round(0)
			if detectWallClockJump(prevRaw, prevWall, currRaw, currWall, interval, threshold) && onJump != nil {
				onJump()
			}
			prevRaw = currRaw
			prevWall = currWall
		}
	}
}

func detectWallClockJump(prevRaw, prevWall, currRaw, currWall time.Time, interval, threshold time.Duration) bool {
	wallElapsed := currWall.Sub(prevWall)
	if wallElapsed < threshold {
		return false
	}
	monoElapsed := currRaw.Sub(prevRaw)
	if wallElapsed-monoElapsed >= threshold {
		return true
	}
	return wallElapsed >= interval+threshold
}
