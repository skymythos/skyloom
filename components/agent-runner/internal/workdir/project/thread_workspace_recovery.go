package project

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (w *ThreadWorkspace) alreadyRemoved(ctx context.Context, manifest threadManifest, repo api.ThreadRepository) (bool, error) {
	if manifest.Removed[threadRepositoryKey(repo)] {
		return true, nil
	}
	if _, err := os.Lstat(repo.WorktreePath); !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if !manifest.Snapshot {
		return false, os.ErrNotExist
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command, err := threadGitCommand(ctx, w.sourceRepository(manifest.Thread, repo), "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return false, err
	}
	var output limitedRepositoryOutput
	command.Stdout = &output
	if err = command.Run(); err != nil {
		return false, err
	}
	if output.overflow {
		return false, errRepositoryReadRestricted
	}
	for field := range strings.SplitSeq(output.String(), "\x00") {
		if field == "worktree "+repo.WorktreePath || field == "branch refs/heads/skybot/"+manifest.Thread.Name {
			return false, conversations.ErrConflict
		}
	}
	return true, nil
}
