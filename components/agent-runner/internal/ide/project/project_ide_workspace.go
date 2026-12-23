package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type projectIDEFolder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// prepareProjectIDEWorkspace 将 /project/repositories/repo 显式设为 LSP 根，
// 避免语言扩展只能发现 /project 的一层子目录。首项固定为项目根，保留资料和任意根文件；
// 扩展随后只更新仓库项，避免更换首项触发 Extension Host 重启。
// 新实例原子创建 workspace；已存在的普通文件原样复用，保留 JSONC、settings 和用户额外根。
// 例如只有 repositories/rust 时生成 [项目根, rust]；无 repositories 时仅生成项目根；
// 目录读取失败或 repositories 为符号链接时返回错误，不以空目录掩盖失败。
func prepareProjectIDEWorkspace(base *os.Root, root string) (string, error) {
	const name = "project.code-workspace"
	target := filepath.Join(base.Name(), name)
	if info, err := base.Lstat(name); err == nil {
		if !info.Mode().IsRegular() {
			return "", errors.New("project IDE workspace must be a regular file")
		}
		return target, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	folders, err := projectIDEWorkspaceFolders(root)
	if err != nil {
		return "", err
	}
	document := struct {
		Folders []projectIDEFolder `json:"folders"`
	}{Folders: folders}
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return "", err
	}
	if err := writeProjectIDEFile(base, name, append(data, '\n'), 0o600); err != nil {
		return "", err
	}
	return target, nil
}

func projectIDEWorkspaceFolders(root string) ([]projectIDEFolder, error) {
	folders := []projectIDEFolder{{Name: "项目文件", Path: root}}
	repositories := filepath.Join(root, "repositories")
	info, err := os.Lstat(repositories)
	if errors.Is(err, os.ErrNotExist) {
		return folders, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect project IDE repositories: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("project IDE repositories must be a directory, not a symbolic link")
	}
	entries, err := os.ReadDir(repositories)
	if err != nil {
		return nil, fmt.Errorf("read project IDE repositories: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			folders = append(folders, projectIDEFolder{Name: entry.Name(), Path: filepath.Join(repositories, entry.Name())})
		}
	}
	return folders, nil
}
