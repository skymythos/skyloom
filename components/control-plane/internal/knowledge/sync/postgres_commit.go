package documentsync

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (r *PostgresRepository) commitRoot(ctx context.Context, request CommitRequest) (SourceRoot, error) {
	if err := validateCommit(request); err != nil {
		return SourceRoot{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SourceRoot{}, err
	}
	defer rollbackSyncTransaction(ctx, tx)
	if err = lockCommitRoot(ctx, tx, request); err != nil {
		return SourceRoot{}, err
	}
	if err = advanceCommittedRoot(ctx, tx, request); err != nil {
		return SourceRoot{}, err
	}
	if err = writeSourceDocuments(ctx, tx, request.Documents); err != nil {
		return SourceRoot{}, err
	}
	if err = writeSourceMemberships(ctx, tx, request.Memberships); err != nil {
		return SourceRoot{}, err
	}
	if err = writeSyncRun(ctx, tx, request.Run); err != nil {
		return SourceRoot{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SourceRoot{}, fmt.Errorf("commit document sync: %w", err)
	}
	request.Root.Revision = request.Expected + 1
	return cloneRoot(request.Root), nil
}

func rollbackSyncTransaction(ctx context.Context, tx pgx.Tx) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeCleanupTimeout)
	defer cancel()
	_ = tx.Rollback(cleanup)
}

func lockCommitRoot(ctx context.Context, tx pgx.Tx, request CommitRequest) error {
	var revision uint64
	var owner, token *string
	var live bool
	err := tx.QueryRow(ctx, `SELECT revision,lease_owner,lease_token,COALESCE(lease_expires_at > now(),false) FROM document_sync_roots WHERE id=$1 FOR UPDATE`, request.Root.ID).Scan(&revision, &owner, &token, &live)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if revision != request.Expected {
		return ErrRevision
	}
	if !live || owner == nil || token == nil || *owner != request.Lease.Owner || *token != request.Lease.Token {
		return ErrLeaseLost
	}
	return nil
}

func advanceCommittedRoot(ctx context.Context, tx pgx.Tx, request CommitRequest) error {
	root := request.Root
	tag, err := tx.Exec(ctx, `UPDATE document_sync_roots SET connection_id=$2,provider=$3,workspace_id=$4,project_id=$5,external_root_id=$6,poll_interval_ns=$7,paused=$8,status=$9,cursor=$10,checkpoint=$11,scan_run_id=$12,revision=revision+1,last_sync_at=$13,last_success_at=$14,last_error=$15,task_config=$17,updated_at=now() WHERE id=$1 AND revision=$16`, root.ID, root.ConnectionID, root.Provider, root.WorkspaceID, root.ProjectID, root.ExternalRootID, int64(root.PollInterval), root.Paused, root.Status, root.Cursor, root.Checkpoint, root.ScanRunID, root.LastSyncAt, root.LastSuccessAt, root.LastError, request.Expected, root.Task)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRevision
	}
	return nil
}

func writeSourceDocuments(ctx context.Context, tx pgx.Tx, documents []SourceDocument) error {
	if len(documents) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, value := range documents {
		batch.Queue(`INSERT INTO document_sync_documents(id,connection_id,project_id,provider,external_document_id,name,canonical_url,external_revision,content_sha256,target_document_id,target_revision,state,updated_at,target_scope,content_type) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) ON CONFLICT(id) DO UPDATE SET name=excluded.name,canonical_url=excluded.canonical_url,external_revision=excluded.external_revision,content_sha256=excluded.content_sha256,content_type=excluded.content_type,target_document_id=excluded.target_document_id,target_revision=excluded.target_revision,state=excluded.state,updated_at=excluded.updated_at WHERE document_sync_documents.connection_id=excluded.connection_id AND document_sync_documents.provider=excluded.provider AND document_sync_documents.target_scope=excluded.target_scope AND document_sync_documents.external_document_id=excluded.external_document_id`, value.ID, value.ConnectionID, value.ProjectID, value.Provider, value.ExternalDocumentID, value.Name, value.CanonicalURL, value.ExternalRevision, value.ContentSHA256, value.TargetDocumentID, value.TargetRevision, value.State, value.UpdatedAt, value.targetScope(), value.ContentType)
	}
	return execSyncBatch(ctx, tx, batch, len(documents), "upsert source document", true)
}

func writeSourceMemberships(ctx context.Context, tx pgx.Tx, memberships []SourceMembership) error {
	if len(memberships) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, value := range memberships {
		batch.Queue(`INSERT INTO document_sync_memberships(root_id,document_id,path,parent_external_id,state,missing_full_scans,last_seen_run_id,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(root_id,document_id) DO UPDATE SET path=excluded.path,parent_external_id=excluded.parent_external_id,state=excluded.state,missing_full_scans=excluded.missing_full_scans,last_seen_run_id=excluded.last_seen_run_id,updated_at=excluded.updated_at`, value.RootID, value.DocumentID, value.Path, value.ParentExternalID, value.State, value.MissingFullScans, value.LastSeenRunID, value.UpdatedAt)
	}
	return execSyncBatch(ctx, tx, batch, len(memberships), "upsert source membership", false)
}

func writeSyncRun(ctx context.Context, tx pgx.Tx, run SyncRun) error {
	var finished any
	if !run.FinishedAt.IsZero() {
		finished = run.FinishedAt
	}
	tag, err := tx.Exec(ctx, `INSERT INTO document_sync_runs(id,root_id,status,cursor_before,cursor_after,checkpoint_before,checkpoint_after,full_scan,failure,started_at,finished_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(id) DO UPDATE SET status=excluded.status,cursor_after=excluded.cursor_after,checkpoint_after=excluded.checkpoint_after,full_scan=excluded.full_scan,failure=excluded.failure,finished_at=excluded.finished_at WHERE document_sync_runs.root_id=excluded.root_id`, run.ID, run.RootID, run.Status, run.CursorBefore, run.CursorAfter, run.CheckpointBefore, run.CheckpointAfter, run.FullScan, run.Failure, run.StartedAt, finished)
	if err != nil {
		return sourceCommitError("upsert synchronization run", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalid
	}
	if _, err = tx.Exec(ctx, `DELETE FROM document_sync_run_items WHERE run_id=$1`, run.ID); err != nil {
		return err
	}
	return writeSyncItems(ctx, tx, run)
}

func writeSyncItems(ctx context.Context, tx pgx.Tx, run SyncRun) error {
	if len(run.Items) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for ordinal, item := range run.Items {
		batch.Queue(`INSERT INTO document_sync_run_items(run_id,ordinal,external_document_id,document_id,path,previous_path,status,reason,error) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, run.ID, ordinal, item.ExternalDocumentID, item.DocumentID, item.Path, item.PreviousPath, item.Status, item.Reason, item.Error)
	}
	return execSyncBatch(ctx, tx, batch, len(run.Items), "", false)
}

func execSyncBatch(ctx context.Context, tx pgx.Tx, batch *pgx.Batch, count int, operation string, requireSingleRow bool) error {
	results := tx.SendBatch(ctx, batch)
	for range count {
		tag, err := results.Exec()
		if err != nil {
			_ = results.Close()
			if operation == "" {
				return err
			}
			return sourceCommitError(operation, err)
		}
		if err := checkBatchTag(tag, requireSingleRow); err != nil {
			_ = results.Close()
			return err
		}
	}
	return results.Close()
}

func checkBatchTag(tag pgconn.CommandTag, requireSingleRow bool) error {
	if requireSingleRow && tag.RowsAffected() != 1 {
		return ErrInvalid
	}
	return nil
}

func sourceCommitError(operation string, err error) error {
	if constraintViolation(err) {
		return ErrInvalid
	}
	return fmt.Errorf("%s: %w", operation, err)
}
