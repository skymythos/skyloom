// Package main 提供 SkyMythos 平台 CLI（知识、记忆、任务、项目与配置导入）。
package main

import (
	"fmt"
	"os"
	"path/filepath"

	commandplatformcli "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/platformcli"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/localimport"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/platformcli"
	"github.com/spf13/cobra"
)

const cliVersion = "0.1.0"

func main() {
	if err := newRootCommand().Execute(); err != nil {
		os.Exit(1)
	}
}

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:          "skymythos",
		Short:        "SkyMythos 统一 CLI（平台能力与配置导入）",
		Version:      cliVersion,
		SilenceUsage: true,
	}
	cliCfg := platformcli.Config{}
	root.AddCommand(
		newImportCommand(),
		commandplatformcli.NewKnowledgeCommand(cliCfg),
		commandplatformcli.NewMemoryCommand(cliCfg),
		commandplatformcli.NewTasksCommand(cliCfg),
		commandplatformcli.NewProjectsCommand(cliCfg),
	)
	return root
}

func newImportCommand() *cobra.Command {
	var output string
	root := &cobra.Command{
		Use:   "import",
		Short: "扫描并生成本机用户配置导入包",
	}
	scan := &cobra.Command{
		Use:   "scan",
		Short: "扫描用户级指令、Skill 和 MCP 元数据并生成 ZIP",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runImportScan(cmd, output)
		},
	}
	scan.Flags().StringVar(&output, "out", "skymythos-import.zip", "输出 ZIP 路径")
	root.AddCommand(scan)
	return root
}

func runImportScan(cmd *cobra.Command, output string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	codex := os.Getenv("CODEX_HOME")
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	claude := os.Getenv("CLAUDE_CONFIG_DIR")
	if claude == "" {
		claude = filepath.Join(home, ".claude")
	}
	manifest, err := localimport.Scan(localimport.Paths{Home: home, Codex: codex, Claude: claude})
	if err != nil {
		return err
	}
	if err := localimport.Write(output, manifest); err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), "已创建导入文件:", output)
	return err
}
