package project

import (
	"context"
	"path"
	"path/filepath"
	"strings"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (w *ThreadWorkspace) planRepository(ctx context.Context, reader *trustedRepositoryReader, thread api.Thread, repositoryPath string) (api.ThreadRepository, error) {
	repo := api.ThreadRepository{Path: repositoryPath, Name: path.Base(repositoryPath), Branch: "skybot/" + thread.Name,
		WorktreePath: filepath.Join(w.threadRoot(thread), "repositories", filepath.FromSlash(repositoryPath))}
	for _, binding := range thread.Context.Project.Repositories {
		if binding.Directory == repositoryPath {
			repo.RemoteURL = binding.RepositoryURL
			break
		}
	}
	if upstreamRepo, ok := inheritedUpstreamRepository(thread, repositoryPath); ok {
		if !trustedOIDPattern.MatchString(upstreamRepo.Head) {
			return api.ThreadRepository{}, conversations.ErrConflict
		}
		if _, err := reader.Run(ctx, "rev-parse", "--verify", upstreamRepo.Head+"^{commit}"); err != nil {
			return api.ThreadRepository{}, conversations.ErrConflict
		}
		if upstreamRepo.Branch != "" {
			repo.BaseBranch = upstreamRepo.Branch
		} else {
			repo.BaseBranch = "upstream"
		}
		repo.Head = upstreamRepo.Head
		return repo, nil
	}
	var head []byte
	var err error
	if repo.RemoteURL != "" {
		repo.BaseBranch, head, err = w.remoteThreadBase(ctx, reader, thread, repo)
	} else {
		// 旧的本地初始化仓库没有远端绑定；保留本地隔离能力，不伪造可发布的远端身份。
		head, err = reader.Run(ctx, "rev-parse", "--verify", "HEAD")
	}
	if err != nil {
		return api.ThreadRepository{}, err
	}
	repo.Head = strings.TrimSpace(string(head))
	return repo, nil
}

func inheritedUpstreamRepository(thread api.Thread, repositoryPath string) (api.ThreadRepository, bool) {
	for _, upstream := range thread.UpstreamDeliveries {
		if !upstream.InheritBase {
			continue
		}
		for _, repo := range upstream.Repositories {
			if repo.Path == repositoryPath {
				return repo, true
			}
		}
	}
	return api.ThreadRepository{}, false
}

func (w *ThreadWorkspace) remoteThreadBase(ctx context.Context, reader *trustedRepositoryReader, thread api.Thread, repo api.ThreadRepository) (string, []byte, error) {
	branch, err := api.ProjectBaseBranch(thread.Context.Project.Instructions)
	if err != nil {
		return "", nil, conversations.ErrInvalid
	}
	record, err := w.syncedRepositoryBase(thread, repo)
	if err != nil {
		return "", nil, err
	}
	if branch != "" && record.Branch != branch || branch == "" && record.Branch != "main" && record.Branch != "master" {
		return "", nil, conversations.ErrConflict
	}
	head, err := reader.Run(ctx, "rev-parse", "--verify", "refs/remotes/origin/"+record.Branch+"^{commit}")
	if err != nil || strings.TrimSpace(string(head)) != record.Head {
		return "", nil, conversations.ErrConflict
	}
	return record.Branch, head, nil
}
