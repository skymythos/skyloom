package sandboxprovider

import (
	"context"
	"io"
	"os"
	"os/exec"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
)

func gitCommand(ctx context.Context, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, "git")
	command.Args = append(command.Args, args...)
	processgroup.ConfigureCancellation(command)
	return command
}

func (p *GitWorktree) gitCommand(ctx context.Context, args ...string) *exec.Cmd {
	return gitCommand(ctx, args...)
}

func copyTaskBundle(ctx context.Context, file *os.File, reader io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := io.Copy(file, io.LimitReader(reader, 2<<30))
	return err
}
