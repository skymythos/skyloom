// Package main 提供停机窗口一次性离线迁移命令行工具：将已回放收敛的沙盒对话导出包导入控制面 PG + S3 并核验切流。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"
)

func main() {
	if err := newRootCommand().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type migrateOptions struct {
	exportFile        string
	databaseURL       string
	verifyOnly        bool
	s3Endpoint        string
	s3Bucket          string
	s3Region          string
	s3AccessKey       string
	s3SecretKey       string
	s3PathStyle       bool
	pvcDir            string
	orgID             string
	workspaceS3Prefix string
}

func newRootCommand() *cobra.Command {
	opts := migrateOptions{
		databaseURL:       os.Getenv("FUSION_DATABASE_URL"),
		s3Endpoint:        os.Getenv("FUSION_S3_ENDPOINT"),
		s3Bucket:          os.Getenv("FUSION_S3_BUCKET"),
		s3Region:          os.Getenv("FUSION_S3_REGION"),
		s3AccessKey:       os.Getenv("FUSION_S3_ACCESS_KEY"),
		s3SecretKey:       os.Getenv("FUSION_S3_SECRET_KEY"),
		s3PathStyle:       true,
		orgID:             "default",
		workspaceS3Prefix: "managed-transcripts",
	}
	cmd := &cobra.Command{
		Use:           "fusion-migrate-conversations",
		Short:         "Offline maintenance-window cutover from sandbox SQLite export bundle into control-plane PostgreSQL + S3",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runMigration(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.exportFile, "export-file", "", "Path to recovered agentconversation export bundle JSON")
	cmd.Flags().StringVar(&opts.databaseURL, "database-url", opts.databaseURL, "Target control-plane PostgreSQL DSN")
	cmd.Flags().BoolVar(&opts.verifyOnly, "verify-only", false, "Validate preconditions and FK integrity without writing to PostgreSQL")
	cmd.Flags().StringVar(&opts.s3Endpoint, "s3-endpoint", opts.s3Endpoint, "Optional S3 endpoint for offloading >64KiB payloads")
	cmd.Flags().StringVar(&opts.s3Bucket, "s3-bucket", opts.s3Bucket, "Optional S3 bucket for >64KiB payloads")
	cmd.Flags().StringVar(&opts.s3Region, "s3-region", opts.s3Region, "Optional S3 region (default us-east-1)")
	cmd.Flags().StringVar(&opts.s3AccessKey, "s3-access-key", opts.s3AccessKey, "Optional S3 access key")
	cmd.Flags().StringVar(&opts.s3SecretKey, "s3-secret-key", opts.s3SecretKey, "Optional S3 secret key")
	cmd.Flags().BoolVar(&opts.s3PathStyle, "s3-path-style", opts.s3PathStyle, "Use path-style S3 addressing (false for virtual-hosted COS/OSS)")
	cmd.Flags().StringVar(&opts.pvcDir, "pvc-dir", "", "Optional legacy PVC workspace directory to migrate into 5-layer S3")
	cmd.Flags().StringVar(&opts.orgID, "org-id", opts.orgID, "Tenant org ID for PVC workspace S3 scope")
	cmd.Flags().StringVar(&opts.workspaceS3Prefix, "workspace-s3-prefix", opts.workspaceS3Prefix, "S3 prefix used by managed workspace sync")
	return cmd
}

func runMigration(ctx context.Context, opts migrateOptions) error {
	path := strings.TrimSpace(opts.exportFile)
	if path == "" {
		return errors.New("--export-file is required")
	}
	// #nosec G304 -- 运维停机迁移 CLI 显式读取管理员传入的本地导出包路径。
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read export bundle: %w", err)
	}
	var bundle conversationpg.ExportBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return fmt.Errorf("decode export bundle: %w", err)
	}
	store, cleanup, err := openTargetStore(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	mig, err := conversationpg.NewMigrator(store)
	if err != nil {
		return err
	}
	report, err := mig.RunCutover(ctx, bundle, opts.verifyOnly)
	if err != nil {
		return err
	}
	pvcReport, err := migratePVCDirIfRequested(ctx, opts, bundle)
	if err != nil {
		return err
	}
	result := struct {
		conversationpg.CutoverReport
		PVCMigration *workspacesync.PVCMigrationReport `json:"pvcMigration,omitempty"`
	}{CutoverReport: report, PVCMigration: pvcReport}
	out, _ := json.MarshalIndent(result, "", "  ")
	fmt.Println(string(out))
	return nil
}

func migratePVCDirIfRequested(ctx context.Context, opts migrateOptions, bundle conversationpg.ExportBundle) (*workspacesync.PVCMigrationReport, error) {
	if opts.verifyOnly || strings.TrimSpace(opts.pvcDir) == "" {
		return nil, nil
	}
	wsBlobs, err := openWorkspaceBlobSink(opts)
	if err != nil {
		return nil, err
	}
	if wsBlobs == nil {
		return nil, errors.New("--s3-endpoint and --s3-bucket are required when --pvc-dir is set")
	}
	scope := workspacesync.TenantScope{OrgID: opts.orgID, WorkspaceID: bundle.WorkspaceID, UserID: bundle.UserID}
	rep, err := workspacesync.NewSyncEngine(wsBlobs).MigrateDirectoryToS3(ctx, scope, opts.pvcDir, 1)
	if err != nil {
		return nil, err
	}
	return &rep, nil
}

func openWorkspaceBlobSink(opts migrateOptions) (transcriptstore.BlobSink, error) {
	if strings.TrimSpace(opts.s3Endpoint) == "" {
		return nil, nil
	}
	return transcriptstore.NewS3BlobSink(transcriptstore.S3Config{
		Endpoint:        opts.s3Endpoint,
		Bucket:          opts.s3Bucket,
		Prefix:          opts.workspaceS3Prefix,
		Region:          opts.s3Region,
		AccessKeyID:     opts.s3AccessKey,
		SecretAccessKey: opts.s3SecretKey,
		UsePathStyle:    opts.s3PathStyle,
	})
}

func openTargetStore(ctx context.Context, opts migrateOptions) (conversationpg.Store, func(), error) {
	if opts.verifyOnly {
		return conversationpg.NewMemoryStore(transcriptstore.NewMemoryBlobSink()), func() {}, nil
	}
	dsn := strings.TrimSpace(opts.databaseURL)
	if dsn == "" {
		return nil, nil, errors.New("--database-url or FUSION_DATABASE_URL is required")
	}
	blobs, err := openBlobSink(opts)
	if err != nil {
		return nil, nil, err
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, nil, err
	}
	pgStore := conversationpg.NewPostgresStore(pool, blobs)
	if err := pgStore.Migrate(ctx); err != nil {
		pool.Close()
		return nil, nil, err
	}
	return pgStore, pool.Close, nil
}

func openBlobSink(opts migrateOptions) (transcriptstore.BlobSink, error) {
	if strings.TrimSpace(opts.s3Endpoint) == "" {
		return nil, nil
	}
	return transcriptstore.NewS3BlobSink(transcriptstore.S3Config{
		Endpoint:        opts.s3Endpoint,
		Bucket:          opts.s3Bucket,
		Region:          opts.s3Region,
		AccessKeyID:     opts.s3AccessKey,
		SecretAccessKey: opts.s3SecretKey,
		UsePathStyle:    opts.s3PathStyle,
	})
}
