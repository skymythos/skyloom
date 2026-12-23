package sandboxsubscription

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/terminalbroker"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type boundedStatusOutput struct {
	buffer   bytes.Buffer
	overflow bool
}

func (b *boundedStatusOutput) Write(data []byte) (int, error) {
	const limit = 16 << 10
	n := len(data)
	if n > limit-b.buffer.Len() {
		data = data[:limit-b.buffer.Len()]
		b.overflow = true
	}
	_, _ = b.buffer.Write(data)
	return n, nil
}

func buildIsolatedTerminalCommand(binary string, envFn func() ([]string, error), profileErr error) (terminalbroker.Command, error) {
	info, err := os.Stat(binary)
	if err != nil {
		return terminalbroker.Command{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return terminalbroker.Command{}, profileErr
	}
	env, err := envFn()
	if err != nil {
		return terminalbroker.Command{}, err
	}
	return terminalbroker.Command{
		Path:                binary,
		Dir:                 "/workspace",
		Env:                 env,
		IsolatedEnvironment: true,
	}, nil
}

func queryNativeProfileStatus(
	ctx context.Context,
	provider string,
	buildCmd func(context.Context) (*exec.Cmd, error),
	parseState func(raw []byte, exitedOK bool) string,
) (agentbotv1.SubscriptionStatus, error) {
	s := agentbotv1.SubscriptionStatus{Provider: provider, State: "failed"}
	statusCtx, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	cmd, err := buildCmd(statusCtx)
	if errors.Is(err, os.ErrNotExist) {
		s.State = "unavailable"
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var output boundedStatusOutput
	cmd.Stdout = &output
	err = cmd.Run()
	if statusCtx.Err() != nil {
		return s, statusCtx.Err()
	}
	var exit *exec.ExitError
	usableExit := err == nil || (errors.As(err, &exit) && exit.ExitCode() == 1)
	if usableExit && !output.overflow {
		s.State = parseState(output.buffer.Bytes(), err == nil)
	}
	return s, nil
}

func startNativeLogin(
	ctx context.Context,
	provider string,
	activeStatus func() (agentbotv1.SubscriptionStatus, bool),
	profileStatus func(context.Context) (agentbotv1.SubscriptionStatus, error),
	launch func(context.Context) error,
) (agentbotv1.SubscriptionStatus, error) {
	failed := agentbotv1.SubscriptionStatus{Provider: provider, State: "failed"}
	if status, active := activeStatus(); active {
		return status, nil
	}
	status, err := profileStatus(ctx)
	if err != nil || status.State != "signed_out" {
		return status, err
	}
	if err = ctx.Err(); err != nil {
		return failed, err
	}
	if err = launch(ctx); err != nil {
		return failed, err
	}
	return agentbotv1.SubscriptionStatus{Provider: provider, State: "pending"}, nil
}

type nativeLogoutTarget interface {
	logoutProvider() string
	cancelLogin(context.Context, string) (agentbotv1.SubscriptionStatus, error)
	logoutCommand(context.Context) (*exec.Cmd, error)
	profileStatus(context.Context) (agentbotv1.SubscriptionStatus, error)
}

func runNativeLogout(ctx context.Context, owner string, timeout time.Duration, target nativeLogoutTarget) (agentbotv1.SubscriptionStatus, error) {
	status, err := target.cancelLogin(ctx, owner)
	if err != nil || status.State != "connected" {
		return status, err
	}
	provider := target.logoutProvider()
	failed := agentbotv1.SubscriptionStatus{Provider: provider, State: "failed"}
	logoutCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := target.logoutCommand(logoutCtx)
	if err != nil {
		return failed, err
	}
	if err = cmd.Run(); err != nil {
		if logoutCtx.Err() != nil {
			return failed, logoutCtx.Err()
		}
		return failed, errors.New(provider + " logout failed")
	}
	return target.profileStatus(ctx)
}

const nativeAuthURLFilename = "authorization-url"

func readRestrictedURLFile(dir string, maxSize int64, profileErr error) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	file, err := root.OpenFile(nativeAuthURLFilename, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > maxSize {
		return "", profileErr
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	return string(data), err
}
