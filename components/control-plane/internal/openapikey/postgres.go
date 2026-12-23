package openapikey

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const keyColumns = `id, workspace_id, name, description, display_prefix, hash_scheme, revision, created_by, created_at, expires_at, last_used_at, revoked_at, revoked_by, legacy_source, legacy_constraints`

// PostgresStore 提供基于 PostgreSQL 的 OpenAPI Key 事务安全存储实现。
type PostgresStore struct {
	Pool *pgxpool.Pool
}

func (p PostgresStore) Create(ctx context.Context, input CreateRecordInput) (Key, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Key{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, input.Key.WorkspaceID); err != nil {
		return Key{}, err
	}
	var active int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM platform_openapi_keys WHERE workspace_id=$1 AND revoked_at IS NULL`, input.Key.WorkspaceID).Scan(&active); err != nil {
		return Key{}, err
	}
	if active >= MaxActiveKeysPerWorkspace {
		return Key{}, ErrLimitReached
	}
	constraintsRaw, err := marshalConstraints(input.Key.LegacyConstraints)
	if err != nil {
		return Key{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO platform_openapi_keys (
			id, workspace_id, name, description, display_prefix, hash_scheme,
			secret_hash, revision, created_by, created_at, expires_at,
			last_used_at, revoked_at, revoked_by, legacy_source, legacy_constraints
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		input.Key.ID, input.Key.WorkspaceID, input.Key.Name, input.Key.Description, input.Key.DisplayPrefix,
		string(input.Key.HashScheme), input.SecretHash, input.Key.Revision, input.Key.CreatedBy,
		input.Key.CreatedAt, input.Key.ExpiresAt, input.Key.LastUsedAt, input.Key.RevokedAt,
		input.Key.RevokedBy, input.Key.LegacySource, constraintsRaw,
	)
	if err != nil {
		return Key{}, err
	}
	if err = insertGrantsTx(ctx, tx, input.Key.ID, input.Key.Grants); err != nil {
		return Key{}, err
	}
	if err = insertEventTx(ctx, tx, input.Event, input.Key.Revision); err != nil {
		return Key{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Key{}, err
	}
	return p.Get(ctx, input.Key.WorkspaceID, input.Key.ID)
}

func (p PostgresStore) Get(ctx context.Context, workspaceID, keyID string) (Key, error) {
	key, _, err := scanKeyRow(p.Pool.QueryRow(ctx, `SELECT `+keyColumns+`, secret_hash FROM platform_openapi_keys WHERE workspace_id=$1 AND id=$2`, workspaceID, keyID))
	if err != nil {
		return Key{}, err
	}
	grants, err := p.loadGrantsMap(ctx, []string{key.ID})
	if err != nil {
		return Key{}, err
	}
	key.Grants = grants[key.ID]
	return key, nil
}

func (p PostgresStore) ListWorkspace(ctx context.Context, workspaceID string) ([]Key, error) {
	rows, err := p.Pool.Query(ctx, `SELECT `+keyColumns+` FROM platform_openapi_keys WHERE workspace_id=$1 ORDER BY created_at DESC, id DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make([]Key, 0)
	ids := make([]string, 0)
	for rows.Next() {
		key, err := scanKeyWithoutHash(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
		ids = append(ids, key.ID)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	grantsMap, err := p.loadGrantsMap(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range keys {
		keys[i].Grants = grantsMap[keys[i].ID]
	}
	return keys, nil
}

func (p PostgresStore) ListEvents(ctx context.Context, workspaceID, keyID string, limit int) ([]Event, error) {
	if _, err := p.Get(ctx, workspaceID, keyID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := p.Pool.Query(ctx, `
		SELECT id, key_id, workspace_id, revision, action, actor_id, summary, created_at
		FROM platform_openapi_key_events
		WHERE workspace_id=$1 AND key_id=$2
		ORDER BY created_at DESC, id DESC
		LIMIT $3`, workspaceID, keyID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]Event, 0)
	for rows.Next() {
		var ev Event
		var action string
		if err = rows.Scan(&ev.ID, &ev.KeyID, &ev.WorkspaceID, &ev.Revision, &action, &ev.ActorID, &ev.Summary, &ev.CreatedAt); err != nil {
			return nil, err
		}
		ev.Action = Action(action)
		events = append(events, ev)
	}
	return events, rows.Err()
}

func (p PostgresStore) GetForAuthByID(ctx context.Context, keyID string) (StoredRecord, error) {
	return p.getForAuth(ctx, `SELECT `+keyColumns+`, secret_hash FROM platform_openapi_keys WHERE id=$1`, keyID)
}

func (p PostgresStore) GetForAuthByHash(ctx context.Context, secretHash []byte) (StoredRecord, error) {
	return p.getForAuth(ctx, `SELECT `+keyColumns+`, secret_hash FROM platform_openapi_keys WHERE secret_hash=$1`, secretHash)
}

func (p PostgresStore) getForAuth(ctx context.Context, query string, arg any) (StoredRecord, error) {
	key, hash, err := scanKeyRow(p.Pool.QueryRow(ctx, query, arg))
	if err != nil {
		return StoredRecord{}, err
	}
	grants, err := p.loadGrantsMap(ctx, []string{key.ID})
	if err != nil {
		return StoredRecord{}, err
	}
	key.Grants = grants[key.ID]
	return StoredRecord{Key: key, SecretHash: hash}, nil
}

func (p PostgresStore) Update(ctx context.Context, input UpdateRecordInput) (Key, error) {
	return p.mutateCAS(ctx, input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE platform_openapi_keys
			SET name=$1, description=$2, revision=revision+1
			WHERE workspace_id=$3 AND id=$4 AND revision=$5 AND revoked_at IS NULL`,
			input.Name, input.Description, input.WorkspaceID, input.KeyID, input.ExpectedRevision,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		if _, err = tx.Exec(ctx, `DELETE FROM platform_openapi_key_grants WHERE key_id=$1`, input.KeyID); err != nil {
			return err
		}
		return insertGrantsTx(ctx, tx, input.KeyID, input.Grants)
	})
}

func (p PostgresStore) Renew(ctx context.Context, input RenewRecordInput) (Key, error) {
	return p.mutateCAS(ctx, input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE platform_openapi_keys
			SET expires_at=$1, revision=revision+1
			WHERE workspace_id=$2 AND id=$3 AND revision=$4 AND revoked_at IS NULL`,
			input.ExpiresAt, input.WorkspaceID, input.KeyID, input.ExpectedRevision,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		return nil
	})
}

func (p PostgresStore) Rotate(ctx context.Context, input RotateRecordInput) (Key, error) {
	return p.mutateCAS(ctx, input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE platform_openapi_keys
			SET display_prefix=$1, hash_scheme=$2, secret_hash=$3, expires_at=COALESCE($4, expires_at), revision=revision+1
			WHERE workspace_id=$5 AND id=$6 AND revision=$7 AND revoked_at IS NULL`,
			input.DisplayPrefix, string(input.HashScheme), input.SecretHash, input.ExpiresAt,
			input.WorkspaceID, input.KeyID, input.ExpectedRevision,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		return nil
	})
}

func (p PostgresStore) Revoke(ctx context.Context, input RevokeRecordInput) (Key, error) {
	return p.mutateCAS(ctx, input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE platform_openapi_keys
			SET revoked_at=$1, revoked_by=$2, revision=revision+1
			WHERE workspace_id=$3 AND id=$4 AND revision=$5 AND revoked_at IS NULL`,
			input.RevokedAt, input.RevokedBy, input.WorkspaceID, input.KeyID, input.ExpectedRevision,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		return nil
	})
}

func (p PostgresStore) RebindOwner(ctx context.Context, input RebindOwnerRecordInput) (Key, error) {
	return p.mutateCAS(ctx, input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE platform_openapi_keys
			SET created_by=$1, revision=revision+1
			WHERE workspace_id=$2 AND id=$3 AND revision=$4 AND revoked_at IS NULL`,
			input.NewOwnerID, input.WorkspaceID, input.KeyID, input.ExpectedRevision,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		return nil
	})
}

func (p PostgresStore) TouchLastUsed(ctx context.Context, keyID string, at time.Time, threshold time.Time) error {
	_, err := p.Pool.Exec(ctx, `
		UPDATE platform_openapi_keys
		SET last_used_at=$2
		WHERE id=$1 AND (last_used_at IS NULL OR last_used_at <= $3)`, keyID, at, threshold)
	return err
}

func (p PostgresStore) mutateCAS(ctx context.Context, workspaceID, keyID string, expectedRev int64, event Event, fn func(pgx.Tx) error) (Key, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Key{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var currentRev int64
	var revokedAt *time.Time
	err = tx.QueryRow(ctx, `SELECT revision, revoked_at FROM platform_openapi_keys WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, workspaceID, keyID).Scan(&currentRev, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	if err != nil {
		return Key{}, err
	}
	if revokedAt != nil {
		return Key{}, ErrRevokedImmutable
	}
	if currentRev != expectedRev {
		return Key{}, ErrConflict
	}
	if err = fn(tx); err != nil {
		return Key{}, err
	}
	if err = insertEventTx(ctx, tx, event, currentRev+1); err != nil {
		return Key{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Key{}, err
	}
	return p.Get(ctx, workspaceID, keyID)
}

func (p PostgresStore) loadGrantsMap(ctx context.Context, keyIDs []string) (map[string][]Grant, error) {
	out := make(map[string][]Grant, len(keyIDs))
	if len(keyIDs) == 0 {
		return out, nil
	}
	rows, err := p.Pool.Query(ctx, `SELECT key_id, scope, resource_type, resource_ids FROM platform_openapi_key_grants WHERE key_id = ANY($1) ORDER BY scope`, keyIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var keyID, scopeStr, rtStr string
		var resIDs []string
		if err = rows.Scan(&keyID, &scopeStr, &rtStr, &resIDs); err != nil {
			return nil, err
		}
		out[keyID] = append(out[keyID], Grant{
			Scope:        Scope(scopeStr),
			ResourceType: ResourceType(rtStr),
			ResourceIDs:  resIDs,
		})
	}
	return out, rows.Err()
}

func insertGrantsTx(ctx context.Context, tx pgx.Tx, keyID string, grants []Grant) error {
	if len(grants) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, g := range grants {
		ids := g.ResourceIDs
		if ids == nil {
			ids = []string{}
		}
		batch.Queue(`INSERT INTO platform_openapi_key_grants (key_id, scope, resource_type, resource_ids) VALUES ($1,$2,$3,$4)`, keyID, string(g.Scope), string(g.ResourceType), ids)
	}
	results := tx.SendBatch(ctx, batch)
	for range grants {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return err
		}
	}
	return results.Close()
}

func insertEventTx(ctx context.Context, tx pgx.Tx, ev Event, newRevision int64) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO platform_openapi_key_events (key_id, workspace_id, revision, action, actor_id, summary, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		ev.KeyID, ev.WorkspaceID, newRevision, string(ev.Action), ev.ActorID, ev.Summary, ev.CreatedAt,
	)
	return err
}

func scanKeyRow(row pgx.Row) (Key, []byte, error) {
	var key Key
	var scheme string
	var constraintsRaw, hash []byte
	err := row.Scan(
		&key.ID, &key.WorkspaceID, &key.Name, &key.Description, &key.DisplayPrefix,
		&scheme, &key.Revision, &key.CreatedBy, &key.CreatedAt, &key.ExpiresAt,
		&key.LastUsedAt, &key.RevokedAt, &key.RevokedBy, &key.LegacySource, &constraintsRaw, &hash,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, nil, ErrNotFound
	}
	if err != nil {
		return Key{}, nil, err
	}
	key.HashScheme = HashScheme(scheme)
	key.LegacyConstraints = unmarshalConstraints(constraintsRaw)
	return key, hash, nil
}

func scanKeyWithoutHash(row pgx.Row) (Key, error) {
	var key Key
	var scheme string
	var constraintsRaw []byte
	err := row.Scan(
		&key.ID, &key.WorkspaceID, &key.Name, &key.Description, &key.DisplayPrefix,
		&scheme, &key.Revision, &key.CreatedBy, &key.CreatedAt, &key.ExpiresAt,
		&key.LastUsedAt, &key.RevokedAt, &key.RevokedBy, &key.LegacySource, &constraintsRaw,
	)
	if err != nil {
		return Key{}, err
	}
	key.HashScheme = HashScheme(scheme)
	key.LegacyConstraints = unmarshalConstraints(constraintsRaw)
	return key, nil
}

func marshalConstraints(c *LegacyConstraints) ([]byte, error) {
	if c == nil || c.TargetHash == "" {
		return nil, nil
	}
	return json.Marshal(c)
}

func unmarshalConstraints(raw []byte) *LegacyConstraints {
	if len(raw) == 0 {
		return nil
	}
	var out LegacyConstraints
	if err := json.Unmarshal(raw, &out); err != nil || out.TargetHash == "" {
		return nil
	}
	return &out
}
