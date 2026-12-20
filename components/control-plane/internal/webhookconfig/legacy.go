package webhookconfig

import (
	"context"
	"strings"
)

// ImportConsolePublicBaseURL 只为未初始化的字段导入旧部署地址；管理员保存过的空值也不会被覆盖。
// NULL 仅表示迁移前尚未处理，API 保存始终写入明确的空字符串或地址。
func (r *PostgresRepository) ImportConsolePublicBaseURL(ctx context.Context, legacy string) error {
	if r == nil || r.pool == nil {
		return ErrUnavailable
	}
	var initialized bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM platform_webhook_config
		WHERE singleton=true AND console_public_base_url IS NOT NULL)`).Scan(&initialized); err != nil {
		return err
	}
	if initialized {
		return nil
	}
	if strings.TrimSpace(legacy) == "" {
		_, err := r.pool.Exec(ctx, `UPDATE platform_webhook_config SET console_public_base_url=''
			WHERE singleton=true AND console_public_base_url IS NULL`)
		return err
	}
	address, err := canonicalURL(legacy)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `INSERT INTO platform_webhook_config(singleton,public_base_url,console_public_base_url,revision)
		VALUES(true,'',$1,1) ON CONFLICT(singleton) DO UPDATE
		SET console_public_base_url=EXCLUDED.console_public_base_url,revision=platform_webhook_config.revision+1
		WHERE platform_webhook_config.console_public_base_url IS NULL`, address)
	return err
}
