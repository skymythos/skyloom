package githubwiki

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Read 用已冻结的个人授权读取 Wiki 默认 HEAD，返回同一提交的 UTF-8 正文快照。
// 例如 org/handbook → org/handbook.wiki.git 的默认分支，而非主仓库 main。
// 不 checkout、不执行过滤器；失败/取消时不返回部分快照，临时仓库随后删除。
// 调用方仍须在持久化前 Authorize，并核对 Connector 同步许可及任务当前状态。
func (r *Reader) Read(ctx context.Context, request Request) (snapshot Snapshot, err error) {
	ctx, cancel := context.WithTimeout(ctx, r.options.Timeout)
	defer cancel()
	credential, err := r.resolve(ctx, request, true)
	if err != nil {
		return Snapshot{}, err
	}
	remote, web, err := wikiRemote(credential.Connector.BaseURL, request.Repository)
	if err != nil {
		return Snapshot{}, err
	}
	directory, err := os.MkdirTemp("", "fusion-github-wiki-")
	if err != nil {
		return Snapshot{}, err
	}
	defer func() {
		err = errors.Join(err, os.RemoveAll(directory))
		if err != nil {
			snapshot = Snapshot{}
		}
	}()
	session := newGitSession(directory, credential.Secret)
	if _, err = session.run(ctx, diagnosticLimit, cloneWiki, remote); err != nil {
		return Snapshot{}, err
	}
	if err = checkRepositorySize(directory, r.options.MaxRepositoryBytes); err != nil {
		return Snapshot{}, err
	}
	session.directory = filepath.Join(directory, "repository")
	snapshot, err = r.readSnapshot(ctx, session, web)
	if err != nil {
		return Snapshot{}, err
	}
	if err = r.Authorize(ctx, request); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

func (r *Reader) readSnapshot(ctx context.Context, session gitSession, web string) (Snapshot, error) {
	output, err := session.run(ctx, diagnosticLimit, readHead, "")
	if err != nil {
		return Snapshot{}, err
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) != 2 || !objectIDPattern.MatchString(lines[0]) {
		return Snapshot{}, ErrUnavailable
	}
	committedAt, err := time.Parse(time.RFC3339, lines[1])
	if err != nil {
		return Snapshot{}, fmt.Errorf("%w: invalid commit time", ErrUnavailable)
	}
	documents, err := r.readDocuments(ctx, session, web)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Commit: lines[0], CommittedAt: committedAt.UTC(), Documents: documents}, nil
}

func checkRepositorySize(directory string, maximum int64) error {
	var total int64
	return filepath.WalkDir(directory, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		if total > maximum {
			return fmt.Errorf("%w: temporary Git repository", ErrLimit)
		}
		return nil
	})
}
