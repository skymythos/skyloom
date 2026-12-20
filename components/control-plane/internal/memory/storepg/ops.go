package storepg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Upsert 执行带乐观锁校验的单文档写入，同步更新分词列与版本审计表。
func (s *Store) Upsert(ctx context.Context, cmd store.UpsertCommand) (store.Document, error) {
	c, cancel := s.writeCtx(ctx)
	defer cancel()
	var saved store.Document
	err := s.runInTx(c, func(tx pgx.Tx) error {
		doc, err := s.upsertTx(c, tx, cmd)
		if err != nil {
			return err
		}
		saved = doc
		return nil
	})
	return saved, err
}

func (s *Store) upsertTx(ctx context.Context, tx pgx.Tx, cmd store.UpsertCommand) (store.Document, error) {
	doc, err := prepareWriteDoc(cmd, s.clock())
	if err != nil {
		return store.Document{}, err
	}
	existing, found, err := s.loadForUpsertTx(ctx, tx, doc.Scope, doc.ID, cmd.ExpectedRevision)
	if err != nil {
		return store.Document{}, err
	}
	event := strings.TrimSpace(cmd.Event)
	oldBody := ""
	if found {
		oldBody = existing.BodyMarkdown
		doc.ID = existing.ID
		doc.CreatedAt = existing.CreatedAt
		doc.Revision = existing.Revision + 1
		if event == "" {
			event = "UPDATE"
		}
	} else {
		doc.Revision = 1
		if event == "" {
			event = "ADD"
		}
	}
	if err := s.execUpsertSQL(ctx, tx, doc, found); err != nil {
		return store.Document{}, mapPGError(err)
	}
	if err := s.insertVersionTx(ctx, tx, doc, event, oldBody, cmd.Actor, cmd.Reason); err != nil {
		return store.Document{}, err
	}
	if doc.Level == store.LevelCore {
		s.notifyCoreChange(ctx, tx, doc.Scope)
	}
	return doc, nil
}

func prepareWriteDoc(cmd store.UpsertCommand, now time.Time) (store.Document, error) {
	if !cmd.Scope.Valid() {
		return store.Document{}, store.ErrInvalid
	}
	doc := cmd.Document
	doc.Scope = cmd.Scope.Normalize()
	if strings.TrimSpace(doc.ID) == "" {
		doc.ID = uuid.NewString()
	}
	vpath, err := cleanVirtualPath(doc.Level, doc.VirtualPath)
	if err != nil {
		return store.Document{}, err
	}
	doc.VirtualPath = vpath
	if doc.Type == "" {
		doc.Type = store.TypeFact
	}
	if doc.Status == "" {
		doc.Status = store.StatusActive
	}
	if doc.TrustTier == "" {
		doc.TrustTier = store.TrustOwnerSession
	}
	if doc.Type == store.TypeMethod && len(doc.StructuredPayload) == 0 {
		doc.StructuredPayload = store.DeriveMethodPayload(doc.BodyMarkdown)
	}
	doc.HeadTokens = store.BuildTokens(strings.TrimSpace(doc.Title + " " + doc.Summary + " " + doc.VirtualPath))
	doc.BodyTokens = store.BuildTokens(doc.BodyMarkdown)
	if doc.CreatedAt.IsZero() {
		doc.CreatedAt = now
	}
	doc.UpdatedAt = now
	return doc, nil
}

func (s *Store) loadForUpsertTx(ctx context.Context, tx pgx.Tx, scope store.Scope, id string, expected uint64) (store.Document, bool, error) {
	sql := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE d.id = $1::uuid`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"))
	existing, err := scanDocument(tx.QueryRow(ctx, sql, id))
	if errors.Is(err, store.ErrNotFound) {
		if expected > 0 {
			return store.Document{}, false, store.ErrConflict
		}
		return store.Document{}, false, nil
	}
	if err != nil {
		return store.Document{}, false, err
	}
	if existing.Scope.Normalize() != scope.Normalize() {
		return store.Document{}, false, store.ErrForbidden
	}
	if expected > 0 && existing.Revision != expected {
		return store.Document{}, false, store.ErrConflict
	}
	return existing, true, nil
}

func (s *Store) execUpsertSQL(ctx context.Context, tx pgx.Tx, doc store.Document, exists bool) error {
	structuredRaw, err := encodeJSONBytes(doc.StructuredPayload, "{}")
	if err != nil {
		return err
	}
	metaRaw, err := encodeJSONBytes(doc.Metadata, "{}")
	if err != nil {
		return err
	}
	sourceRaw, err := encodeJSONBytes(doc.SourceRef, "{}")
	if err != nil {
		return err
	}
	if exists {
		return s.updateDocTx(ctx, tx, doc, structuredRaw, metaRaw, sourceRaw)
	}
	return s.insertDocTx(ctx, tx, doc, structuredRaw, metaRaw, sourceRaw)
}

func (s *Store) insertDocTx(ctx context.Context, tx pgx.Tx, doc store.Document, structuredRaw, metaRaw, sourceRaw []byte) error {
	sql := fmt.Sprintf(`
		INSERT INTO %s (
			id, owner, agent, workspace, project, audience_kind, audience_id, kind,
			level, virtual_path, title, summary, type, status, review_state, trust_tier,
			enabled, pinned, stale_suspected, body_markdown, structured_payload,
			head_tokens, body_tokens, metadata, source_ref, target_doc_id, superseded_by,
			compacted_into, compacted_at, last_recalled_at, revision, expires_at, created_at, updated_at
		) VALUES (
			$1::uuid, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12, $13, $14, $15, $16,
			$17, $18, $19, $20, $21::jsonb,
			$22, $23, $24::jsonb, $25::jsonb, $26::uuid, $27::uuid,
			$28::uuid, $29, $30, $31, $32, $33, $34
		)`, s.tbl("fusion_memory_docs"))
	_, err := tx.Exec(ctx, sql,
		doc.ID, doc.Scope.Owner, doc.Scope.Agent, doc.Scope.Workspace, doc.Scope.Project, doc.Scope.AudienceKind, doc.Scope.AudienceID, doc.Scope.Kind,
		int16(doc.Level), doc.VirtualPath, doc.Title, doc.Summary, string(doc.Type), string(doc.Status), string(doc.ReviewState), string(doc.TrustTier),
		doc.Enabled, doc.Pinned, doc.StaleSuspected, doc.BodyMarkdown, structuredRaw,
		doc.HeadTokens, doc.BodyTokens, metaRaw, sourceRaw, nullableUUID(doc.TargetDocID), nullableUUID(doc.SupersededBy),
		nullableUUID(doc.CompactedInto), doc.CompactedAt, doc.LastRecalledAt, clampInt64(doc.Revision), doc.ExpiresAt, doc.CreatedAt, doc.UpdatedAt,
	)
	return err
}

func (s *Store) updateDocTx(ctx context.Context, tx pgx.Tx, doc store.Document, structuredRaw, metaRaw, sourceRaw []byte) error {
	sql := fmt.Sprintf(`
		UPDATE %s SET
			level = $2, virtual_path = $3, title = $4, summary = $5, type = $6, status = $7,
			review_state = $8, trust_tier = $9, enabled = $10, pinned = $11, stale_suspected = $12,
			body_markdown = $13, structured_payload = $14::jsonb, head_tokens = $15, body_tokens = $16,
			metadata = $17::jsonb, source_ref = $18::jsonb, target_doc_id = $19::uuid,
			superseded_by = $20::uuid, compacted_into = $21::uuid, compacted_at = $22,
			revision = $23, expires_at = $24, updated_at = $25
		WHERE id = $1::uuid`, s.tbl("fusion_memory_docs"))
	_, err := tx.Exec(ctx, sql,
		doc.ID, int16(doc.Level), doc.VirtualPath, doc.Title, doc.Summary, string(doc.Type), string(doc.Status),
		string(doc.ReviewState), string(doc.TrustTier), doc.Enabled, doc.Pinned, doc.StaleSuspected,
		doc.BodyMarkdown, structuredRaw, doc.HeadTokens, doc.BodyTokens,
		metaRaw, sourceRaw, nullableUUID(doc.TargetDocID), nullableUUID(doc.SupersededBy),
		nullableUUID(doc.CompactedInto), doc.CompactedAt, clampInt64(doc.Revision), doc.ExpiresAt, doc.UpdatedAt,
	)
	return err
}

func (s *Store) insertVersionTx(ctx context.Context, tx pgx.Tx, doc store.Document, event, oldBody string, actor store.Actor, reason string) error {
	snap, err := encodeJSONBytes(map[string]any{
		"title": doc.Title, "summary": doc.Summary, "status": doc.Status,
		"reviewState": doc.ReviewState, "virtualPath": doc.VirtualPath,
	}, "{}")
	if err != nil {
		return err
	}
	sql := fmt.Sprintf(`
		INSERT INTO %s (id, doc_id, revision, event, old_markdown, new_markdown, snapshot, actor_id, actor_role, reason, created_at)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, $11)`, s.tbl("fusion_memory_versions"))
	_, err = tx.Exec(ctx, sql,
		uuid.NewString(), doc.ID, clampInt64(doc.Revision), event, oldBody, doc.BodyMarkdown,
		snap, actor.ID, actor.Role, reason, doc.UpdatedAt,
	)
	return err
}

func (s *Store) notifyCoreChange(ctx context.Context, tx pgx.Tx, scope store.Scope) {
	if s.notifyChannel == "" {
		return
	}
	_, _ = tx.Exec(ctx, "SELECT pg_notify($1, $2)", s.notifyChannel, scopeDigest(scope))
}

// Delete 执行带乐观锁校验的逻辑删除并记录版本审计。
func (s *Store) Delete(ctx context.Context, scope store.Scope, id string, expectedRevision uint64, actor store.Actor) error {
	c, cancel := s.writeCtx(ctx)
	defer cancel()
	return s.runInTx(c, func(tx pgx.Tx) error {
		return s.deleteTx(c, tx, scope, id, expectedRevision, actor)
	})
}

func (s *Store) deleteTx(ctx context.Context, tx pgx.Tx, scope store.Scope, id string, expectedRevision uint64, actor store.Actor) error {
	if !scope.Valid() || strings.TrimSpace(id) == "" {
		return store.ErrInvalid
	}
	sql := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE d.id = $1::uuid AND d.status <> 'deleted'`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"))
	doc, err := scanDocument(tx.QueryRow(ctx, sql, id))
	if err != nil {
		return err
	}
	if doc.Scope.Normalize() != scope.Normalize() {
		return store.ErrForbidden
	}
	if doc.Revision != expectedRevision {
		return store.ErrConflict
	}
	oldBody := doc.BodyMarkdown
	doc.Status = store.StatusDeleted
	doc.Revision++
	doc.UpdatedAt = s.clock()
	updSQL := fmt.Sprintf(`UPDATE %s SET status = 'deleted', revision = $2, updated_at = $3 WHERE id = $1::uuid`, s.tbl("fusion_memory_docs"))
	if _, err := tx.Exec(ctx, updSQL, doc.ID, clampInt64(doc.Revision), doc.UpdatedAt); err != nil {
		return err
	}
	if doc.Level == store.LevelCore {
		s.notifyCoreChange(ctx, tx, doc.Scope)
	}
	return s.insertVersionTx(ctx, tx, doc, "DELETE", oldBody, actor, "deleted")
}

// PurgeScope 物理清理作用域内的文档、版本与受影响交付记录。
func (s *Store) PurgeScope(ctx context.Context, scope store.Scope, _ store.Actor) error {
	if !scope.Valid() {
		return store.ErrInvalid
	}
	c, cancel := s.writeCtx(ctx)
	defer cancel()
	return s.runInTx(c, func(tx pgx.Tx) error {
		q := queryArgs{}
		appendScopeClauses(&q, "", scope)
		delVerSQL := fmt.Sprintf(`DELETE FROM %s WHERE doc_id IN (SELECT id FROM %s WHERE %s)`,
			s.tbl("fusion_memory_versions"), s.tbl("fusion_memory_docs"), q.whereSQL())
		if _, err := tx.Exec(c, delVerSQL, q.args...); err != nil {
			return err
		}
		delDocSQL := fmt.Sprintf(`DELETE FROM %s WHERE %s`, s.tbl("fusion_memory_docs"), q.whereSQL())
		if _, err := tx.Exec(c, delDocSQL, q.args...); err != nil {
			return err
		}
		delDelivSQL := fmt.Sprintf(`DELETE FROM %s WHERE scope_digest = $1`, s.tbl("fusion_memory_deliveries"))
		_, err := tx.Exec(c, delDelivSQL, scopeDigest(scope))
		return err
	})
}

// GetDelivery 按交付键查询幂等回执，不存在返回 nil, nil。
func (s *Store) GetDelivery(ctx context.Context, key string) (*store.DeliveryReceipt, error) {
	if strings.TrimSpace(key) == "" {
		return nil, store.ErrInvalid
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	return s.getDeliveryTx(c, s.runner(), key)
}

func (s *Store) getDeliveryTx(ctx context.Context, exec queryExecer, key string) (*store.DeliveryReceipt, error) {
	sql := fmt.Sprintf(`SELECT delivery_key, scope_digest, fingerprint, profile, doc_ids, revision, created_at, updated_at
		FROM %s WHERE delivery_key = $1`, s.tbl("fusion_memory_deliveries"))
	var rec store.DeliveryReceipt
	var rawIDs []byte
	var rev int64
	err := exec.QueryRow(ctx, sql, key).Scan(
		&rec.DeliveryKey, &rec.ScopeDigest, &rec.Fingerprint, &rec.Profile, &rawIDs, &rev, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.Revision = uint64(max(0, rev))
	_ = json.Unmarshal(rawIDs, &rec.DocIDs)
	return &rec, nil
}

// RecordDelivery 写入或幂等更新交付回执。
func (s *Store) RecordDelivery(ctx context.Context, receipt store.DeliveryReceipt) error {
	if strings.TrimSpace(receipt.DeliveryKey) == "" {
		return store.ErrInvalid
	}
	c, cancel := s.writeCtx(ctx)
	defer cancel()
	return s.runInTx(c, func(tx pgx.Tx) error {
		return s.recordDeliveryTx(c, tx, receipt)
	})
}

func (s *Store) recordDeliveryTx(ctx context.Context, tx pgx.Tx, receipt store.DeliveryReceipt) error {
	now := s.clock()
	if receipt.CreatedAt.IsZero() {
		receipt.CreatedAt = now
	}
	receipt.UpdatedAt = now
	if receipt.Revision == 0 {
		receipt.Revision = 1
	}
	rawIDs, err := encodeJSONBytes(receipt.DocIDs, "[]")
	if err != nil {
		return err
	}
	sql := fmt.Sprintf(`
		INSERT INTO %s (delivery_key, scope_digest, fingerprint, profile, doc_ids, revision, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8)
		ON CONFLICT (delivery_key) DO UPDATE SET
			scope_digest = EXCLUDED.scope_digest, fingerprint = EXCLUDED.fingerprint,
			profile = EXCLUDED.profile, doc_ids = EXCLUDED.doc_ids,
			revision = %s.revision + 1, updated_at = EXCLUDED.updated_at`,
		s.tbl("fusion_memory_deliveries"), s.tbl("fusion_memory_deliveries"))
	_, err = tx.Exec(ctx, sql,
		receipt.DeliveryKey, receipt.ScopeDigest, receipt.Fingerprint, receipt.Profile,
		rawIDs, clampInt64(receipt.Revision), receipt.CreatedAt, receipt.UpdatedAt,
	)
	return err
}

// SaveRecentMessages 追加对话滑窗近期消息并裁掉超出 maxKeep 的早期记录。
func (s *Store) SaveRecentMessages(ctx context.Context, sessionScope string, msgs []store.RecentMessage, maxKeep int) error {
	if strings.TrimSpace(sessionScope) == "" {
		return store.ErrInvalid
	}
	c, cancel := s.writeCtx(ctx)
	defer cancel()
	return s.runInTx(c, func(tx pgx.Tx) error {
		insSQL := fmt.Sprintf(`INSERT INTO %s (session_scope, role, content, created_at) VALUES ($1, $2, $3, $4)`,
			s.tbl("fusion_memory_recent_messages"))
		for _, m := range msgs {
			ts := m.CreatedAt
			if ts.IsZero() {
				ts = s.clock()
			}
			if _, err := tx.Exec(c, insSQL, sessionScope, m.Role, m.Content, ts); err != nil {
				return err
			}
		}
		if maxKeep > 0 {
			trimSQL := fmt.Sprintf(`
				DELETE FROM %s WHERE session_scope = $1 AND seq NOT IN (
					SELECT seq FROM %s WHERE session_scope = $1 ORDER BY seq DESC LIMIT $2
				)`, s.tbl("fusion_memory_recent_messages"), s.tbl("fusion_memory_recent_messages"))
			if _, err := tx.Exec(c, trimSQL, sessionScope, maxKeep); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListRecentMessages 按时间正序返回会话滑窗内的近期消息。
func (s *Store) ListRecentMessages(ctx context.Context, sessionScope string, limit int) ([]store.RecentMessage, error) {
	if strings.TrimSpace(sessionScope) == "" {
		return nil, store.ErrInvalid
	}
	if limit <= 0 {
		limit = 20
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	sql := fmt.Sprintf(`SELECT role, content, created_at FROM (
		SELECT seq, role, content, created_at FROM %s WHERE session_scope = $1 ORDER BY seq DESC LIMIT $2
	) sub ORDER BY seq ASC`, s.tbl("fusion_memory_recent_messages"))
	rows, err := s.runner().Query(c, sql, sessionScope, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.RecentMessage{}
	for rows.Next() {
		var m store.RecentMessage
		if err := rows.Scan(&m.Role, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
