package project

import (
	"path/filepath"
	"strings"
)

func validThreadGitArguments(args []string) bool {
	args, ok := stripThreadFilterOverrides(args)
	if !ok || len(args) == 0 {
		return false
	}
	switch args[0] {
	case "config":
		return strings.Join(args, "\x00") == "config\x00--null\x00--name-only\x00--get-regexp\x00"+`^filter\..*\.(clean|smudge|process|required)$`
	case "read-tree":
		return len(args) == 2 && trustedOIDPattern.MatchString(args[1])
	case "worktree":
		return validThreadWorktreeArguments(args)
	default:
		return false
	}
}

func stripThreadFilterOverrides(args []string) ([]string, bool) {
	for len(args) >= 2 && args[0] == "-c" {
		key, value, ok := strings.Cut(args[1], "=")
		if !ok || !validThreadFilterKey(key) || value != "" && value != "false" {
			return nil, false
		}
		args = args[2:]
	}
	return args, true
}

func validThreadWorktreeArguments(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch args[1] {
	case "list":
		return strings.Join(args, "\x00") == "worktree\x00list\x00--porcelain\x00-z"
	case "remove":
		return validThreadRemoveArguments(args[2:])
	case "add":
		return validThreadAddArguments(args)
	default:
		return false
	}
}

func validThreadRemoveArguments(args []string) bool {
	if len(args) == 3 && args[0] == "--force" {
		args = args[1:]
	}
	return len(args) == 2 && args[0] == "--" && validThreadAbsolutePath(args[1])
}

func validThreadAddArguments(args []string) bool {
	if len(args) != 8 || strings.Join(args[:4], "\x00") != "worktree\x00add\x00--no-checkout\x00-b" || args[5] != "--" {
		return false
	}
	name, ok := strings.CutPrefix(args[4], "skybot/")
	return ok && validSessionIdentifier(name) && validThreadAbsolutePath(args[6]) && trustedOIDPattern.MatchString(args[7])
}

func validThreadAbsolutePath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsAny(path, "\x00\r\n")
}

func validThreadFilterKey(key string) bool {
	if len(key) > 512 || !strings.HasPrefix(key, "filter.") || strings.ContainsAny(key, "=\x00\r\n\t ") {
		return false
	}
	for _, suffix := range []string{".clean", ".smudge", ".process", ".required"} {
		if strings.HasSuffix(key, suffix) {
			return true
		}
	}
	return false
}
