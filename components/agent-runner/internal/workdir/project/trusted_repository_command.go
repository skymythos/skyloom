package project

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// Run 只接受 IDE 实际使用的固定参数形状。未知 builtin 和可执行扩展一律拒绝。
func (r *trustedRepositoryReader) Run(parent context.Context, args ...string) ([]byte, error) {
	if !trustedGitArguments(args) {
		return nil, errRepositoryReadRestricted
	}
	if value, ok := r.originalGitPath(args); ok {
		return []byte(value + "\n"), nil
	}
	ctx, cancel := context.WithTimeout(parent, repositoryCommandTimeout)
	defer cancel()
	command, err := r.command(ctx, args)
	if err != nil {
		return nil, err
	}
	var output, stderr limitedRepositoryOutput
	command.Stdout, command.Stderr = &output, &stderr
	err = command.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.overflow || stderr.overflow {
		return nil, errRepositoryReadRestricted
	}
	if err != nil {
		return nil, errors.New("git inspection command failed")
	}
	return output.Bytes(), nil
}

func (r *trustedRepositoryReader) originalGitPath(args []string) (string, bool) {
	switch strings.Join(args, "\x00") {
	case "rev-parse\x00--show-toplevel":
		return r.original, true
	case "rev-parse\x00--absolute-git-dir":
		return r.sourceGit, true
	case "rev-parse\x00--path-format=absolute\x00--git-common-dir":
		return r.sourceCommon, true
	case "rev-parse\x00--path-format=absolute\x00--git-path\x00objects":
		return r.sourceCommon + "/objects", true
	}
	return "", false
}

func (r *trustedRepositoryReader) command(ctx context.Context, args []string) (*exec.Cmd, error) {
	return r.commandIn(ctx, r.directory, args)
}

func (r *trustedRepositoryReader) commandIn(ctx context.Context, directory string, args []string) (*exec.Cmd, error) {
	_, err := trustedGitBinary()
	if err != nil {
		return nil, err
	}
	prefix := []string{"--no-pager", "--literal-pathspecs", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.attributesFile=/dev/null", "-c", "core.untrackedCache=false", "-c", "submodule.recurse=false", "-c", "protocol.allow=never", "-c", "maintenance.auto=false", "-c", "gc.auto=0", "--git-dir=" + r.gitDirectory, "--work-tree=" + directory}
	command := exec.CommandContext(ctx, "/usr/bin/git")
	command.Args = append(command.Args, prefix...)
	command.Args = append(command.Args, args...)
	command.Dir = directory
	// 不继承 PATH、LD_、DYLD_、Git config 或凭据环境；私有 config 没有任何 filter/remote。
	command.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "HOME=" + r.temporary, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_ATTR_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL="}
	return command, nil
}

func trustedGitBinary() (string, error) {
	for _, name := range []string{"/usr/bin/git"} {
		info, err := os.Stat(name)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return name, nil
		}
	}
	return "", errors.New("trusted Git binary unavailable")
}

func trustedGitArguments(args []string) bool {
	fixed := map[string]bool{
		"symbolic-ref\x00--quiet\x00--short\x00HEAD":                   true,
		"rev-parse\x00--verify\x00HEAD":                                true,
		"rev-parse\x00--show-toplevel":                                 true,
		"rev-parse\x00--absolute-git-dir":                              true,
		"rev-parse\x00--path-format=absolute\x00--git-common-dir":      true,
		"rev-parse\x00--path-format=absolute\x00--git-path\x00objects": true,
		"hash-object\x00-t\x00tree\x00/dev/null":                       true,
		"ls-files\x00-z\x00--others\x00--exclude-standard\x00--":       true,
		"ls-files\x00-z\x00--unmerged\x00--":                           true,
	}
	if fixed[strings.Join(args, "\x00")] {
		return true
	}
	if len(args) == 3 && args[0] == "rev-parse" && args[1] == "--verify" {
		if oid, commit := strings.CutSuffix(args[2], "^{commit}"); commit && trustedOIDPattern.MatchString(oid) {
			return true
		}
		branch, remote := strings.CutPrefix(args[2], "refs/remotes/origin/")
		branch, commit := strings.CutSuffix(branch, "^{commit}")
		return remote && commit && api.ValidGitBranch(branch)
	}
	if len(args) == 8 && strings.Join(args[:6], "\x00") == "diff\x00--raw\x00-z\x00--no-ext-diff\x00--no-textconv\x00-M" {
		return trustedOIDPattern.MatchString(args[6]) && args[7] == "--"
	}
	if len(args) == 5 && strings.Join(args[:4], "\x00") == "ls-files\x00--stage\x00-z\x00--" {
		return validSessionFilePath(args[4])
	}
	return trustedGitBlobArguments(args)
}

func trustedGitBlobArguments(args []string) bool {
	return len(args) == 3 && args[0] == "cat-file" && (args[1] == "-t" || args[1] == "blob") && trustedGitBlobSpec(args[2])
}

func trustedGitBlobSpec(value string) bool {
	oid, name, ok := strings.Cut(value, ":")
	return ok && trustedOIDPattern.MatchString(oid) && validSessionFilePath(name)
}

func (r *trustedRepositoryReader) ReadBlob(parent context.Context, head, name string) ([]byte, bool, error) {
	if !trustedOIDPattern.MatchString(head) || !validSessionFilePath(name) {
		return nil, false, errRepositoryReadRestricted
	}
	ctx, cancel := context.WithTimeout(parent, repositoryCommandTimeout)
	defer cancel()
	command, err := r.command(ctx, []string{"cat-file", "blob", head + ":" + name})
	if err != nil {
		return nil, false, err
	}
	var output truncatingRepositoryOutput
	var stderr limitedRepositoryOutput
	command.Stdout, command.Stderr = &output, &stderr
	err = command.Run()
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if err != nil || stderr.overflow {
		return nil, false, errors.New("git inspection blob unavailable")
	}
	return output.Bytes(), output.truncated || output.Len() > maxRepositoryBlob, nil
}
