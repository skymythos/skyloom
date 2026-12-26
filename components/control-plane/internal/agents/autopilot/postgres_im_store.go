package autopilot

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const migrateIMSchemaSQL = `
CREATE TABLE IF NOT EXISTS autopilot_im_connections (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    provider_family TEXT NOT NULL,
    app_id TEXT NOT NULL,
    external_scope TEXT NOT NULL,
    external_bot_id TEXT NOT NULL,
    bot_name TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    revision BIGINT NOT NULL DEFAULT 1,
    key_version TEXT NOT NULL DEFAULT '',
    credential_ciphertext TEXT NOT NULL,
    health TEXT NOT NULL DEFAULT 'pending',
    health_reason TEXT NOT NULL DEFAULT '',
    updated_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS autopilot_im_connections_agent_provider_uniq
    ON autopilot_im_connections (workspace_id, agent_id, provider) WHERE revoked_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS autopilot_im_connections_app_claim_uniq
    ON autopilot_im_connections (provider_family, app_id) WHERE revoked_at IS NULL;
CREATE INDEX IF NOT EXISTS autopilot_im_connections_active_idx
    ON autopilot_im_connections (enabled) WHERE revoked_at IS NULL;
CREATE TABLE IF NOT EXISTS autopilot_im_leases (
    connection_id TEXT PRIMARY KEY,
    owner TEXT NOT NULL,
    lease_token TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE IF NOT EXISTS autopilot_im_inbound_dedup (
    connection_id TEXT NOT NULL,
    event_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (connection_id, event_id)
);
CREATE TABLE IF NOT EXISTS autopilot_im_routes (
    connection_id TEXT NOT NULL,
    chat_id TEXT NOT NULL,
    thread_key TEXT NOT NULL DEFAULT '',
    workspace_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (connection_id, chat_id, thread_key)
);
`

const selectIMConnCols = `id,workspace_id,agent_id,provider,provider_family,app_id,external_scope,external_bot_id,bot_name,enabled,revision,key_version,credential_ciphertext,health,health_reason,updated_by,created_at,updated_at,revoked_at`

func scanIMConnection(row pgx.Row) (IMConnection, error) {
	var c IMConnection
	var rev int64
	if err := row.Scan(
		&c.ID, &c.WorkspaceID, &c.AgentID, &c.Provider, &c.ProviderFamily,
		&c.AppID, &c.ExternalScope, &c.ExternalBotID, &c.BotName, &c.Enabled,
		&rev, &c.KeyVersion, &c.CredentialCiphertext, &c.Health, &c.HealthReason,
		&c.UpdatedBy, &c.CreatedAt, &c.UpdatedAt, &c.RevokedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return IMConnection{}, ErrNotFound
		}
		return IMConnection{}, err
	}
	c.Revision = uint64(max(rev, 1))
	return c, nil
}

// UpsertIMConnection 写入或更新一条托管 Agent IM 连接记录。
func (s PostgresStore) UpsertIMConnection(ctx context.Context, conn IMConnection) (IMConnection, error) {
	const sql = `
INSERT INTO autopilot_im_connections (
    id,workspace_id,agent_id,provider,provider_family,app_id,external_scope,external_bot_id,
    bot_name,enabled,revision,key_version,credential_ciphertext,health,health_reason,updated_by,created_at,updated_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,1,$11,$12,$13,$14,$15,$16,$17)
ON CONFLICT (workspace_id, agent_id, provider) WHERE revoked_at IS NULL
DO UPDATE SET
    provider_family=EXCLUDED.provider_family,
    app_id=EXCLUDED.app_id,
    external_scope=EXCLUDED.external_scope,
    external_bot_id=EXCLUDED.external_bot_id,
    bot_name=EXCLUDED.bot_name,
    enabled=EXCLUDED.enabled,
    revision=autopilot_im_connections.revision+1,
    key_version=EXCLUDED.key_version,
    credential_ciphertext=EXCLUDED.credential_ciphertext,
    health=EXCLUDED.health,
    health_reason=EXCLUDED.health_reason,
    updated_by=EXCLUDED.updated_by,
    updated_at=EXCLUDED.updated_at
RETURNING ` + selectIMConnCols
	row := s.query.QueryRow(ctx, sql,
		conn.ID, conn.WorkspaceID, conn.AgentID, conn.Provider, conn.ProviderFamily,
		conn.AppID, conn.ExternalScope, conn.ExternalBotID, conn.BotName, conn.Enabled,
		conn.KeyVersion, conn.CredentialCiphertext, conn.Health, conn.HealthReason,
		conn.UpdatedBy, conn.CreatedAt.UTC(), conn.UpdatedAt.UTC(),
	)
	out, err := scanIMConnection(row)
	if isIMAppClaimViolation(err) {
		return IMConnection{}, s.imClaimConflictError(ctx, conn.ProviderFamily, conn.AppID)
	}
	if isUniqueViolation(err) {
		return IMConnection{}, ErrConflict
	}
	return out, err
}

func isIMAppClaimViolation(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	return pgErr.ConstraintName == "autopilot_im_connections_app_claim_uniq" || pgErr.ConstraintName == "im_application_claims_pkey"
}

// GetIMConnection 按连接 ID 返回未撤销的 IM 连接。
func (s PostgresStore) GetIMConnection(ctx context.Context, connectionID string) (IMConnection, error) {
	return scanIMConnection(s.query.QueryRow(ctx,
		`SELECT `+selectIMConnCols+` FROM autopilot_im_connections WHERE id=$1 AND revoked_at IS NULL`, connectionID))
}

// GetIMConnectionByAgentProvider 按工作区、Agent 与渠道查询未撤销的 IM 连接。
func (s PostgresStore) GetIMConnectionByAgentProvider(ctx context.Context, workspaceID, agentID, provider string) (IMConnection, error) {
	return scanIMConnection(s.query.QueryRow(ctx,
		`SELECT `+selectIMConnCols+` FROM autopilot_im_connections WHERE workspace_id=$1 AND agent_id=$2 AND provider=$3 AND revoked_at IS NULL`,
		workspaceID, agentID, provider))
}

// ListActiveIMConnections 列出所有已启用且未撤销的托管 Agent IM 连接。
func (s PostgresStore) ListActiveIMConnections(ctx context.Context) ([]IMConnection, error) {
	rows, err := s.query.Query(ctx,
		`SELECT `+selectIMConnCols+` FROM autopilot_im_connections WHERE revoked_at IS NULL AND enabled=TRUE ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]IMConnection, 0)
	for rows.Next() {
		conn, scanErr := scanIMConnection(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, conn)
	}
	return out, rows.Err()
}

// SetIMConnectionEnabled 切换 IM 连接启用状态并递增 Revision。
func (s PostgresStore) SetIMConnectionEnabled(ctx context.Context, workspaceID, agentID, provider string, enabled bool, updatedBy string, now time.Time) (IMConnection, error) {
	health := IMHealthDisabled
	if enabled {
		health = IMHealthPending
	}
	row := s.query.QueryRow(ctx, `
UPDATE autopilot_im_connections
SET enabled=$4, health=$5, health_reason='', revision=revision+1, updated_by=$6, updated_at=$7
WHERE workspace_id=$1 AND agent_id=$2 AND provider=$3 AND revoked_at IS NULL
RETURNING `+selectIMConnCols, workspaceID, agentID, provider, enabled, health, updatedBy, now.UTC())
	return scanIMConnection(row)
}

// RevokeIMConnection 撤销指定 Agent 的某渠道连接并清理其租约。
func (s PostgresStore) RevokeIMConnection(ctx context.Context, workspaceID, agentID, provider string, now time.Time) error {
	var connID string
	err := s.query.QueryRow(ctx, `
UPDATE autopilot_im_connections
SET enabled=FALSE, health='disabled', health_reason='', revoked_at=$4, updated_at=$4, revision=revision+1
WHERE workspace_id=$1 AND agent_id=$2 AND provider=$3 AND revoked_at IS NULL
RETURNING id`, workspaceID, agentID, provider, now.UTC()).Scan(&connID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	_, _ = s.query.Exec(ctx, `DELETE FROM autopilot_im_leases WHERE connection_id=$1`, connID)
	return nil
}

// RevokeAgentIMConnections 撤销指定 Agent 下的所有未撤销 IM 连接。
func (s PostgresStore) RevokeAgentIMConnections(ctx context.Context, workspaceID, agentID string, now time.Time) error {
	_, err := s.query.Exec(ctx, `
WITH revoked AS (
    UPDATE autopilot_im_connections
    SET enabled=FALSE, health='disabled', health_reason='', revoked_at=$3, updated_at=$3, revision=revision+1
    WHERE workspace_id=$1 AND agent_id=$2 AND revoked_at IS NULL
    RETURNING id
)
DELETE FROM autopilot_im_leases WHERE connection_id IN (SELECT id FROM revoked)`,
		workspaceID, agentID, now.UTC())
	return err
}

// UpdateIMConnectionHealth 更新连接的运行时健康状态与原因。
func (s PostgresStore) UpdateIMConnectionHealth(ctx context.Context, connectionID, health, reason string, now time.Time) (IMConnection, error) {
	row := s.query.QueryRow(ctx, `
UPDATE autopilot_im_connections
SET health=$2, health_reason=$3, updated_at=$4
WHERE id=$1 AND revoked_at IS NULL
RETURNING `+selectIMConnCols, connectionID, health, reason, now.UTC())
	return scanIMConnection(row)
}

// AcquireIMLease 抢占或续租指定连接的多副本租约。
func (s PostgresStore) AcquireIMLease(ctx context.Context, connectionID, owner, token string, ttl time.Duration, now time.Time) (bool, error) {
	ts := now.UTC()
	exp := ts.Add(ttl)
	tag, err := s.query.Exec(ctx, `
INSERT INTO autopilot_im_leases (connection_id, owner, lease_token, expires_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (connection_id) DO UPDATE
SET owner=EXCLUDED.owner, lease_token=EXCLUDED.lease_token, expires_at=EXCLUDED.expires_at
WHERE autopilot_im_leases.expires_at <= $5
   OR (autopilot_im_leases.owner = EXCLUDED.owner AND autopilot_im_leases.lease_token = EXCLUDED.lease_token)`,
		connectionID, owner, token, exp, ts)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseIMLease 释放由当前 owner 与 token 持有的租约。
func (s PostgresStore) ReleaseIMLease(ctx context.Context, connectionID, owner, token string) error {
	_, err := s.query.Exec(ctx, `DELETE FROM autopilot_im_leases WHERE connection_id=$1 AND owner=$2 AND lease_token=$3`,
		connectionID, owner, token)
	return err
}

// RecordIMInboundEvent 幂等记录入站事件 ID，首次返回 true，重复返回 false。
func (s PostgresStore) RecordIMInboundEvent(ctx context.Context, connectionID, eventID string, now time.Time) (bool, error) {
	tag, err := s.query.Exec(ctx, `
INSERT INTO autopilot_im_inbound_dedup (connection_id, event_id, created_at)
VALUES ($1, $2, $3) ON CONFLICT (connection_id, event_id) DO NOTHING`,
		connectionID, eventID, now.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// GetIMRoute 查询指定聊天的托管 Agent 会话路由。
func (s PostgresStore) GetIMRoute(ctx context.Context, connectionID, chatID, threadKey string) (IMRoute, error) {
	var r IMRoute
	err := s.query.QueryRow(ctx, `
SELECT connection_id, chat_id, thread_key, workspace_id, agent_id, session_id, updated_at
FROM autopilot_im_routes WHERE connection_id=$1 AND chat_id=$2 AND thread_key=$3`,
		connectionID, chatID, threadKey).Scan(&r.ConnectionID, &r.ChatID, &r.ThreadKey, &r.WorkspaceID, &r.AgentID, &r.SessionID, &r.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return IMRoute{}, ErrNotFound
	}
	return r, err
}

// SaveIMRoute 写入或更新聊天到托管 Agent 会话的路由。
func (s PostgresStore) SaveIMRoute(ctx context.Context, route IMRoute) error {
	_, err := s.query.Exec(ctx, `
INSERT INTO autopilot_im_routes (connection_id, chat_id, thread_key, workspace_id, agent_id, session_id, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (connection_id, chat_id, thread_key) DO UPDATE
SET workspace_id=EXCLUDED.workspace_id, agent_id=EXCLUDED.agent_id, session_id=EXCLUDED.session_id, updated_at=EXCLUDED.updated_at`,
		route.ConnectionID, route.ChatID, route.ThreadKey, route.WorkspaceID, route.AgentID, route.SessionID, route.UpdatedAt.UTC())
	return err
}

func (s PostgresStore) checkIMAppClaim(ctx context.Context, workspaceID, agentID, provider, providerFamily, appID string) error {
	trimmedApp := strings.TrimSpace(appID)
	if trimmedApp == "" {
		return nil
	}
	q := s.query
	if s.pool != nil {
		q = s.pool
	}
	var table, connID string
	err := q.QueryRow(ctx, `SELECT connection_table, connection_id FROM im_application_claims WHERE provider_family=$1 AND app_id=$2`, providerFamily, trimmedApp).Scan(&table, &connID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if table == "autopilot_im_connections" {
		existing, getErr := s.GetIMConnectionByAgentProvider(ctx, workspaceID, agentID, provider)
		if getErr == nil && existing.ID == connID {
			return nil
		}
	}
	return s.imClaimConflictError(ctx, providerFamily, trimmedApp)
}

func (s PostgresStore) imClaimConflictError(ctx context.Context, providerFamily, appID string) error {
	q := s.query
	if s.pool != nil {
		q = s.pool
	}
	var table, connID string
	err := q.QueryRow(ctx, `SELECT connection_table, connection_id FROM im_application_claims WHERE provider_family=$1 AND app_id=$2`, providerFamily, appID).Scan(&table, &connID)
	if err != nil {
		return ErrIMAppAlreadyBound
	}
	switch table {
	case "autopilot_im_connections":
		var name, agentID string
		if qErr := q.QueryRow(ctx, `SELECT a.id, COALESCE(NULLIF(a.body->>'name', ''), a.slug, a.id) FROM autopilot_im_connections c JOIN autopilot_managed_agents a ON a.workspace_id=c.workspace_id AND a.id=c.agent_id WHERE c.id=$1`, connID).Scan(&agentID, &name); qErr == nil && name != "" {
			return &IMAppAlreadyBoundError{AppID: appID, HolderKind: "managed_agent", HolderName: name, HolderID: agentID}
		}
	case "enterprise_connector_provider_configs", "im_bot_connections":
		return &IMAppAlreadyBoundError{AppID: appID, HolderKind: "platform_bot", HolderID: connID}
	}
	return ErrIMAppAlreadyBound
}

func (s PostgresStore) upsertIMBindingTx(ctx context.Context, workspaceID, agentID string, conn IMConnection, binding IMChannelBinding, updatedBy string, now time.Time) (IMConnection, ManagedAgent, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	scoped := PostgresStore{pool: s.pool, query: tx}
	agent, err := scoped.getAgentForUpdate(ctx, workspaceID, agentID)
	if err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	stored, err := scoped.UpsertIMConnection(ctx, conn)
	if err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	binding.ConnectionID = stored.ID
	upsertIMBinding(&agent.Channels, binding)
	agent.UpdatedBy = updatedBy
	agent.UpdatedAt = now
	agent.HasDraftChanges = true
	saved, err := scoped.updateAgent(ctx, agent, agent.Revision)
	if err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	return stored, saved, nil
}

func (s PostgresStore) setIMBindingStateTx(ctx context.Context, workspaceID, agentID, provider string, enabled bool, _ bool, updatedBy string, now time.Time, build func(IMConnection, bool) IMChannelBinding) (IMConnection, ManagedAgent, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	scoped := PostgresStore{pool: s.pool, query: tx}
	agent, err := scoped.getAgentForUpdate(ctx, workspaceID, agentID)
	if err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	conn, err := scoped.SetIMConnectionEnabled(ctx, workspaceID, agentID, provider, enabled, updatedBy, now)
	if err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	upsertIMBinding(&agent.Channels, build(conn, agent.PublishedVersion != nil))
	agent.UpdatedBy = updatedBy
	agent.UpdatedAt = now
	saved, err := scoped.updateAgent(ctx, agent, agent.Revision)
	if err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	return conn, saved, nil
}

func (s PostgresStore) unbindIMBindingTx(ctx context.Context, workspaceID, agentID, provider, updatedBy string, now time.Time) (ManagedAgent, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ManagedAgent{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	scoped := PostgresStore{query: tx}
	agent, err := scoped.getAgentForUpdate(ctx, workspaceID, agentID)
	if err != nil {
		return ManagedAgent{}, err
	}
	if err := scoped.RevokeIMConnection(ctx, workspaceID, agentID, provider, now); err != nil {
		return ManagedAgent{}, err
	}
	removeIMBinding(&agent.Channels, provider)
	agent.UpdatedBy = updatedBy
	agent.UpdatedAt = now
	saved, err := scoped.updateAgent(ctx, agent, agent.Revision)
	if err != nil {
		return ManagedAgent{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ManagedAgent{}, err
	}
	return saved, nil
}

func (s PostgresStore) getAgentForUpdate(ctx context.Context, workspaceID, agentID string) (ManagedAgent, error) {
	return scanJSONBody[ManagedAgent](s.query.QueryRow(ctx, `SELECT `+agentSelectCol+` FROM autopilot_managed_agents a WHERE a.workspace_id=$1 AND a.id=$2 AND a.deleted_at IS NULL FOR UPDATE`, workspaceID, agentID))
}

func (s PostgresStore) DeleteIMRoute(ctx context.Context, connectionID, chatID, threadKey string) error {
	_, err := s.query.Exec(ctx, `DELETE FROM autopilot_im_routes WHERE connection_id=$1 AND chat_id=$2 AND thread_key=$3`,
		connectionID, chatID, threadKey)
	return err
}
