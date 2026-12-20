package developmentenvironment

import (
	"context"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

// EvaluateTwoTierSleep 根据 T2 二级休眠策略评估个人工作台应保持运行、短空闲 Pause，还是长空闲/升级销毁重建。
func EvaluateTwoTierSleep(
	state workspacesync.WorkspaceRuntimeState,
	desiredImageDigest string,
	now time.Time,
	policy workspacesync.SleepPolicy,
) workspacesync.SleepAction {
	return workspacesync.EvaluateSleep(state, desiredImageDigest, now, policy)
}

// TransitionTwoTierSleep 先执行 5 层隔离 S3 增量刷盘（自动排除 .ssh 与个人订阅凭据），再推进休眠/销毁状态，
// 全程保持 EnvironmentGeneration 不变，仅由冷唤醒递增 SandboxIncarnation。
func TransitionTwoTierSleep(
	ctx context.Context,
	engine *workspacesync.SyncEngine,
	scope workspacesync.TenantScope,
	state workspacesync.WorkspaceRuntimeState,
	action workspacesync.SleepAction,
	prevManifest *workspacesync.CheckpointManifest,
	files []workspacesync.LocalFile,
) (workspacesync.WorkspaceRuntimeState, workspacesync.SyncResult, error) {
	if engine == nil {
		return state, workspacesync.SyncResult{}, errors.New("workspace sync engine is required")
	}
	if action == workspacesync.ActionKeepAlive {
		return state, workspacesync.SyncResult{}, nil
	}
	inc := max(state.SandboxIncarnation, uint64(1))
	syncRes, err := engine.SyncIncremental(ctx, scope, inc, inc, prevManifest, files)
	if err != nil {
		return state, workspacesync.SyncResult{}, err
	}
	next := workspacesync.ApplySleepTransition(state, action, syncRes.Manifest.CheckpointID)
	return next, syncRes, nil
}
