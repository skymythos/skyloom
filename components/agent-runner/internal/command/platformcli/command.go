// Package platformcli 为 skymythos CLI 提供平台知识、任务与项目发现 Cobra 命令绑定。
package platformcli

import (
	biz "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/platformcli"
	"github.com/spf13/cobra"
)

// NewKnowledgeCommand 构造知识召回、质量上报与工作区知识文档管理子命令树。
func NewKnowledgeCommand(cfg biz.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "knowledge",
		Short: "查询工作区知识库、读写知识文档并执行受控知识召回",
	}
	cmd.AddCommand(
		newKnowledgeRecallCommand(cfg),
		newKnowledgeReportCommand(cfg),
		newKnowledgeBasesCommand(cfg),
		newKnowledgeDocsCommand(cfg),
	)
	return cmd
}

func mustMarkFlagRequired(cmd *cobra.Command, name string) {
	if err := cmd.MarkFlagRequired(name); err != nil {
		panic(err)
	}
}

func newKnowledgeRecallCommand(cfg biz.Config) *cobra.Command {
	var query string
	var limit int
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "recall",
		Short: "执行受控实时知识召回",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunKnowledgeRecall(cmd.Context(), cmd.OutOrStdout(), cfg, query, limit, jsonOut)
		},
	}
	cmd.Flags().StringVar(&query, "query", "", "检索关键词（必填）")
	cmd.Flags().IntVar(&limit, "limit", 8, "最大命中数量（1..20）")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	mustMarkFlagRequired(cmd, "query")
	return cmd
}

func newKnowledgeReportCommand(cfg biz.Config) *cobra.Command {
	var filename string
	cmd := &cobra.Command{
		Use:   "report",
		Short: "上报受控知识召回的引用与有效性反馈",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunKnowledgeReport(cmd.Context(), cmd.OutOrStdout(), cfg, filename)
		},
	}
	cmd.Flags().StringVar(&filename, "file", "", "仅含引用字段的 JSON 报告文件（必填）")
	mustMarkFlagRequired(cmd, "file")
	return cmd
}

func newKnowledgeBasesCommand(cfg biz.Config) *cobra.Command {
	var query string
	var limit, offset int
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "bases",
		Short: "列举当前工作区可见的知识库",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunKnowledgeBases(cmd.Context(), cmd.OutOrStdout(), cfg, query, limit, offset, jsonOut)
		},
	}
	cmd.Flags().StringVar(&query, "query", "", "按知识库名称过滤")
	cmd.Flags().IntVar(&limit, "limit", 20, "分页大小（1..50）")
	cmd.Flags().IntVar(&offset, "offset", 0, "分页偏移")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	return cmd
}

func newKnowledgeDocsCommand(cfg biz.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "docs",
		Short: "列举、读取与保存工作区知识文档",
	}
	cmd.AddCommand(
		newKnowledgeDocsListCommand(cfg),
		newKnowledgeDocsGetCommand(cfg),
		newKnowledgeDocsSaveCommand(cfg),
	)
	return cmd
}

func newKnowledgeDocsListCommand(cfg biz.Config) *cobra.Command {
	var kbID, query string
	var limit, offset int
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "列举指定工作区知识库中的可见文档",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunKnowledgeDocsList(cmd.Context(), cmd.OutOrStdout(), cfg, kbID, query, limit, offset, jsonOut)
		},
	}
	cmd.Flags().StringVar(&kbID, "kb", "", "知识库 ID（必填）")
	cmd.Flags().StringVar(&query, "query", "", "按标题或路径过滤")
	cmd.Flags().IntVar(&limit, "limit", 20, "分页大小（1..50）")
	cmd.Flags().IntVar(&offset, "offset", 0, "分页偏移")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	mustMarkFlagRequired(cmd, "kb")
	return cmd
}

func newKnowledgeDocsGetCommand(cfg biz.Config) *cobra.Command {
	var kbID, docID string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "get",
		Short: "读取工作区知识文档正文、版本号与索引状态",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunKnowledgeDocsGet(cmd.Context(), cmd.OutOrStdout(), cfg, kbID, docID, jsonOut)
		},
	}
	cmd.Flags().StringVar(&kbID, "kb", "", "知识库 ID（必填）")
	cmd.Flags().StringVar(&docID, "doc", "", "文档 ID（必填）")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	mustMarkFlagRequired(cmd, "kb")
	mustMarkFlagRequired(cmd, "doc")
	return cmd
}

func newKnowledgeDocsSaveCommand(cfg biz.Config) *cobra.Command {
	var opts biz.SaveDocOptions
	cmd := &cobra.Command{
		Use:   "save",
		Short: "保存并立即发布工作区知识文档（新建传 --path，更新传 --doc）",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunKnowledgeDocsSave(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), cfg, opts)
		},
	}
	cmd.Flags().StringVar(&opts.KnowledgeBaseID, "kb", "", "知识库 ID（必填）")
	cmd.Flags().StringVar(&opts.DocumentID, "doc", "", "已有文档 ID（更新时必填）")
	cmd.Flags().StringVar(&opts.Path, "path", "", "新文档路径（新建时必填）")
	cmd.Flags().StringVar(&opts.Title, "title", "", "文档标题（必填）")
	cmd.Flags().StringVar(&opts.Content, "content", "", "Markdown 正文")
	cmd.Flags().StringVar(&opts.ContentFile, "content-file", "", "从本地文件读取 Markdown 正文")
	cmd.Flags().BoolVar(&opts.UseStdin, "stdin", false, "从标准输入读取 Markdown 正文")
	cmd.Flags().Uint64Var(&opts.ExpectedRevision, "expected-revision", 0, "乐观锁期望版本（新建为 0）")
	cmd.Flags().BoolVar(&opts.JSONOut, "json", false, "以 JSON 格式输出结果")
	mustMarkFlagRequired(cmd, "kb")
	mustMarkFlagRequired(cmd, "title")
	return cmd
}

// NewTasksCommand 构造工作区任务查询子命令树。
func NewTasksCommand(cfg biz.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tasks",
		Short: "查询当前工作区任务及其平台状态",
	}
	cmd.AddCommand(newTasksListCommand(cfg))
	return cmd
}

func newTasksListCommand(cfg biz.Config) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "列出当前工作区中的任务及平台状态",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunTasksList(cmd.Context(), cmd.OutOrStdout(), cfg, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	return cmd
}

// NewProjectsCommand 构造平台项目与仓库发现子命令树。
func NewProjectsCommand(cfg biz.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "projects",
		Short: "发现当前用户在平台执行环境中的项目及实际 Git checkout",
	}
	cmd.AddCommand(newProjectsLookupCommand(cfg), newProjectsReposCommand(cfg))
	return cmd
}

func newProjectsLookupCommand(cfg biz.Config) *cobra.Command {
	var query string
	var limit, offset int
	var includeArchived, jsonOut bool
	cmd := &cobra.Command{
		Use:   "lookup",
		Short: "按名称、ID 或路径查询当前用户在平台执行环境中的项目绑定",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunProjectsLookup(cmd.Context(), cmd.OutOrStdout(), cfg, query, limit, offset, includeArchived)
		},
	}
	cmd.Flags().StringVar(&query, "query", "", "按项目名称、别名、ID 或路径筛选")
	cmd.Flags().IntVar(&limit, "limit", 20, "分页大小（1..20）")
	cmd.Flags().IntVar(&offset, "offset", 0, "分页偏移")
	cmd.Flags().BoolVar(&includeArchived, "include-archived", false, "包含已归档项目")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	return cmd
}

func newProjectsReposCommand(cfg biz.Config) *cobra.Command {
	var projectID, query string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "repos",
		Short: "列出指定项目内的实际 Git checkout 仓库",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return biz.RunProjectsRepos(cmd.Context(), cmd.OutOrStdout(), cfg, projectID, query)
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "项目 ID（必填）")
	cmd.Flags().StringVar(&query, "query", "", "按仓库目录或路径过滤")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 格式输出结果")
	mustMarkFlagRequired(cmd, "project")
	return cmd
}
