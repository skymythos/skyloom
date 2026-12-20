package gitclone

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

// Options 只包含公开仓库输入；Git 授权由受控启动环境继承，不能放入 URL 或 argv。
type Options struct {
	Directory, URL, Branch, Revision string
	Budget                           clonebudget.Budget
	Output                           io.Writer
}

// Prepare 在空目标目录内准备指定分支，并核验可选冻结 SHA。
// 所有步骤和重试共用一次总期限；网络和本地命令均不因没有日志输出而提前终止。
// 失败时仅删除本次持有的空目录，保留预先存在的非空目录及被并发替换的目录。
func Prepare(parent context.Context, options Options) error {
	if err := validateOptions(options); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, options.Budget.Total)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	owned, err := prepareDirectory(options.Directory)
	if err != nil {
		return err
	}
	success := false
	defer func() {
		current, statErr := os.Lstat(options.Directory)
		if !success && statErr == nil && os.SameFile(owned, current) {
			_ = os.RemoveAll(options.Directory)
		}
	}()
	err = prepareBranch(ctx, options)
	if err != nil {
		return err
	}
	success = true
	return nil
}

func validateOptions(o Options) error {
	if err := validateRemote(o.URL); err != nil {
		return err
	}
	if !filepath.IsAbs(o.Directory) || o.Directory == string(filepath.Separator) {
		return errors.New("repository target must be an absolute non-root directory")
	}
	if o.Branch == "" || strings.HasPrefix(o.Branch, "-") || strings.ContainsAny(o.Branch, "\x00\r\n") {
		return errors.New("repository branch is invalid")
	}
	if err := validateRevision(o.Revision); err != nil {
		return err
	}
	if o.Budget.Total <= 0 {
		return errors.New("repository preparation total must be positive")
	}
	return nil
}

func validateRemote(raw string) error {
	remote, err := url.Parse(raw)
	if err != nil {
		return errors.New("repository URL is invalid")
	}
	switch remote.Scheme {
	case "http", "https", "ssh":
		if remote.Host == "" {
			return errors.New("repository URL requires an authority")
		}
	case "file":
		// 供本地运维和真实 Git 回归使用；云 Provider 在自己的入口继续只接受 HTTPS。
		if !filepath.IsAbs(remote.Path) {
			return errors.New("local repository URL requires an absolute path")
		}
	default:
		return errors.New("unsupported repository URL scheme")
	}
	if remote.RawQuery != "" || remote.Fragment != "" {
		return errors.New("repository URL must not contain query or fragment")
	}
	return validateRemoteUser(remote)
}

func validateRemoteUser(remote *url.URL) error {
	if remote.User == nil {
		return nil
	}
	if remote.Scheme != "ssh" {
		return errors.New("repository URL must not contain credentials")
	}
	if _, password := remote.User.Password(); password {
		return errors.New("repository URL must not contain a password")
	}
	return nil
}

func validateRevision(revision string) error {
	if revision == "" {
		return nil
	}
	if _, err := hex.DecodeString(revision); err != nil || len(revision) != 40 && len(revision) != 64 {
		return errors.New("repository revision must be a full commit SHA")
	}
	return nil
}

func prepareDirectory(directory string) (os.FileInfo, error) {
	if err := os.MkdirAll(directory, 0o750); err != nil {
		return nil, err
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() {
		return nil, errors.New("repository target must be an ordinary directory")
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	if len(entries) != 0 {
		return nil, errors.New("repository target is not empty")
	}
	return info, nil
}

func prepareBranch(ctx context.Context, o Options) error {
	for _, args := range [][]string{{"check-ref-format", "--branch", o.Branch}, {"init", "-q", "."}, {"remote", "add", "origin", o.URL}} {
		if err := runGit(ctx, o, args...); err != nil {
			return err
		}
	}
	if err := fetchBranch(ctx, o); err != nil {
		return err
	}
	if err := runGit(ctx, o, "checkout", "--progress", "-b", o.Branch, "--track", "origin/"+o.Branch); err != nil {
		return err
	}
	if o.Revision != "" {
		command := gitCommand(ctx, o.Directory, "rev-parse", "HEAD")
		output, err := command.Output()
		if err != nil || strings.TrimSpace(string(output)) != strings.ToLower(o.Revision) {
			return errors.New("repository branch does not match frozen revision")
		}
	}
	for _, entry := range [][2]string{{"user.name", "fusion-agent"}, {"user.email", "fusion-agent@users.noreply.github.com"}} {
		if err := runGit(ctx, o, "config", entry[0], entry[1]); err != nil {
			return err
		}
	}
	return nil
}

func fetchBranch(ctx context.Context, o Options) error {
	for attempt := 1; attempt <= 3; attempt++ {
		err := runGit(ctx, o, "fetch", "--progress", "--depth=1", "origin", "+refs/heads/"+o.Branch+":refs/remotes/origin/"+o.Branch)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil || attempt == 3 {
			return err
		}
		timer := time.NewTimer(time.Duration(attempt*2) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}

func gitCommand(ctx context.Context, directory string, args ...string) *exec.Cmd {
	prefix := []string{"-c", "core.hooksPath=/dev/null", "-c", "init.templateDir=", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "protocol.http.allow=always", "-c", "protocol.ssh.allow=always", "-c", "protocol.file.allow=always", "-c", "http.followRedirects=false"}
	command := exec.CommandContext(ctx, "git")
	command.Args = append(command.Args, prefix...)
	command.Args = append(command.Args, args...)
	command.Dir = directory
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	return command
}

func runGit(ctx context.Context, o Options, args ...string) error {
	// 只输出固定阶段名称，原始 Git stderr 可能包含远端 URL 或凭据。
	if o.Output != nil {
		_, _ = fmt.Fprintf(o.Output, "repository %s\n", args[0])
	}
	if err := Run(ctx, gitCommand(ctx, o.Directory, args...), nil, nil); err != nil {
		return fmt.Errorf("repository %s: %w", args[0], err)
	}
	return nil
}
