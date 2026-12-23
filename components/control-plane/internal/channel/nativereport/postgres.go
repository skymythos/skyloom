package nativereport

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Postgres struct{ Pool *pgxpool.Pool }

const schema = `CREATE TABLE IF NOT EXISTS fusion_work_presentations (
 root_id text PRIMARY KEY, title text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS fusion_work_reports (
 id text PRIMARY KEY, root_id text NOT NULL, version bigint NOT NULL CHECK(version>0),
 command_id text NOT NULL, request_digest text NOT NULL, requirement_revision bigint NOT NULL,
 title text NOT NULL, summary text NOT NULL, body_key text NOT NULL, body_digest text NOT NULL,
 scope jsonb NOT NULL, connection jsonb NOT NULL,
 state text NOT NULL CHECK(state IN ('generated','creating_unknown','document_created','queued')),
 document_id text NOT NULL DEFAULT '', document_url text NOT NULL DEFAULT '', delivery_seq bigint NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now(), UNIQUE(root_id,version), UNIQUE(root_id,command_id)
);
CREATE INDEX IF NOT EXISTS fusion_work_reports_latest ON fusion_work_reports(root_id,version DESC);
ALTER TABLE fusion_work_reports ADD COLUMN IF NOT EXISTS failure_code text NOT NULL DEFAULT '';
ALTER TABLE fusion_work_reports ADD COLUMN IF NOT EXISTS materials jsonb;
CREATE TABLE IF NOT EXISTS fusion_work_material_inputs (
 root_id text NOT NULL,requirement_revision bigint NOT NULL,summary jsonb NOT NULL,
 PRIMARY KEY(root_id,requirement_revision)
);
CREATE TABLE IF NOT EXISTS fusion_work_material_versions (
 root_id text NOT NULL,revision bigint NOT NULL,input_id text NOT NULL,summary jsonb NOT NULL,
 PRIMARY KEY(root_id,revision),UNIQUE(root_id,input_id)
);
INSERT INTO fusion_work_material_versions(root_id,revision,input_id,summary) SELECT i.root_id,i.requirement_revision,i.summary->>'inputId',i.summary FROM fusion_work_material_inputs i WHERE i.summary->>'inputId' IS NOT NULL AND NOT EXISTS(SELECT 1 FROM fusion_work_material_versions v WHERE v.root_id=i.root_id AND v.input_id=i.summary->>'inputId') ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS fusion_work_material_decisions(root_id text NOT NULL,command_id text NOT NULL,fingerprint text NOT NULL,PRIMARY KEY(root_id,command_id));
CREATE TABLE IF NOT EXISTS fusion_work_intakes (
 execution_id text PRIMARY KEY,invocation_id text NOT NULL UNIQUE,root_id text NOT NULL DEFAULT '',
 owner_id text NOT NULL,workspace_id text NOT NULL,conversation_id text NOT NULL,
 scope jsonb NOT NULL,material_input_id text NOT NULL DEFAULT '',phase text NOT NULL DEFAULT 'collecting',
 decision_id text NOT NULL DEFAULT '',decision_digest text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS fusion_work_cards (
 root_id text PRIMARY KEY, message_id text NOT NULL, revision bigint NOT NULL, seq bigint NOT NULL,
 body_digest text NOT NULL, topic_id text NOT NULL, checked_at timestamptz NOT NULL DEFAULT now()
);`

func (p Postgres) Migrate(ctx context.Context) error {
	if _, err := p.Pool.Exec(ctx, schema); err != nil {
		return err
	}
	return p.migrateGroupCleanup(ctx)
}

const columns = `id,root_id,version,requirement_revision,title,summary,body_key,body_digest,scope,connection,state,document_id,document_url,delivery_seq,created_at,failure_code,materials`

func scan(row pgx.Row) (Version, error) {
	var v Version
	var scope, connection, materials []byte
	err := row.Scan(&v.ID, &v.RootID, &v.Number, &v.RequirementRevision, &v.Title, &v.Summary, &v.BodyKey, &v.Digest, &scope, &connection, &v.State, &v.DocumentID, &v.URL, &v.DeliverySeq, &v.CreatedAt, &v.FailureCode, &materials)
	if err != nil {
		return v, err
	}
	if json.Unmarshal(scope, &v.Scope) != nil || json.Unmarshal(connection, &v.Connection) != nil {
		return v, ErrInvalid
	}
	if len(materials) > 0 && json.Unmarshal(materials, &v.Materials) != nil {
		return v, ErrInvalid
	}
	return v, nil
}

func (p Postgres) Create(ctx context.Context, scope Scope, input Input, key, hash string) (Version, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Version{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockWork(ctx, tx, scope); err != nil {
		return Version{}, err
	}
	request, _ := json.Marshal(struct {
		Scope                  Scope
		Title, Summary, Digest string
		Connection             Connection
	}{scope, input.Title, input.Summary, hash, input.Connection})
	fingerprint := digest(request)
	prior, err := scan(tx.QueryRow(ctx, "SELECT "+columns+" FROM fusion_work_reports WHERE root_id=$1 AND command_id=$2", scope.RootID, input.CommandID))
	if err == nil {
		return replay(ctx, tx, prior, fingerprint)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Version{}, err
	}
	var number int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(max(version),0)+1 FROM fusion_work_reports WHERE root_id=$1`, scope.RootID).Scan(&number); err != nil {
		return Version{}, err
	}
	rawScope, _ := json.Marshal(scope)
	rawConnection, _ := json.Marshal(input.Connection)
	rawMaterials, _ := json.Marshal(input.Materials)
	v, err := scan(tx.QueryRow(ctx, `INSERT INTO fusion_work_reports(id,root_id,version,command_id,request_digest,requirement_revision,title,summary,body_key,body_digest,scope,connection,state,materials)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'generated',$13) RETURNING `+columns,
		uuid.NewString(), scope.RootID, number, input.CommandID, fingerprint, scope.RequirementRevision, input.Title, input.Summary, key, hash, rawScope, rawConnection, rawMaterials))
	if err != nil {
		return v, err
	}
	if err = setTitle(ctx, tx, scope.RootID, input.Title); err != nil {
		return v, err
	}
	return v, tx.Commit(ctx)
}

func replay(ctx context.Context, tx pgx.Tx, v Version, fingerprint string) (Version, error) {
	var prior string
	if err := tx.QueryRow(ctx, `SELECT request_digest FROM fusion_work_reports WHERE id=$1`, v.ID).Scan(&prior); err != nil {
		return v, err
	}
	if prior != fingerprint {
		return v, ErrConflict
	}
	return v, tx.Commit(ctx)
}

func lockWork(ctx context.Context, tx pgx.Tx, s Scope) error {
	var owner, workspace, kind, audience, state string
	var revision int64
	err := tx.QueryRow(ctx, `SELECT owner_user_id,workspace_id,audience_kind,audience_id,requirement_revision,state FROM collaboration_roots WHERE id=$1 FOR UPDATE`, s.RootID).Scan(&owner, &workspace, &kind, &audience, &revision, &state)
	if err != nil {
		return err
	}
	if owner != s.OwnerID || workspace != s.WorkspaceID || kind != "group" || audience != s.GroupID {
		return ErrForbidden
	}
	if revision != s.RequirementRevision || state == "cancelled" || state == "cancelling" || state == "expired" {
		return ErrConflict
	}
	return lockReportGroup(ctx, tx, s.GroupID)
}

func setTitle(ctx context.Context, tx pgx.Tx, root, title string) error {
	_, err := tx.Exec(ctx, `INSERT INTO fusion_work_presentations(root_id,title) VALUES($1,$2) ON CONFLICT(root_id) DO NOTHING`, root, title)
	return err
}

func (p Postgres) Get(ctx context.Context, id string) (Version, error) {
	v, err := scan(p.Pool.QueryRow(ctx, "SELECT "+columns+" FROM fusion_work_reports WHERE id=$1", id))
	if err == nil && v.DeliverySeq > 0 {
		err = p.Pool.QueryRow(ctx, `SELECT state FROM fusion_group_outbox WHERE topic_id=$1 AND seq=$2`, v.Scope.TopicID, v.DeliverySeq).Scan(&v.DeliveryState)
	}
	return v, err
}

// Advance 的条件更新同时围栏并发与崩溃；creating_unknown 不因超时自行变回 generated。
func (p Postgres) Advance(ctx context.Context, id, expected, next, document, url string, seq int64) (Version, error) {
	if !validTransition(expected, next, document, url, seq) {
		return Version{}, ErrInvalid
	}
	v, err := scan(p.Pool.QueryRow(ctx, `UPDATE fusion_work_reports SET state=$3,document_id=$4,document_url=$5,delivery_seq=$6,failure_code='' WHERE id=$1 AND state=$2 RETURNING `+columns, id, expected, next, document, url, seq))
	if errors.Is(err, pgx.ErrNoRows) {
		return Version{}, ErrConflict
	}
	return v, err
}

func (p Postgres) Failure(ctx context.Context, id, code string) (Version, error) {
	if !validFailureCode(code) {
		return Version{}, ErrInvalid
	}
	v, err := scan(p.Pool.QueryRow(ctx, `UPDATE fusion_work_reports SET failure_code=$2 WHERE id=$1 AND state IN ('generated','document_created') RETURNING `+columns, id, code))
	if errors.Is(err, pgx.ErrNoRows) {
		return p.Get(ctx, id)
	}
	return v, err
}

func validFailureCode(code string) bool {
	switch code {
	case "report.group_read_permission_unverified", "report.mcp_capabilities_unavailable", "report.connection_unavailable", "report.publish_pending", "report.document_payload_too_large", "report.message_payload_too_large":
		return true
	default:
		return false
	}
}

func validTransition(from, to, doc, url string, seq int64) bool {
	switch from + ":" + to {
	case "generated:queued":
		return doc == "" && url == "" && seq > 0
	case "generated:creating_unknown":
		return doc == "" && url == "" && seq == 0
	case "creating_unknown:document_created":
		return documentURL(url, doc) && seq == 0
	case "document_created:queued":
		return documentURL(url, doc) && seq > 0
	default:
		return false
	}
}

func (p Postgres) Title(ctx context.Context, root, title string) error {
	if title == "" || len(title) > 300 {
		return ErrInvalid
	}
	_, err := p.Pool.Exec(ctx, `INSERT INTO fusion_work_presentations(root_id,title) VALUES($1,$2) ON CONFLICT(root_id) DO NOTHING`, root, title)
	return err
}
