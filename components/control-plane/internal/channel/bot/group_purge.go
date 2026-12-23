package botchannel

import (
	"context"
	_ "embed"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed group_purge_migration.sql
var groupPurgeMigration string

var ErrGroupDissolved = errors.New("bot group chat is dissolved")

// GroupPurge 持久保存受信渠道身份，供重启后重放领域解散确认。
// GroupChatID 只是可选回执，最终群资源身份以领域 ConfirmChannelDissolved 返回值为准。
type GroupPurge struct {
	Provider       string
	TenantID       string
	ChatID         string
	NamespaceID    string
	InstallationID string
	GroupChatID    string
}

// IsGroupDissolved 识别领域错误和数据库内容防护 trigger 的拒绝，不依赖错误文本。
func IsGroupDissolved(err error) bool {
	if errors.Is(err, ErrGroupDissolved) {
		return true
	}
	var database *pgconn.PgError
	return errors.As(err, &database) && database.Code == "55000" && database.ConstraintName == "lark_bot_chat_dissolved"
}

// Dissolve 原子提交渠道永久 fence、Bot 正文清理及待完成回执。
// 调用者必须先核验 trusted provider/tenant/installation；本方法不把被移群或权限丢失当成解散。
// 随后的领域确认/资源销毁失败仍可由 PendingGroupPurges 重启恢复。
func (s *PostgresStore) Dissolve(ctx context.Context, p GroupPurge) error {
	if !validGroupPurge(p) {
		return ErrConflict
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = markGroupPurge(ctx, tx, p); err != nil {
		return err
	}
	if err = purgeBotChat(ctx, tx, p.Provider, p.TenantID, p.ChatID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func validGroupPurge(p GroupPurge) bool {
	return strings.TrimSpace(p.Provider) != "" && strings.TrimSpace(p.TenantID) != "" && strings.TrimSpace(p.ChatID) != "" && strings.TrimSpace(p.NamespaceID) != "" && strings.TrimSpace(p.InstallationID) != ""
}

func markGroupPurge(ctx context.Context, tx pgx.Tx, p GroupPurge) error {
	_, err := tx.Exec(ctx, `INSERT INTO lark_bot_chat_lifecycle(provider,tenant_id,chat_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.Provider, p.TenantID, p.ChatID)
	if err != nil {
		return err
	}
	var namespace, installation string
	err = tx.QueryRow(ctx, `SELECT namespace_id,installation_id FROM lark_bot_chat_lifecycle WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 FOR UPDATE`, p.Provider, p.TenantID, p.ChatID).Scan(&namespace, &installation)
	if err != nil {
		return err
	}
	if namespace != "" && namespace != p.NamespaceID {
		return ErrConflict
	}
	if installation != "" && installation != p.InstallationID {
		return ErrConflict
	}
	_, err = tx.Exec(ctx, `UPDATE lark_bot_chat_lifecycle SET namespace_id=$4,installation_id=$5,
 group_chat_id=CASE WHEN $6='' THEN group_chat_id ELSE $6 END,dissolved_at=coalesce(dissolved_at,now())
 WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3`, p.Provider, p.TenantID, p.ChatID, p.NamespaceID, p.InstallationID, p.GroupChatID)
	return err
}

// DeleteGroupChat 幂等清理已 Dissolve 渠道的所有 Bot 正文；未持久确认解散的渠道拒绝清理。
func (s *PostgresStore) DeleteGroupChat(ctx context.Context, provider, tenant, chat string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var dissolved bool
	err = tx.QueryRow(ctx, `SELECT dissolved_at IS NOT NULL FROM lark_bot_chat_lifecycle WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 FOR UPDATE`, provider, tenant, chat).Scan(&dissolved)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if !dissolved {
		return ErrConflict
	}
	if err = purgeBotChat(ctx, tx, provider, tenant, chat); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func purgeBotChat(ctx context.Context, tx pgx.Tx, provider, tenant, chat string) error {
	statements := []string{
		`UPDATE lark_bot_events SET payload='{}'::jsonb WHERE (payload->>'provider'=$1 AND payload->>'tenantId'=$2 AND payload->>'chatId'=$3)
 OR event_id IN (SELECT event_id FROM lark_bot_jobs WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 AND event_id IS NOT NULL)`,
		`DELETE FROM lark_bot_replies WHERE provider=$1 AND tenant_id=$2 AND coalesce(nullif(event->>'chatId',''),session->>'chatId')=$3`,
		`DELETE FROM lark_bot_sessions WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3`,
		`DELETE FROM lark_bot_routes WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3`,
		`DELETE FROM lark_bot_jobs WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3`,
		`UPDATE lark_bot_chat_lifecycle SET bot_purged_at=now() WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 AND dissolved_at IS NOT NULL`,
	}
	for _, sql := range statements {
		if _, err := tx.Exec(ctx, sql, provider, tenant, chat); err != nil {
			return err
		}
	}
	return nil
}

// PendingGroupPurges 返回尚未完成领域解散/资源清理的受信渠道，不领取会丢失的内存租约。
func (s *PostgresStore) PendingGroupPurges(ctx context.Context, limit int) ([]GroupPurge, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT provider,tenant_id,chat_id,namespace_id,installation_id,group_chat_id FROM lark_bot_chat_lifecycle
 WHERE dissolved_at IS NOT NULL AND completed_at IS NULL ORDER BY dissolved_at,provider,tenant_id,chat_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pending []GroupPurge
	for rows.Next() {
		var p GroupPurge
		if err = rows.Scan(&p.Provider, &p.TenantID, &p.ChatID, &p.NamespaceID, &p.InstallationID, &p.GroupChatID); err != nil {
			return nil, err
		}
		pending = append(pending, p)
	}
	return pending, rows.Err()
}

// CompleteGroupPurge 仅在领域确认、Sandbox 和群数据清理全部持久成功后调用，永久保留 fence。
func (s *PostgresStore) CompleteGroupPurge(ctx context.Context, p GroupPurge) error {
	if !validGroupPurge(p) {
		return ErrConflict
	}
	tag, err := s.pool.Exec(ctx, `UPDATE lark_bot_chat_lifecycle SET completed_at=coalesce(completed_at,now()),
 group_chat_id=CASE WHEN $6='' THEN group_chat_id ELSE $6 END WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3
 AND namespace_id=$4 AND installation_id=$5 AND dissolved_at IS NOT NULL AND bot_purged_at IS NOT NULL`, p.Provider, p.TenantID, p.ChatID, p.NamespaceID, p.InstallationID, p.GroupChatID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func lockReplyChatWrite(ctx context.Context, tx pgx.Tx, id string) error {
	var provider, tenant, chat string
	err := tx.QueryRow(ctx, `SELECT provider,tenant_id,coalesce(nullif(event->>'chatId',''),session->>'chatId') FROM lark_bot_replies WHERE id=$1`, id).Scan(&provider, &tenant, &chat)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	return lockBotChatWrite(ctx, tx, provider, tenant, chat)
}

// lockBotChatWrite 必须先于任务/回复行锁调用，避免与解散清理形成反向锁序。
func lockBotChatWrite(ctx context.Context, tx pgx.Tx, provider, tenant, chat string) error {
	_, err := tx.Exec(ctx, `INSERT INTO lark_bot_chat_lifecycle(provider,tenant_id,chat_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, provider, tenant, chat)
	if err != nil {
		return err
	}
	var dissolved bool
	err = tx.QueryRow(ctx, `SELECT dissolved_at IS NOT NULL FROM lark_bot_chat_lifecycle WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 FOR SHARE`, provider, tenant, chat).Scan(&dissolved)
	if err != nil {
		return err
	}
	if dissolved {
		return ErrGroupDissolved
	}
	return nil
}
