// Package developmentmetrics 定义个人云电脑实例内部采样点与外暴露监控窗口的共享合同。
package developmentmetrics

import "time"

const (
	InternalPath = "/internal/v1/runtime-metrics"

	Window15m = "15m"
	Window1h  = "1h"

	StateRunning     = "running"
	StateStopped     = "stopped"
	StateStarting    = "starting"
	StateUnsupported = "unsupported"
	StateUnavailable = "unavailable"
)

// RuntimePoint 记录单个采样时刻的 CPU 毫核消耗与 cgroup 内存占用字节数。
type RuntimePoint struct {
	Timestamp       time.Time `json:"timestamp"`
	CPUUsedMillis   int64     `json:"cpuUsedMillis"`
	MemoryUsedBytes int64     `json:"memoryUsedBytes"`
}

// RuntimeSnapshot 描述个人云电脑内部端点返回的工作区磁盘占用与近期时序样本。
type RuntimeSnapshot struct {
	SampledAt        time.Time      `json:"sampledAt"`
	StorageUsedBytes int64          `json:"storageUsedBytes"`
	Points           []RuntimePoint `json:"points"`
}

// ValidWindow 判断查询窗口是否属于支持集合（空字符串视为默认 15 分钟）。
func ValidWindow(window string) bool {
	return window == "" || window == Window15m || window == Window1h
}

// NormalizeWindow 将空时间窗归一化为默认的 15 分钟窗口。
func NormalizeWindow(window string) string {
	if window == Window1h {
		return Window1h
	}
	return Window15m
}

// WindowDuration 返回时间窗口对应的回溯时长。
func WindowDuration(window string) time.Duration {
	if NormalizeWindow(window) == Window1h {
		return time.Hour
	}
	return 15 * time.Minute
}
