package platformcli

import (
	biz "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/platformcli"
	"github.com/spf13/cobra"
)

// NewMemoryCommand 构造渐进式记忆文件树浏览、按需读取与词法检索子命令树。
func NewMemoryCommand(cfg biz.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "浏览、读取并检索授权作用域下的分层记忆树",
	}
	cmd.AddCommand(
		newMemoryListCommand(cfg),
		newMemoryReadCommand(cfg),
		newMemorySearchCommand(cfg),
	)
	return cmd
}

func newMemoryListCommand(cfg biz.Config) *cobra.Command {
	var prefix, scopeKind string
	var limit int
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "列举分层记忆目录节点",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunMemoryList(cmd.Context(), cmd.OutOrStdout(), cfg, prefix, scopeKind, limit, jsonOut)
		},
	}
	cmd.Flags().StringVar(&prefix, "prefix", "", "按虚拟路径前缀过滤（如 topics/）")
	cmd.Flags().StringVar(&scopeKind, "scope", "", "目标作用域类型（personal / project / employee）")
	cmd.Flags().IntVar(&limit, "limit", 50, "最大返回条数")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	return cmd
}

func newMemoryReadCommand(cfg biz.Config) *cobra.Command {
	var id, path, scopeKind string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "read",
		Short: "按 ID 或虚拟路径读取记忆正文",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunMemoryRead(cmd.Context(), cmd.OutOrStdout(), cfg, id, path, scopeKind, jsonOut)
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "记忆文档 UUID")
	cmd.Flags().StringVar(&path, "path", "", "虚拟文件路径（如 MEMORY.md 或 topics/ci.md）")
	cmd.Flags().StringVar(&scopeKind, "scope", "", "目标作用域类型")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	return cmd
}

func newMemorySearchCommand(cfg biz.Config) *cobra.Command {
	var query, scopeKind string
	var limit int
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "search",
		Short: "在授权挂载链上执行词法与前缀检索",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunMemorySearch(cmd.Context(), cmd.OutOrStdout(), cfg, query, scopeKind, limit, jsonOut)
		},
	}
	cmd.Flags().StringVar(&query, "query", "", "检索关键词（必填）")
	cmd.Flags().StringVar(&scopeKind, "scope", "", "目标作用域类型")
	cmd.Flags().IntVar(&limit, "limit", 8, "最大命中数量（1..20）")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	_ = cmd.MarkFlagRequired("query")
	return cmd
}
