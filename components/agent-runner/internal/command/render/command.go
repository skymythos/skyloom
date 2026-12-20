package render

import (
	"errors"
	"os"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/artifactgenerate"
	"github.com/spf13/cobra"
)

// NewCommand 构造 render 命令；解析和帮助在读取输入前完成。
func NewCommand() *cobra.Command {
	var input, output string
	cmd := &cobra.Command{
		Use:   "render",
		Short: "Render frozen artifact configuration into a new directory",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output == "" {
				return artifactgenerate.ErrInput
			}
			if input == "-" {
				return artifactgenerate.GenerateEncoded(cmd.InOrStdin(), output)
			}
			file, err := os.Open(input)
			if err != nil {
				return errors.New("cannot open generation input")
			}
			defer file.Close()
			return artifactgenerate.GenerateEncoded(file, output)
		},
	}
	cmd.Flags().StringVar(&input, "input", "-", "generation JSON file; - reads stdin")
	cmd.Flags().StringVar(&output, "output", "", "new output directory")
	return cmd
}
