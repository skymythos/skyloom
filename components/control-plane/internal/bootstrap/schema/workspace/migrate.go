// Package workspaceschema 独占拆分前的工作区混合 schema 迁移历史。
// 运行时数据分属 userstate、Chat、model 与 connector；历史 SQL 必须原样有序执行。
package workspaceschema

import (
	"context"
	"embed"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrate 在 identity schema 之后、领域仓库启动之前重放原始迁移；不提供业务读写入口。
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read workspace experience migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		body, readErr := migrationFiles.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			return fmt.Errorf("read workspace experience migration %s: %w", entry.Name(), readErr)
		}
		if _, err = pool.Exec(ctx, string(body)); err != nil {
			return fmt.Errorf("migrate workspace experience %s: %w", entry.Name(), err)
		}
	}
	return nil
}
