package githubwiki

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const diagnosticLimit = 8 << 10

type gitSession struct {
	directory   string
	environment []string
	secret      string
}

func newGitSession(directory, secret string) gitSession {
	environment := []string{}
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") && !strings.HasPrefix(value, "FUSION_GIT_SYNC_") {
			environment = append(environment, value)
		}
	}
	environment = append(environment, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ASKPASS=/usr/bin/false", "GIT_TERMINAL_PROMPT=0", "FUSION_GIT_SYNC_USERNAME=x-access-token", "FUSION_GIT_SYNC_TOKEN="+secret)
	return gitSession{directory: directory, environment: environment, secret: secret}
}

func wikiRemote(baseURL, repository string) (string, string, error) {
	base, err := gitHTTPURL(baseURL)
	if err != nil {
		return "", "", ErrInvalid
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/" + repository
	web := base.String()
	base.Path += ".wiki.git"
	return base.String(), web + "/wiki", nil
}

func (s gitSession) run(ctx context.Context, limit int64, operation gitOperation, target string) ([]byte, error) {
	if err := validateOperationTarget(operation, target); err != nil {
		return nil, err
	}
	args := []string{"-c", "credential.helper=", "-c", readOnlyGitHelper, "-c", "http.followRedirects=false", "-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never", "-c", "protocol.http.allow=always", "-c", "protocol.https.allow=always", "-c", "fetch.fsckObjects=true", "-c", "transfer.fsckObjects=true"}
	command := exec.CommandContext(ctx, "git")
	command.Args = append(command.Args, args...)
	command.Args = append(command.Args, operationArguments(operation, target)...)
	command.Dir, command.Env = s.directory, s.environment
	// clone 会启动 git-remote-https；只杀父 git 会留下持有凭据及管道的子进程。
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = time.Second
	output, diagnostic := limitedOutput{limit: limit}, limitedOutput{limit: diagnosticLimit}
	command.Stdout, command.Stderr = &output, &diagnostic
	err := command.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.exceeded {
		return nil, fmt.Errorf("%w: Git output", ErrLimit)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: git %s: %s", ErrUnavailable, operation, diagnosticMessage(diagnostic, s.secret))
	}
	return output.buffer.Bytes(), nil
}

func diagnosticMessage(output limitedOutput, secret string) string {
	if output.exceeded {
		// 截断可能只保留 token 的前半部分；整段省略，避免完整字符串脱敏漏掉残片。
		return "remote diagnostic exceeded limit"
	}
	return redact(output.buffer.String(), secret)
}

func gitHTTPURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || len(value) > 4096 || !validHTTPRemote(parsed) {
		return nil, ErrInvalid
	}
	return parsed, nil
}

func validHTTPRemote(parsed *url.URL) bool {
	return parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && !parsed.ForceQuery && parsed.Fragment == "" && (parsed.Scheme == "https" || parsed.Scheme == "http")
}

func redact(value, secret string) string {
	value = strings.ReplaceAll(value, base64.StdEncoding.EncodeToString([]byte("x-access-token:"+secret)), "[redacted]")
	value = strings.ReplaceAll(value, secret, "[redacted]")
	return strings.TrimSpace(value)
}

type limitedOutput struct {
	buffer   bytes.Buffer
	limit    int64
	exceeded bool
}

func (b *limitedOutput) Write(value []byte) (int, error) {
	count := len(value)
	remaining := b.limit - int64(b.buffer.Len())
	if int64(count) > remaining {
		value = value[:int(remaining)]
		b.exceeded = true
	}
	_, _ = b.buffer.Write(value)
	return count, nil // 持续排空管道，不能因截断诊断而让 Git 子进程阻塞。
}

// Git helper 仅执行 get；凭据通过环境/stdout 传递，不进入 argv、URL 或仓库配置。
const readOnlyGitHelper = `credential.helper=!f() { if test "$1" = get; then printf 'username=%s\npassword=%s\n' "$FUSION_GIT_SYNC_USERNAME" "$FUSION_GIT_SYNC_TOKEN"; fi; }; f`
