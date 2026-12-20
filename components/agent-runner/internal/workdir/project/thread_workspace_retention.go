package project

import (
	"context"
	"errors"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// EligibleForAutoGC 判断一条定时只读 worktree 是否允许自动回收（对应 Lean 4 eligibleForAutoGC）。
// 原因：50 GiB 个人云端 PVC 不能无限堆积只读巡检 worktree，但只要包含真实代码改动（hasRepoChanges=true），
// 无论超过保留份数多久都绝不允许自动删除，必须留给用户显式处理。
func EligibleForAutoGC(keepRuns, ageRank int, hasRepoChanges bool) bool {
	if hasRepoChanges {
		return false
	}
	if keepRuns < 1 {
		keepRuns = 1
	}
	return ageRank >= keepRuns
}

// CleanupReadOnlyExcess 按保留份数清理超额的干净只读 worktree；任何存在仓库改动或无法确认干净的线程一律跳过。
// 输入：threads 须按时间从新到旧排序，keepRuns >= 1。
// 输出：cleaned 为已清理线程 ID，skippedDirty 为因存在改动或脏检查受阻而保留的线程 ID。
func (w *ThreadWorkspace) CleanupReadOnlyExcess(ctx context.Context, threads []api.Thread, keepRuns int) (cleaned, skippedDirty []string, err error) {
	if keepRuns < 1 {
		keepRuns = 1
	}
	var errs error
	for idx, thread := range threads {
		if idx < keepRuns {
			continue
		}
		dirty, checkErr := w.threadHasRepositoryChanges(ctx, thread)
		if checkErr != nil || !EligibleForAutoGC(keepRuns, idx, dirty) {
			skippedDirty = append(skippedDirty, thread.ID)
			continue
		}
		if _, cleanErr := w.Cleanup(ctx, thread, false); cleanErr != nil {
			skippedDirty = append(skippedDirty, thread.ID)
			errs = errors.Join(errs, cleanErr)
			continue
		}
		cleaned = append(cleaned, thread.ID)
	}
	return cleaned, skippedDirty, errs
}

func (w *ThreadWorkspace) threadHasRepositoryChanges(ctx context.Context, thread api.Thread) (bool, error) {
	w.mu.RLock()
	manifest, err := w.readManifest(thread)
	w.mu.RUnlock()
	if err != nil {
		return true, err
	}
	for _, repo := range manifest.Thread.Repositories {
		removed, removedErr := w.alreadyRemoved(ctx, manifest, repo)
		if removedErr != nil {
			return true, removedErr
		}
		if removed {
			continue
		}
		dirty, dirtyErr := w.repositoryDirty(ctx, manifest.Thread, repo)
		if dirtyErr != nil || dirty {
			return true, dirtyErr
		}
	}
	return false, nil
}
