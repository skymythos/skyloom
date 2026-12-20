package workspacesync

import (
	"strings"
	"time"
)

// LifecyclePhase 表示个人工作台沙箱的运行阶段。
type LifecyclePhase string

const (
	PhaseRunning   LifecyclePhase = "running"
	PhasePaused    LifecyclePhase = "paused"
	PhaseDestroyed LifecyclePhase = "destroyed"
)

// SleepAction 表示二级休眠策略计算出的动作。
type SleepAction string

const (
	ActionKeepAlive              SleepAction = "keep_alive"
	ActionShortPause             SleepAction = "short_pause"
	ActionDestroyForLongIdle     SleepAction = "destroy_long_idle"
	ActionDestroyForImageUpgrade SleepAction = "destroy_image_upgrade"
)

// WorkspaceRuntimeState 记录工作台生命周期代际状态：
// EnvironmentGeneration 跨休眠/销毁/升级镜像全程保持不变，仅递增底层 SandboxIncarnation（T2 不变式）。
type WorkspaceRuntimeState struct {
	EnvironmentGeneration uint64            `json:"environmentGeneration"`
	SandboxIncarnation    uint64            `json:"sandboxIncarnation"`
	SandboxID             string            `json:"sandboxId"`
	Phase                 LifecyclePhase    `json:"phase"`
	RunningImageDigest    string            `json:"runningImageDigest"`
	VolumeMode            StorageVolumeMode `json:"volumeMode"`
	LastCheckpointID      string            `json:"lastCheckpointId"`
	LastActivityAt        time.Time         `json:"lastActivityAt"`
}

// SleepPolicy 配置二级休眠阈值与集群能力。
type SleepPolicy struct {
	ShortIdleThreshold   time.Duration
	LongIdleThreshold    time.Duration
	ClusterSupportsPause bool
}

// EvaluateSleep 按 T2 状态机决定当前空闲工作台应保持活跃、短空闲 Pause 还是终态 S3 同步后销毁重建。
func EvaluateSleep(state WorkspaceRuntimeState, desiredImageDigest string, now time.Time, policy SleepPolicy) SleepAction {
	if state.Phase != PhaseRunning {
		return ActionKeepAlive
	}
	desired := strings.TrimSpace(desiredImageDigest)
	if desired != "" && strings.TrimSpace(state.RunningImageDigest) != "" && desired != strings.TrimSpace(state.RunningImageDigest) {
		return ActionDestroyForImageUpgrade
	}
	shortIdle := policy.ShortIdleThreshold
	if shortIdle <= 0 {
		shortIdle = DefaultShortIdleThreshold
	}
	longIdle := policy.LongIdleThreshold
	if longIdle <= 0 {
		longIdle = DefaultLongIdleThreshold
	}
	idle := now.UTC().Sub(state.LastActivityAt.UTC())
	if idle >= longIdle {
		return ActionDestroyForLongIdle
	}
	if idle >= shortIdle {
		if policy.ClusterSupportsPause {
			return ActionShortPause
		}
		return ActionDestroyForLongIdle
	}
	return ActionKeepAlive
}

// ApplySleepTransition 在 S3 检查点刷新成功后推进工作台休眠状态，保持 EnvironmentGeneration 恒定不变。
func ApplySleepTransition(state WorkspaceRuntimeState, action SleepAction, checkpointID string) WorkspaceRuntimeState {
	next := state
	if strings.TrimSpace(checkpointID) != "" {
		next.LastCheckpointID = strings.TrimSpace(checkpointID)
	}
	switch action {
	case ActionShortPause:
		next.Phase = PhasePaused
	case ActionDestroyForLongIdle, ActionDestroyForImageUpgrade:
		next.Phase = PhaseDestroyed
		next.SandboxID = ""
	}
	return next
}

// WakeWithFreshSandbox 从暖池领取全新纯净沙箱唤醒工作台（暖池只领不还）：
// 严格保持 EnvironmentGeneration 不变，仅递增 SandboxIncarnation 围栏旧化身并切换至新镜像摘要。
func WakeWithFreshSandbox(state WorkspaceRuntimeState, newSandboxID, imageDigest string, now time.Time) WorkspaceRuntimeState {
	next := state
	if next.EnvironmentGeneration == 0 {
		next.EnvironmentGeneration = 1
	}
	next.SandboxIncarnation++
	next.SandboxID = strings.TrimSpace(newSandboxID)
	next.RunningImageDigest = strings.TrimSpace(imageDigest)
	next.Phase = PhaseRunning
	next.LastActivityAt = now.UTC()
	return next
}

// ResumePausedSandbox 在短空闲 Pause 后恢复原沙箱实例，保持 EnvironmentGeneration 与 SandboxIncarnation 一致。
func ResumePausedSandbox(state WorkspaceRuntimeState, now time.Time) WorkspaceRuntimeState {
	next := state
	next.Phase = PhaseRunning
	next.LastActivityAt = now.UTC()
	return next
}
