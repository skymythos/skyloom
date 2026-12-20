// Package acpshim defines the Cobra command adapter for acp-stdio-shim.
package acpshim

import (
	"errors"
	"fmt"
	"io"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/acpshim"
	"github.com/spf13/cobra"
)

type exitStatus struct {
	code int
}

func (e exitStatus) Error() string {
	return fmt.Sprintf("acp subprocess exited with code %d", e.code)
}

// Options holds typed CLI parameters parsed by Cobra for acp-stdio-shim.
type Options struct {
	RuntimeID    string
	WorkDir      string
	MaxFrames    int
	MaxBytes     int
	MaxLineBytes int
	Passthrough  bool
}

// NewCommand constructs the Cobra root command for acp-stdio-shim.
func NewCommand() *cobra.Command {
	opts := Options{
		MaxFrames:    acpshim.DefaultMaxFrames,
		MaxBytes:     acpshim.DefaultMaxBytes,
		MaxLineBytes: acpshim.DefaultMaxLineBytes,
	}
	cmd := &cobra.Command{
		Use:           "acp-stdio-shim --runtime <id> [-- <upstream-args>...]",
		Short:         "Wrap an ACP Agent CLI with bounded frame buffering and replay",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			code, err := acpshim.Run(cmd.Context(), acpshim.Config{
				RuntimeID:    opts.RuntimeID,
				ExtraArgs:    args,
				WorkDir:      opts.WorkDir,
				MaxFrames:    opts.MaxFrames,
				MaxBytes:     opts.MaxBytes,
				MaxLineBytes: opts.MaxLineBytes,
				Passthrough:  opts.Passthrough,
			}, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if code != 0 {
				return exitStatus{code: code}
			}
			return nil
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.RuntimeID, "runtime", "", "Agent runtime ID registered in agentruntime (required)")
	flags.StringVar(&opts.WorkDir, "workdir", "", "Working directory for the ACP subprocess")
	flags.IntVar(&opts.MaxFrames, "max-frames", acpshim.DefaultMaxFrames, "Maximum buffered frames retained for reconnect replay")
	flags.IntVar(&opts.MaxBytes, "max-bytes", acpshim.DefaultMaxBytes, "Maximum buffered bytes retained for reconnect replay")
	flags.IntVar(&opts.MaxLineBytes, "max-line-bytes", acpshim.DefaultMaxLineBytes, "Maximum length of a single stdin/stdout frame line")
	flags.BoolVar(&opts.Passthrough, "passthrough", false, "Emit unframed raw stdio lines without JSON envelopes")
	_ = cmd.MarkFlagRequired("runtime")
	return cmd
}

// ReportError formats CLI execution errors onto errorOutput and returns the process exit code.
func ReportError(errorOutput io.Writer, err error) int {
	if err == nil {
		return 0
	}
	if status, ok := errors.AsType[exitStatus](err); ok {
		return status.code
	}
	_, _ = fmt.Fprintln(errorOutput, "acp-stdio-shim:", err)
	return 1
}
