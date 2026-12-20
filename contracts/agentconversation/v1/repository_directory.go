package agentconversationv1

import (
	"regexp"
	"strings"
)

var repositoryDirectoryNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// ValidRepositoryDirectoryName 校验仓库的单个目录名，保留大小写并拒绝路径和受保护元数据名。
// .github、_Repo 和 -Repo 有效；.、..、.git 和 .fusion 与安全文件系统一致，按精确大小写拒绝。
func ValidRepositoryDirectoryName(name string) bool {
	return repositoryDirectoryNamePattern.MatchString(name) && name != "." && name != ".." && name != ".git" && name != ".fusion"
}

// ValidRepositoryPath 校验项目仓库的相对路径，逐段拒绝受保护目录和不安全名称。
// 保留旧仓库的多层路径；此函数不生成绑定的 repo-<hash> 父目录。
func ValidRepositoryPath(relative string) bool {
	if len(relative) > 1024 {
		return false
	}
	for name := range strings.SplitSeq(relative, "/") {
		if !ValidRepositoryDirectoryName(name) {
			return false
		}
	}
	return true
}

// ValidLocalDirectoryBinding 校验本机目录绑定的格式与路径安全边界。
func ValidLocalDirectoryBinding(binding LocalDirectoryBinding) bool {
	if !validLocalDirectoryMetadata(binding) {
		return false
	}
	p := strings.TrimSpace(binding.Path)
	if p == "" || p != binding.Path || len(p) > 4096 || strings.ContainsAny(p, "\x00\r\n") {
		return false
	}
	return validNormalizedLocalPath(strings.ReplaceAll(p, "\\", "/"))
}

func validLocalDirectoryMetadata(binding LocalDirectoryBinding) bool {
	if len(binding.ID) > 512 || len(binding.Label) > 512 || len(binding.Branch) > 512 {
		return false
	}
	return !strings.ContainsAny(binding.ID+binding.Label+binding.Branch, "\x00\r\n")
}

func validNormalizedLocalPath(norm string) bool {
	if !strings.HasPrefix(norm, "/") && !strings.HasPrefix(norm, "~/") && !hasWindowsDrivePrefix(norm) {
		return false
	}
	for seg := range strings.SplitSeq(norm, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func hasWindowsDrivePrefix(norm string) bool {
	if len(norm) < 4 || norm[1] != ':' || norm[2] != '/' {
		return false
	}
	return norm[0] >= 'A' && norm[0] <= 'Z' || norm[0] >= 'a' && norm[0] <= 'z'
}
