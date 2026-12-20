package observability

import (
	"context"
	"errors"
	"strings"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

// FactMigrationID 标识同一目标统计存储内的源执行，不混用不同工作区的同名运行。
type FactMigrationID struct{ WorkspaceID, ExecutionID string }

// FactMigration 的指纹由版本化源快照产生；Facts是完整写入后必须存在的canonical事实。
// RequireFlow仅用于正式Flow运行，试运行不凭空创建归属。
type FactMigration struct {
	ID           FactMigrationID
	Fingerprint  string
	CreatedAt    time.Time
	DefinitionID string
	RequireFlow  bool
	Facts        []observation.Fact
}

// FactMigrationStore 允许生产者批量核对目标检查点和实际数据，而非依赖源数据库永久标记。
// Confirm只在完整事实写入成功后调用；目标数据重建、过期或部分丢失必须使Check返回false。
type FactMigrationStore interface {
	EnsureFactMigrations(context.Context) error
	CheckFactMigrations(context.Context, []FactMigration) (map[FactMigrationID]bool, error)
	ConfirmFactMigrations(context.Context, []FactMigration) error
}

const factMigrationsDDL = `CREATE TABLE IF NOT EXISTS fusion_fact_migrations_v1 (
 created_at TIMESTAMP(9) NOT NULL TIME INDEX,
 workspace_id STRING NOT NULL, execution_id STRING NOT NULL, fingerprint STRING NOT NULL,
 PRIMARY KEY (workspace_id,execution_id)
) ENGINE=mito WITH (append_mode='false',merge_mode='last_row',ttl='90d',skip_wal='false')`

// EnsureFactMigrations 在目标存储建立可失效的版本指纹表；不修改源数据库。
func (s *GreptimeFacts) EnsureFactMigrations(ctx context.Context) error {
	_, err := s.sql(ctx, factMigrationsDDL)
	return err
}

func validateFactMigrations(sources []FactMigration) error {
	if len(sources) > 100 {
		return errors.New("fact migration batch exceeds 100 executions")
	}
	seen := map[FactMigrationID]bool{}
	for _, source := range sources {
		if !validFactMigrationIdentity(source) || seen[source.ID] {
			return errors.New("invalid or duplicate fact migration source")
		}
		if err := validateFacts(source.ID.WorkspaceID, source.ID.ExecutionID, source.Facts); err != nil {
			return err
		}
		seen[source.ID] = true
	}
	return nil
}

func validFactMigrationIdentity(source FactMigration) bool {
	if source.CreatedAt.IsZero() || len(source.Fingerprint) > 256 || strings.TrimSpace(source.Fingerprint) == "" {
		return false
	}
	if ValidateTaskQuery(TaskQuery{WorkspaceID: source.ID.WorkspaceID, TaskID: source.ID.ExecutionID}) != nil {
		return false
	}
	return !source.RequireFlow || source.DefinitionID != ""
}
