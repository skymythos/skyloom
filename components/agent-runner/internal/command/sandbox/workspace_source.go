package sandbox

import (
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/source"
	"github.com/spf13/cobra"
)

func newWorkspaceSourceInitCommand() *cobra.Command {
	return &cobra.Command{Use: "workspace-source-init", Short: "核对首次工作区来源", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error { return source.RunInit(command.Context()) }}
}
