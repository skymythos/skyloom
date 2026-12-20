package workspaceagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type dispatchRepositoryError struct {
	message   string
	available []string
}

func (e *dispatchRepositoryError) Error() string { return e.message }
func (e *dispatchRepositoryError) Unwrap() error { return ErrInvalid }

// MCP 保持内部错误脱敏；已知的仓库参数拒绝单独返回结构化事实，使模型能修正后再派发。
// rejected 明确表示未登记新工作，不能把工具传输成功解释为派发已受理。
func dispatchRepositoryRejection(err error) (json.RawMessage, bool) {
	var invalid *dispatchRepositoryError
	if !errors.As(err, &invalid) {
		return nil, false
	}
	return dispatchPayload(struct {
		Status                string   `json:"status"`
		Code                  string   `json:"code"`
		Message               string   `json:"message"`
		AvailableRepositories []string `json:"availableRepositories"`
	}{"rejected", "invalid_repository_selection", invalid.message, append([]string{}, invalid.available...)}), true
}

func validateDispatchRepositoryPaths(selected []string) error {
	for i, repository := range selected {
		if !api.ValidRepositoryPath(repository) {
			return &dispatchRepositoryError{message: fmt.Sprintf("仓库路径 %q 无效；请使用 project_repositories__v1 返回的完整 checkout 相对路径", repository)}
		}
		for _, previous := range selected[:i] {
			if repository == previous || strings.HasPrefix(repository, previous+"/") || strings.HasPrefix(previous, repository+"/") {
				return &dispatchRepositoryError{message: fmt.Sprintf("仓库路径 %q 与 %q 重复或相互包含；一次派发只能选择独立的 checkout", repository, previous)}
			}
		}
	}
	return nil
}

// 新 Thread 使用完整 checkout 路径（例如 repo-id/skills），不将父目录或仓库 ID 猜成绑定。
// nil 由后续冻结步骤继承项目仓库，空数组明确不选仓库；无绑定的旧项目仍可选择实际 checkout。
// 在持久化及恢复创建前校验，避免不可满足的参数进入无休止的 Runner 冲突重试。
func validateDispatchRepositoryScope(project api.Project, selected []string) error {
	if err := validateDispatchRepositoryPaths(selected); err != nil {
		return err
	}
	available := make([]string, 0, len(project.Repositories))
	for _, binding := range project.Repositories {
		if !slices.Contains(project.DetachedRepositories, binding.Directory) {
			available = append(available, binding.Directory)
		}
	}
	for _, repository := range selected {
		if slices.Contains(project.DetachedRepositories, repository) || len(project.Repositories) > 0 && !slices.Contains(available, repository) {
			return &dispatchRepositoryError{message: fmt.Sprintf("仓库路径 %q 未关联当前项目；请使用 project_repositories__v1 返回的完整 checkout 路径，可选关联路径：%q", repository, available), available: available}
		}
	}
	return nil
}
