package agentconversationv1

import (
	"errors"
	"regexp"
	"strings"
)

var projectBaseBranchDeclaration = regexp.MustCompile(`(?i)^(?:主分支|默认分支|base branch|default branch|main branch)\s*(?:[:：=]|为|是)\s*(.*)$`)
var invalidGitBranchCharacters = regexp.MustCompile(`[\x00-\x20\x7f~^:?*\[\\]|\.\.|@\{`)

// ProjectBaseBranch 读取项目资料里的显式声明，例如“主分支: release/next”。
// 空值表示由远端 main、master 依次解析；冲突或非法声明必须纠正，不能静默换成其他基线。
func ProjectBaseBranch(instructions string) (string, error) {
	var branch string
	for line := range strings.SplitSeq(instructions, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#*- "))
		match := projectBaseBranchDeclaration.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		candidate := strings.Trim(strings.TrimSpace(match[1]), "`\"")
		if !ValidGitBranch(candidate) || branch != "" && branch != candidate {
			return "", errors.New("invalid or conflicting project base branch")
		}
		branch = candidate
	}
	return branch, nil
}

func ValidGitBranch(branch string) bool {
	if branch == "" || branch == "@" || len(branch) > 255 || strings.HasPrefix(branch, "-") || invalidGitBranchCharacters.MatchString(branch) {
		return false
	}
	for part := range strings.SplitSeq(branch, "/") {
		if !validGitBranchComponent(part) {
			return false
		}
	}
	return true
}

func validGitBranchComponent(part string) bool {
	return part != "" && !strings.HasPrefix(part, ".") && !strings.HasSuffix(part, ".") && !strings.HasSuffix(part, ".lock")
}
