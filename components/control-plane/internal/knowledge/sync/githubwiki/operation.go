package githubwiki

import "strings"

type gitOperation string

const (
	cloneWiki gitOperation = "clone"
	readHead  gitOperation = "show"
	readTree  gitOperation = "ls-tree"
	readBlob  gitOperation = "cat-file"
)

// Git 仅接受这四种固定只读操作；URL 与 blob OID 分别校验，不开放任意参数执行口。
func validateOperationTarget(operation gitOperation, target string) error {
	switch operation {
	case cloneWiki:
		if _, err := gitHTTPURL(target); err != nil || !strings.HasSuffix(target, ".wiki.git") {
			return ErrInvalid
		}
	case readBlob:
		if !objectIDPattern.MatchString(target) {
			return ErrInvalid
		}
	case readHead, readTree:
		if target != "" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

func operationArguments(operation gitOperation, target string) []string {
	switch operation {
	case cloneWiki:
		return []string{"clone", "--bare", "--depth=1", "--single-branch", "--filter=blob:none", "--no-tags", "--no-recurse-submodules", "--quiet", "--", target, "repository"}
	case readHead:
		return []string{"show", "-s", "--format=%H%n%cI", "HEAD"}
	case readTree:
		return []string{"ls-tree", "-r", "-z", "-l", "--full-tree", "HEAD"}
	case readBlob:
		return []string{"cat-file", "blob", target}
	default:
		return nil
	}
}
