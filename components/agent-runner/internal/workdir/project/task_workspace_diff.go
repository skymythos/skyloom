package project

import (
	"context"
	"encoding/json"
	"os"
)

// diff 使用当前 Git HEAD 与当前文件，与 Bot 共用变更解析，不维护 Task 代码基线。
func (f *TaskWorkspaceFiles) diff(ctx context.Context, root *os.Root, operation string, raw json.RawMessage) (any, error) {
	var query struct {
		Path string `json:"path,omitempty"`
	}
	if err := decodeTaskPayload(raw, &query); err != nil {
		return nil, err
	}
	if operation == "diff" && !validSessionFilePath(query.Path) {
		return nil, taskFileInvalid()
	}
	reader, err := newTrustedRepositoryReader(ctx, root.Name(), f.root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	repo := describeTrustedRepository(ctx, reader, ".")
	repo.Name = "workspace"
	files, truncated, err := readTrustedRepositoryChanges(ctx, reader, repo.Head)
	if err != nil {
		return nil, err
	}
	if operation == "changes" {
		return sessionRepositoryChangesResponse{Repository: repo, Files: files, Truncated: truncated}, nil
	}
	for _, file := range files {
		if file.Path == query.Path {
			return readTrustedRepositoryDiff(ctx, reader, repo.Head, file)
		}
	}
	return nil, os.ErrNotExist
}
