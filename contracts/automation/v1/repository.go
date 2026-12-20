package automation

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Repository 是流程中的一个仓库配置；Write 开启时调度器先取得写入资源再创建 Sandbox。
type Repository struct {
	ConnectorID string `json:"connectorId,omitempty"`
	URL         string `json:"url"`
	BaseBranch  string `json:"baseBranch,omitempty"`
	Write       bool   `json:"write,omitempty"`
}

// ValidateRepositories 拒绝重复仓库分支及非法基线。
func ValidateRepositories(d Definition) error {
	if len(d.Repositories) > 32 {
		return fmt.Errorf("too many repositories")
	}
	seen := map[string]bool{}
	for _, repository := range d.Repositories {
		name, err := RepositoryName(repository.URL)
		if err != nil {
			return err
		}
		key := strings.ToLower(name) + ":" + repository.BaseBranch
		if seen[key] || !validBaseBranch(repository.BaseBranch) {
			return fmt.Errorf("invalid or duplicate repository branch")
		}
		seen[key] = true
	}
	return nil
}

var unsafeBranch = regexp.MustCompile(`[\x00-\x20\x7f~^:?*\[\\]|\.\.|@\{|\.$`)

func validBaseBranch(branch string) bool {
	if branch == "" {
		return true
	}
	if branch == "@" || strings.HasPrefix(branch, "-") || unsafeBranch.MatchString(branch) {
		return false
	}
	for part := range strings.SplitSeq(branch, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

// ValidateWorkTargets 校验所有冻结目标与发布配置逐一对应，不能遗漏或替换仓库。
func ValidateWorkTargets(r ExecuteRequest) error {
	if err := ValidateRepositories(r.Revision.Definition); err != nil {
		return err
	}
	repositories, targets := r.Revision.Definition.Repositories, r.Targets
	if len(repositories) != len(targets) {
		return fmt.Errorf("bound repositories require resolved targets")
	}
	for i := range repositories {
		if err := validateWorkTarget(repositories[i], targets[i]); err != nil {
			return err
		}
	}
	return nil
}

// WorkTarget 保存一次执行验证过的仓库与基线，不保存 Git 凭据。
type WorkTarget struct {
	RepositoryID string   `json:"repositoryId"`
	URL          string   `json:"url"`
	Branch       string   `json:"branch"`
	SHA          string   `json:"sha"`
	Issue        int      `json:"issue,omitempty"`
	PullRequest  int      `json:"pullRequest,omitempty"`
	Resources    []string `json:"resources,omitempty"`
}

// RepositoryName 校验当前支持的 GitHub HTTPS 仓库地址，不接受凭据、查询或外部主机。
func RepositoryName(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if !githubRepositoryURL(u) {
		return "", fmt.Errorf("repository must use an HTTPS github.com URL")
	}
	parts := strings.Split(strings.Trim(strings.TrimSuffix(u.Path, ".git"), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.ContainsAny(strings.Join(parts, ""), " \\%\r\n\t") {
		return "", fmt.Errorf("invalid GitHub repository path")
	}
	return strings.Join(parts, "/"), nil
}

// validateWorkTarget 将执行目标约束在对应的发布仓库内。
func validateWorkTarget(repository Repository, target WorkTarget) error {
	expected, err := RepositoryName(repository.URL)
	if err != nil {
		return err
	}
	actual, err := RepositoryName(target.URL)
	if err != nil {
		return err
	}
	if !strings.EqualFold(expected, actual) || !validWorkTarget(target) {
		return fmt.Errorf("invalid bound repository target")
	}
	return nil
}

var commitSHA = regexp.MustCompile(`^[a-fA-F0-9]{40}$`)

// ResourceResolution 记录管理员核对未知结果后的释放事实，不重放原执行。
type ResourceResolution struct {
	Generation uint64    `json:"generation"`
	UserID     string    `json:"userId"`
	ResolvedAt time.Time `json:"resolvedAt"`
}

func githubRepositoryURL(u *url.URL) bool {
	return u.Scheme == "https" && u.Host == "github.com" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}
func validWorkTarget(target WorkTarget) bool {
	id, err := strconv.ParseInt(target.RepositoryID, 10, 64)
	return err == nil && id > 0 && commitSHA.MatchString(target.SHA) && target.Branch != "" && !strings.ContainsAny(target.Branch, "\x00\r\n")
}
