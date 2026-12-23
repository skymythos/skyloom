package acpshim

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// ChildProcess abstracts the wrapped ACP CLI subprocess streams and exit lifecycle.
type ChildProcess interface {
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	Stderr() io.ReadCloser
	Wait() (int, error)
}

// ProcessStarter launches the requested Agent runtime subprocess.
type ProcessStarter interface {
	Start(ctx context.Context, runtimeID string, extraArgs []string, dir string) (ChildProcess, error)
}

// CatalogStarter resolves Agent CLI executables strictly via libraries/agentruntime definitions.
type CatalogStarter struct{}

// Start spawns the ACP runtime process matching runtimeID.
func (CatalogStarter) Start(ctx context.Context, runtimeID string, extraArgs []string, dir string) (ChildProcess, error) {
	def, ok := agentruntime.Get(strings.TrimSpace(runtimeID))
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownRuntime, runtimeID)
	}
	cmd, err := newLiteralCommand(ctx, def.Command)
	if err != nil {
		return nil, err
	}
	cmd.Args = append(cmd.Args, def.Arguments...)
	cmd.Args = append(cmd.Args, extraArgs...)
	if dir = strings.TrimSpace(dir); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("acpshim: ensure workdir %q: %w", dir, err)
		}
		cmd.Dir = dir
	}
	cmd.WaitDelay = 5 * time.Second
	return startCmd(cmd)
}

func newLiteralCommand(ctx context.Context, command string) (*exec.Cmd, error) {
	// Constant command names preserve gosec G204 guarantees while resolving runtimes from agentruntime.
	switch command {
	case "codex-acp":
		return exec.CommandContext(ctx, "codex-acp"), nil
	case "claude-agent-acp":
		return exec.CommandContext(ctx, "claude-agent-acp"), nil
	case "fusion-pi-acp":
		return exec.CommandContext(ctx, "fusion-pi-acp"), nil
	case "dsh":
		return exec.CommandContext(ctx, "dsh"), nil
	case "qwen":
		return exec.CommandContext(ctx, "qwen"), nil
	default:
		return nil, fmt.Errorf("%w: unsupported executable %q", ErrUnknownRuntime, command)
	}
}

func startCmd(cmd *exec.Cmd) (ChildProcess, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("acpshim: child stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("acpshim: child stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("acpshim: child stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("acpshim: start child: %w", err)
	}
	return &execChild{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr}, nil
}

type execChild struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
}

func (e *execChild) Stdin() io.WriteCloser { return e.stdin }
func (e *execChild) Stdout() io.ReadCloser { return e.stdout }
func (e *execChild) Stderr() io.ReadCloser { return e.stderr }

func (e *execChild) Wait() (int, error) {
	err := e.cmd.Wait()
	if err == nil {
		return 0, nil
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode(), nil
	}
	return 1, err
}
