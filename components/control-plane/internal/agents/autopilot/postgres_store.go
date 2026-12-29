package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/appclaim"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// PostgresStore implements Store backed by PostgreSQL tables.
type PostgresStore struct {
	pool  *pgxpool.Pool
	query pgQuerier
}

// NewPostgresStore constructs a PostgresStore using pool.
func NewPostgresStore(pool *pgxpool.Pool) PostgresStore {
	return PostgresStore{pool: pool, query: pool}
}

const migrateSchemaSQL = `
CREATE TABLE IF NOT EXISTS autopilot_managed_agents (
    workspace_id TEXT NOT NULL,
    id TEXT NOT NULL,
    slug TEXT NOT NULL,
    revision BIGINT NOT NULL,
    published_version INTEGER,
    body JSONB NOT NULL,
    deleted_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS autopilot_managed_agents_slug_uniq
    ON autopilot_managed_agents (workspace_id, slug) WHERE deleted_at IS NULL;
CREATE TABLE IF NOT EXISTS autopilot_managed_agent_versions (
    workspace_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    digest TEXT NOT NULL,
    body JSONB NOT NULL,
    published_by TEXT NOT NULL DEFAULT '',
    published_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, agent_id, version)
);
CREATE TABLE IF NOT EXISTS autopilot_managed_agent_publish_receipts (
    workspace_id TEXT NOT NULL,
    actor_id TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    request_digest TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, actor_id, idempotency_key)
);
CREATE TABLE IF NOT EXISTS autopilot_managed_agent_release_availability (
    workspace_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    availability TEXT NOT NULL CHECK (availability IN ('available', 'draining', 'revoked')),
    PRIMARY KEY (workspace_id, agent_id, version),
    FOREIGN KEY (workspace_id, agent_id, version) REFERENCES autopilot_managed_agent_versions(workspace_id, agent_id, version)
);
CREATE TABLE IF NOT EXISTS autopilot_sessions (
    workspace_id TEXT NOT NULL,
    id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    agent_slug TEXT NOT NULL,
    agent_version INTEGER NOT NULL,
    managed_run_id TEXT NOT NULL,
    channel TEXT NOT NULL,
    caller_id TEXT NOT NULL DEFAULT '',
    scope_key TEXT NOT NULL DEFAULT '',
    body JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, id)
);
ALTER TABLE autopilot_sessions ADD COLUMN IF NOT EXISTS create_key TEXT;
ALTER TABLE autopilot_sessions ADD COLUMN IF NOT EXISTS intent_digest TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS autopilot_sessions_create_key_idx
    ON autopilot_sessions (workspace_id, create_key) WHERE create_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS autopilot_sessions_agent_idx
    ON autopilot_sessions (workspace_id, agent_id, created_at DESC);
CREATE TABLE IF NOT EXISTS autopilot_session_events (
    workspace_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    seq BIGINT NOT NULL,
    id TEXT NOT NULL,
    kind TEXT NOT NULL,
    actor_id TEXT NOT NULL DEFAULT '',
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, session_id, seq)
);
`

// Migrate creates Autopilot tables and indexes if missing.
func (s PostgresStore) Migrate(ctx context.Context) error {
	if _, err := s.query.Exec(ctx, migrateSchemaSQL); err != nil {
		return err
	}
	if _, err := s.query.Exec(ctx, migrateIMSchemaSQL); err != nil {
		return err
	}
	if s.pool != nil {
		return appclaim.Migrate(ctx, s.pool)
	}
	return nil
}

func scanJSONBody[T any](row pgx.Row) (T, error) {
	var out T
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, ErrNotFound
		}
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, err
	}
	return out, nil
}

func listJSONBodies[T any](rows pgx.Rows) ([]T, error) {
	defer rows.Close()
	out := make([]T, 0)
	for rows.Next() {
		item, err := scanJSONBody[T](rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

const agentSelectCol = `a.body || jsonb_build_object('revision', a.revision, 'publishedVersion', a.published_version)`

func (s PostgresStore) ListAgents(ctx context.Context, workspaceID string) ([]ManagedAgent, error) {
	rows, err := s.query.Query(ctx, `SELECT `+agentSelectCol+` FROM autopilot_managed_agents a WHERE a.workspace_id=$1 AND a.deleted_at IS NULL ORDER BY a.id ASC`, workspaceID)
	if err != nil {
		return nil, err
	}
	return listJSONBodies[ManagedAgent](rows)
}

func (s PostgresStore) ListAllAgents(ctx context.Context) ([]ManagedAgent, error) {
	rows, err := s.query.Query(ctx, `SELECT `+agentSelectCol+` FROM autopilot_managed_agents a WHERE a.deleted_at IS NULL ORDER BY a.id ASC`)
	if err != nil {
		return nil, err
	}
	return listJSONBodies[ManagedAgent](rows)
}

func (s PostgresStore) GetAgent(ctx context.Context, workspaceID, agentID string) (ManagedAgent, error) {
	return scanJSONBody[ManagedAgent](s.query.QueryRow(ctx, `SELECT `+agentSelectCol+` FROM autopilot_managed_agents a WHERE a.workspace_id=$1 AND a.id=$2 AND a.deleted_at IS NULL`, workspaceID, agentID))
}

func (s PostgresStore) GetAgentBySlug(ctx context.Context, workspaceID, slug string) (ManagedAgent, error) {
	return scanJSONBody[ManagedAgent](s.query.QueryRow(ctx, `SELECT `+agentSelectCol+` FROM autopilot_managed_agents a WHERE a.workspace_id=$1 AND a.slug=$2 AND a.deleted_at IS NULL`, workspaceID, slug))
}

func checkedRevision(rev uint64) (int64, error) {
	if rev > math.MaxInt64 {
		return 0, ErrConflict
	}
	return int64(rev), nil
}

func (s PostgresStore) SaveAgent(ctx context.Context, agent ManagedAgent, expectedRevision uint64) (ManagedAgent, error) {
	if expectedRevision == 0 {
		return s.insertAgent(ctx, agent)
	}
	return s.updateAgent(ctx, agent, expectedRevision)
}

func (s PostgresStore) insertAgent(ctx context.Context, agent ManagedAgent) (ManagedAgent, error) {
	agent.Revision = 1
	raw, err := json.Marshal(agent)
	if err != nil {
		return ManagedAgent{}, err
	}
	tag, err := s.query.Exec(ctx, `INSERT INTO autopilot_managed_agents(workspace_id,id,slug,revision,published_version,body,created_at,updated_at) VALUES($1,$2,$3,1,$4,$5,$6,$7) ON CONFLICT (workspace_id,id) DO NOTHING`,
		agent.WorkspaceID, agent.ID, agent.Slug, agent.PublishedVersion, raw, agent.CreatedAt, agent.UpdatedAt)
	if isUniqueViolation(err) || (err == nil && tag.RowsAffected() != 1) {
		return ManagedAgent{}, ErrConflict
	}
	if err != nil {
		return ManagedAgent{}, err
	}
	return agent, nil
}

func (s PostgresStore) updateAgent(ctx context.Context, agent ManagedAgent, expectedRevision uint64) (ManagedAgent, error) {
	agent.Revision = expectedRevision + 1
	nextRev, revErr := checkedRevision(agent.Revision)
	expRev, expErr := checkedRevision(expectedRevision)
	if revErr != nil || expErr != nil {
		return ManagedAgent{}, ErrConflict
	}
	raw, err := json.Marshal(agent)
	if err != nil {
		return ManagedAgent{}, err
	}
	tag, err := s.query.Exec(ctx, `UPDATE autopilot_managed_agents SET slug=$3,revision=$4,body=$5,updated_at=$6 WHERE workspace_id=$1 AND id=$2 AND revision=$7 AND deleted_at IS NULL`,
		agent.WorkspaceID, agent.ID, agent.Slug, nextRev, raw, agent.UpdatedAt, expRev)
	if isUniqueViolation(err) {
		return ManagedAgent{}, ErrConflict
	}
	if err != nil {
		return ManagedAgent{}, err
	}
	if tag.RowsAffected() != 1 {
		if _, gErr := s.GetAgent(ctx, agent.WorkspaceID, agent.ID); errors.Is(gErr, ErrNotFound) {
			return ManagedAgent{}, ErrNotFound
		}
		return ManagedAgent{}, ErrConflict
	}
	return agent, nil
}

func (s PostgresStore) deleteAgentLocked(ctx context.Context, workspaceID, agentID string, deletedAt time.Time) error {
	tag, err := s.query.Exec(ctx, `UPDATE autopilot_managed_agents SET deleted_at=$3,updated_at=$3 WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL`, workspaceID, agentID, deletedAt.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s PostgresStore) GetVersion(ctx context.Context, workspaceID, agentID string, version int) (ManagedAgentVersion, error) {
	return scanJSONBody[ManagedAgentVersion](s.query.QueryRow(ctx, `SELECT body FROM autopilot_managed_agent_versions WHERE workspace_id=$1 AND agent_id=$2 AND version=$3`, workspaceID, agentID, version))
}

func (s PostgresStore) LatestVersion(ctx context.Context, workspaceID, agentID string) (ManagedAgentVersion, error) {
	return scanJSONBody[ManagedAgentVersion](s.query.QueryRow(ctx, `SELECT body FROM autopilot_managed_agent_versions WHERE workspace_id=$1 AND agent_id=$2 ORDER BY version DESC LIMIT 1`, workspaceID, agentID))
}

func (s PostgresStore) ListVersions(ctx context.Context, workspaceID, agentID string) ([]ManagedAgentVersion, error) {
	rows, err := s.query.Query(ctx, `SELECT body FROM autopilot_managed_agent_versions WHERE workspace_id=$1 AND agent_id=$2 ORDER BY version ASC`, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	return listJSONBodies[ManagedAgentVersion](rows)
}

func (s PostgresStore) CreateSession(ctx context.Context, sess Session) (Session, error) {
	return s.insertSession(ctx, sess, sessionCommand{})
}

func (s PostgresStore) insertSession(ctx context.Context, sess Session, cmd sessionCommand) (Session, error) {
	raw, err := json.Marshal(sess)
	if err != nil {
		return Session{}, err
	}
	tag, err := s.query.Exec(ctx, `INSERT INTO autopilot_sessions(workspace_id,id,agent_id,agent_slug,agent_version,managed_run_id,channel,caller_id,scope_key,body,created_at,updated_at,create_key,intent_digest) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,NULLIF($13,''),NULLIF($14,'')) ON CONFLICT DO NOTHING`,
		sess.WorkspaceID, sess.ID, sess.AgentID, sess.AgentSlug, sess.AgentVersion, sess.ManagedRunID, sess.Channel, sess.CallerID, sess.ScopeKey, raw, sess.CreatedAt, sess.UpdatedAt, cmd.key, cmd.digest)
	if err != nil {
		return Session{}, err
	}
	if tag.RowsAffected() != 1 {
		return Session{}, ErrConflict
	}
	return sess, nil
}

func (s PostgresStore) GetSession(ctx context.Context, workspaceID, sessionID string) (Session, error) {
	return scanJSONBody[Session](s.query.QueryRow(ctx, `SELECT body FROM autopilot_sessions WHERE workspace_id=$1 AND id=$2`, workspaceID, sessionID))
}

func (s PostgresStore) ListSessions(ctx context.Context, workspaceID, agentID string) ([]Session, error) {
	query := `SELECT body FROM autopilot_sessions WHERE workspace_id=$1 AND ($2='' OR agent_id=$2) ORDER BY created_at DESC, id ASC`
	rows, err := s.query.Query(ctx, query, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	return listJSONBodies[Session](rows)
}

func (s PostgresStore) AppendEvent(ctx context.Context, workspaceID string, evt SessionEvent) (SessionEvent, error) {
	if _, err := s.GetSession(ctx, workspaceID, evt.SessionID); err != nil {
		return SessionEvent{}, err
	}
	payload := evt.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	const sql = `
INSERT INTO autopilot_session_events(workspace_id,session_id,seq,id,kind,actor_id,payload,created_at)
SELECT $1,$2,COALESCE((SELECT MAX(seq) FROM autopilot_session_events WHERE workspace_id=$1 AND session_id=$2),0)+1,$3,$4,$5,$6,$7
RETURNING seq`
	var seq int64
	if err := s.query.QueryRow(ctx, sql, workspaceID, evt.SessionID, evt.ID, evt.Kind, evt.ActorID, payload, evt.CreatedAt).Scan(&seq); err != nil {
		return SessionEvent{}, err
	}
	evt.Seq = uint64(max(seq, 1))
	return evt, nil
}

func (s PostgresStore) ListEvents(ctx context.Context, workspaceID, sessionID string) ([]SessionEvent, error) {
	if _, err := s.GetSession(ctx, workspaceID, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.query.Query(ctx, `SELECT id,session_id,seq,kind,actor_id,payload,created_at FROM autopilot_session_events WHERE workspace_id=$1 AND session_id=$2 ORDER BY seq ASC`, workspaceID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SessionEvent, 0)
	for rows.Next() {
		var e SessionEvent
		var seq int64
		if scanErr := rows.Scan(&e.ID, &e.SessionID, &seq, &e.Kind, &e.ActorID, &e.Payload, &e.CreatedAt); scanErr != nil {
			return nil, scanErr
		}
		e.Seq = uint64(max(seq, 0))
		out = append(out, e)
	}
	return out, rows.Err()
}
