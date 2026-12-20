package sandboxprovider

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// RestoreAttempt 只在新 Sandbox 导入时重建工作副本；旧归档从所属 attempt 的冻结 ref 恢复。
func (provider *GitWorktree) RestoreAttempt(ctx context.Context, sandbox Sandbox, request AttemptRequest, revision string) (string, error) {
	if err := validateCodeReference(sandbox.TaskID, request); err != nil {
		return "", err
	}
	if revision != "" {
		output, err := provider.gitCommand(ctx, "-C", provider.config.Repository, "rev-parse", "--verify", snapshotRef(sandbox.TaskID, request)+"^{commit}").CombinedOutput()
		if err != nil || strings.TrimSpace(string(output)) != revision {
			return "", errors.New("restored attempt revision does not match its frozen ref")
		}
	}
	workDir, err := provider.PrepareAttempt(ctx, sandbox, request)
	if err != nil || revision == "" {
		return workDir, err
	}
	if output, err := provider.gitCommand(ctx, "-C", workDir, "reset", "--hard", snapshotRef(sandbox.TaskID, request)).CombinedOutput(); err != nil {
		return "", fmt.Errorf("restore attempt Git worktree: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return workDir, nil
}
