package storepg

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/jackc/pgx/v5"
)

// CommitBatch 在单事务内原子提交幂等检查、批量写入/删除、替代链、L2 沉淀回写与回执记录。
func (s *Store) CommitBatch(ctx context.Context, batch store.BatchCommit) (store.BatchResult, error) {
	if !batch.Scope.Valid() {
		return store.BatchResult{}, store.ErrInvalid
	}
	c, cancel := s.writeCtx(ctx)
	defer cancel()
	var result store.BatchResult
	err := s.runInTx(c, func(tx pgx.Tx) error {
		var err error
		result, err = s.commitBatchTx(c, tx, batch)
		return err
	})
	return result, err
}

func (s *Store) commitBatchTx(ctx context.Context, tx pgx.Tx, batch store.BatchCommit) (store.BatchResult, error) {
	if replayed, handled, err := s.checkOrReplayDeliveryTx(ctx, tx, batch); err != nil || handled {
		return replayed, err
	}
	docs, err := s.applyBatchMutationsTx(ctx, tx, batch)
	if err != nil {
		return store.BatchResult{}, err
	}
	if err := s.applyLinksTx(ctx, tx, batch); err != nil {
		return store.BatchResult{}, err
	}
	if err := s.finalizeBatchDeliveryTx(ctx, tx, batch); err != nil {
		return store.BatchResult{}, err
	}
	return store.BatchResult{Documents: docs}, nil
}

func (s *Store) checkOrReplayDeliveryTx(ctx context.Context, tx pgx.Tx, batch store.BatchCommit) (store.BatchResult, bool, error) {
	if batch.Delivery == nil {
		return store.BatchResult{}, false, nil
	}
	prior, err := s.getDeliveryTx(ctx, tx, batch.Delivery.DeliveryKey)
	if err != nil || prior == nil {
		return store.BatchResult{}, false, err
	}
	if prior.Fingerprint != batch.Delivery.Fingerprint {
		return store.BatchResult{}, true, store.ErrConflict
	}
	res, err := s.replayDeliveryTx(ctx, tx, batch.Scope, prior.DocIDs)
	return res, true, err
}

func (s *Store) applyBatchMutationsTx(ctx context.Context, tx pgx.Tx, batch store.BatchCommit) ([]store.Document, error) {
	docs := make([]store.Document, 0, len(batch.Upserts))
	for _, cmd := range batch.Upserts {
		saved, err := s.upsertTx(ctx, tx, cmd)
		if err != nil {
			return nil, err
		}
		docs = append(docs, saved)
	}
	for _, del := range batch.Deletes {
		if err := s.deleteTx(ctx, tx, del.Scope, del.ID, del.ExpectedRevision, del.Actor); err != nil {
			return nil, err
		}
	}
	return docs, nil
}

func (s *Store) finalizeBatchDeliveryTx(ctx context.Context, tx pgx.Tx, batch store.BatchCommit) error {
	if batch.Delivery == nil {
		return nil
	}
	receipt := *batch.Delivery
	if receipt.ScopeDigest == "" {
		receipt.ScopeDigest = scopeDigest(batch.Scope)
	}
	receipt.DocIDs = slices.Clone(receipt.DocIDs)
	return s.recordDeliveryTx(ctx, tx, receipt)
}

func (s *Store) replayDeliveryTx(ctx context.Context, tx pgx.Tx, scope store.Scope, ids []string) (store.BatchResult, error) {
	if len(ids) == 0 {
		return store.BatchResult{}, nil
	}
	q := queryArgs{}
	appendScopeClauses(&q, "d.", scope)
	q.add("d.id = ANY($%d::uuid[])", ids)
	q.addRaw("d.status <> 'deleted'")
	sql := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE %s`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"), q.whereSQL())
	rows, err := tx.Query(ctx, sql, q.args...)
	if err != nil {
		return store.BatchResult{}, err
	}
	defer rows.Close()
	docs := []store.Document{}
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return store.BatchResult{}, err
		}
		docs = append(docs, d)
	}
	return store.BatchResult{Documents: docs}, rows.Err()
}

func (s *Store) applyLinksTx(ctx context.Context, tx pgx.Tx, batch store.BatchCommit) error {
	now := s.clock()
	for _, link := range batch.Supersedes {
		if err := s.applySupersedeTx(ctx, tx, link, batch.Actor, batch.Reason, now); err != nil {
			return err
		}
	}
	for _, link := range batch.MarkCompacted {
		if err := s.applyCompactedTx(ctx, tx, link, batch.Actor, batch.Reason, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applySupersedeTx(ctx context.Context, tx pgx.Tx, link store.SupersedeLink, actor store.Actor, reason string, now time.Time) error {
	selSQL := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE d.id = $1::uuid AND d.status <> 'deleted'`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"))
	doc, err := scanDocument(tx.QueryRow(ctx, selSQL, link.OldDocID))
	if err != nil {
		return err
	}
	if doc.Revision != link.ExpectedRevision {
		return store.ErrConflict
	}
	oldBody := doc.BodyMarkdown
	doc.Status = store.StatusSuperseded
	doc.SupersededBy = link.NewDocID
	doc.Revision++
	doc.UpdatedAt = now
	updSQL := fmt.Sprintf(`UPDATE %s SET status = 'superseded', superseded_by = $2::uuid, revision = $3, updated_at = $4 WHERE id = $1::uuid`,
		s.tbl("fusion_memory_docs"))
	if _, err := tx.Exec(ctx, updSQL, doc.ID, link.NewDocID, clampInt64(doc.Revision), now); err != nil {
		return err
	}
	return s.insertVersionTx(ctx, tx, doc, "SUPERSEDE", oldBody, actor, reason)
}

func (s *Store) applyCompactedTx(ctx context.Context, tx pgx.Tx, link store.CompactedLink, actor store.Actor, reason string, now time.Time) error {
	selSQL := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE d.id = $1::uuid AND d.status <> 'deleted'`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"))
	doc, err := scanDocument(tx.QueryRow(ctx, selSQL, link.EpisodeDocID))
	if err != nil {
		return err
	}
	oldBody := doc.BodyMarkdown
	doc.Status = store.StatusCompacted
	doc.CompactedInto = link.TargetDocID
	doc.CompactedAt = &now
	doc.Revision++
	doc.UpdatedAt = now
	updSQL := fmt.Sprintf(`UPDATE %s SET status = 'compacted', compacted_into = $2::uuid, compacted_at = $3, revision = $4, updated_at = $5 WHERE id = $1::uuid`,
		s.tbl("fusion_memory_docs"))
	if _, err := tx.Exec(ctx, updSQL, doc.ID, nullableUUID(link.TargetDocID), now, clampInt64(doc.Revision), now); err != nil {
		return err
	}
	return s.insertVersionTx(ctx, tx, doc, "COMPACT", oldBody, actor, reason)
}
