// Package schema 保留既有 Workflow SQL 迁移历史；运行期数据权威分别属于资产与规划。
package schema

import (
	"context"
	_ "embed"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_flow_registry.sql
var flowMigration string

//go:embed migrations/002_planning_requests.sql
var planningMigration string

//go:embed migrations/003_flow_visibility.sql
var visibilityMigration string

//go:embed migrations/004_flow_audit.sql
var auditMigration string

// Migrate 原样重放幂等的既有迁移；两个仓库复用同一历史，不拆改旧迁移。
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, flowMigration); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, planningMigration+visibilityMigration+auditMigration)
	return err
}
