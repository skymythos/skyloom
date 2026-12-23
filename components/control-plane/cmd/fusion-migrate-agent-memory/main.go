// Package main 提供策略 B 原地只读扫描迁移工具 fusion-migrate-agent-memory，将旧 Mem0 表无向量迁移到 fusion_agent_memory。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/migrator"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/storepg"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"
)

type cliOptions struct {
	databaseURL  string
	sourceSchema string
	targetSchema string
	batchSize    int
	dryRun       bool
	skipVacuum   bool
}

func main() {
	if err := newRootCommand(os.Stdout).Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newRootCommand(out io.Writer) *cobra.Command {
	opts := cliOptions{
		databaseURL:  os.Getenv("FUSION_DATABASE_URL"),
		sourceSchema: migrator.DefaultSourceSchema,
		targetSchema: storepg.DefaultSchema,
		batchSize:    500,
	}
	cmd := &cobra.Command{
		Use:           "fusion-migrate-agent-memory",
		Short:         "Zero-LLM in-database migration from legacy Mem0 schema to fusion_agent_memory",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCLI(cmd.Context(), out, opts)
		},
	}
	cmd.Flags().StringVar(&opts.databaseURL, "database-url", opts.databaseURL, "PostgreSQL connection DSN (defaults to FUSION_DATABASE_URL)")
	cmd.Flags().StringVar(&opts.sourceSchema, "source-schema", opts.sourceSchema, "Legacy Mem0 source schema")
	cmd.Flags().StringVar(&opts.targetSchema, "target-schema", opts.targetSchema, "Target fusion_agent_memory schema")
	cmd.Flags().IntVar(&opts.batchSize, "batch-size", opts.batchSize, "Keyset scan batch size (1..5000)")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Scan and validate legacy rows without writing target tables")
	cmd.Flags().BoolVar(&opts.skipVacuum, "skip-vacuum", false, "Skip VACUUM ANALYZE after migration")
	return cmd
}

func runCLI(ctx context.Context, out io.Writer, opts cliOptions) error {
	dsn := strings.TrimSpace(opts.databaseURL)
	if dsn == "" {
		return errors.New("--database-url or FUSION_DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	report, err := migrator.Run(ctx, pool, migrator.Options{
		SourceSchema: opts.sourceSchema,
		TargetSchema: opts.targetSchema,
		BatchSize:    opts.batchSize,
		DryRun:       opts.dryRun,
		SkipVacuum:   opts.skipVacuum,
	})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}
