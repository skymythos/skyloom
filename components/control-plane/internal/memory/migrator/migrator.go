package migrator

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/storepg"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// DefaultSourceSchema 定义旧版 Mem0 数据的默认源 Schema。
	DefaultSourceSchema = "fusion_memory"
	defaultBatchSize    = 500
)

// Options 配置策略 B 原地只读扫描与批量写入参数。
type Options struct {
	SourceSchema string
	TargetSchema string
	BatchSize    int
	DryRun       bool
	SkipVacuum   bool
	Now          func() time.Time
}

// Report 记录本次迁移扫描、跳过与落盘统计结果。
type Report struct {
	ScannedDocs       int
	MigratedDocs      int
	SkippedCompact    int
	LinkedSupersedes  int
	MigratedVersions  int
	MigratedMessages  int
	Vacuumed          bool
	MissingSourceNote string
}

// Run 执行只读源库扫描、零向量映射写入、版本历史搬迁与 VACUUM ANALYZE。
func Run(ctx context.Context, pool *pgxpool.Pool, opts Options) (Report, error) {
	if pool == nil {
		return Report{}, fmt.Errorf("migrator database pool is required")
	}
	srcSchema, dstSchema, batchSize, nowFn, err := normalizeRunOptions(opts)
	if err != nil {
		return Report{}, err
	}
	if err := storepg.EnsureSchema(ctx, pool, dstSchema); err != nil {
		return Report{}, fmt.Errorf("ensure target schema: %w", err)
	}
	hasMemories, err := tableExists(ctx, pool, srcSchema, "fusion_mem0_memories")
	if err != nil {
		return Report{}, err
	}
	if !hasMemories {
		return Report{MissingSourceNote: fmt.Sprintf("%s.fusion_mem0_memories not found", srcSchema)}, nil
	}
	var report Report
	supersededMap := map[string]string{}
	if err := migrateDocs(ctx, pool, srcSchema, dstSchema, batchSize, opts.DryRun, nowFn, &report, supersededMap); err != nil {
		return report, err
	}
	if !opts.DryRun {
		if err := runPostDocSteps(ctx, pool, srcSchema, dstSchema, batchSize, opts.SkipVacuum, supersededMap, &report); err != nil {
			return report, err
		}
	}
	return report, nil
}

func normalizeRunOptions(opts Options) (string, string, int, func() time.Time, error) {
	srcSchema, err := validateSchemaName(opts.SourceSchema, DefaultSourceSchema)
	if err != nil {
		return "", "", 0, nil, err
	}
	dstSchema, err := validateSchemaName(opts.TargetSchema, storepg.DefaultSchema)
	if err != nil {
		return "", "", 0, nil, err
	}
	batchSize := opts.BatchSize
	if batchSize <= 0 || batchSize > 5000 {
		batchSize = defaultBatchSize
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return srcSchema, dstSchema, batchSize, nowFn, nil
}

func runPostDocSteps(
	ctx context.Context,
	pool *pgxpool.Pool,
	srcSchema, dstSchema string,
	batchSize int,
	skipVacuum bool,
	supersededMap map[string]string,
	report *Report,
) error {
	if err := linkSuperseded(ctx, pool, dstSchema, supersededMap, report); err != nil {
		return err
	}
	if err := migrateHistory(ctx, pool, srcSchema, dstSchema, batchSize, report); err != nil {
		return err
	}
	if err := migrateRecentMessages(ctx, pool, srcSchema, dstSchema, batchSize, report); err != nil {
		return err
	}
	if !skipVacuum {
		if err := vacuumTargetTables(ctx, pool, dstSchema); err != nil {
			return err
		}
		report.Vacuumed = true
	}
	return nil
}

func tableExists(ctx context.Context, pool *pgxpool.Pool, schema, table string) (bool, error) {
	var reg *string
	err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, schema+"."+table).Scan(&reg)
	return reg != nil, err
}

func migrateDocs(
	ctx context.Context,
	pool *pgxpool.Pool,
	srcSchema, dstSchema string,
	batchSize int,
	dryRun bool,
	nowFn func() time.Time,
	report *Report,
	supersededMap map[string]string,
) error {
	lastID := ""
	query := fmt.Sprintf(`
		SELECT id::text, payload
		FROM %s.fusion_mem0_memories
		WHERE id::text > $1
		ORDER BY id::text ASC
		LIMIT $2`, srcSchema)
	for {
		batch, nextLastID, err := scanLegacyDocsBatch(ctx, pool, query, lastID, batchSize)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		lastID = nextLastID
		if err := writeMappedBatch(ctx, pool, dstSchema, batch, dryRun, nowFn, report, supersededMap); err != nil {
			return err
		}
	}
}

func scanLegacyDocsBatch(ctx context.Context, pool *pgxpool.Pool, query, lastID string, batchSize int) ([]LegacyRow, string, error) {
	rows, err := pool.Query(ctx, query, lastID, batchSize)
	if err != nil {
		return nil, lastID, fmt.Errorf("scan legacy memories: %w", err)
	}
	defer rows.Close()
	var batch []LegacyRow
	for rows.Next() {
		var id string
		var payloadRaw []byte
		if scanErr := rows.Scan(&id, &payloadRaw); scanErr != nil {
			return nil, lastID, scanErr
		}
		var payload map[string]any
		if json.Unmarshal(payloadRaw, &payload) != nil {
			payload = map[string]any{}
		}
		batch = append(batch, LegacyRow{ID: id, Payload: payload})
		lastID = id
	}
	return batch, lastID, rows.Err()
}

func writeMappedBatch(
	ctx context.Context,
	pool *pgxpool.Pool,
	dstSchema string,
	batch []LegacyRow,
	dryRun bool,
	nowFn func() time.Time,
	report *Report,
	supersededMap map[string]string,
) error {
	now := nowFn()
	insertSQL := fmt.Sprintf(`
		INSERT INTO %s.fusion_memory_docs (
			id, owner, agent, workspace, project, audience_kind, audience_id, kind,
			level, virtual_path, title, summary, type, status, review_state, trust_tier,
			enabled, pinned, body_markdown, structured_payload, head_tokens, body_tokens,
			metadata, source_ref, revision, expires_at, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12, $13, $14, $15, $16,
			$17, $18, $19, $20, $21, $22,
			$23, $24, $25, $26, $27, $28
		) ON CONFLICT (id) DO NOTHING`, dstSchema)

	for _, row := range batch {
		report.ScannedDocs++
		mapped, err := MapLegacyRow(row, now)
		if err != nil {
			continue
		}
		if !mapped.AutoCompact {
			report.SkippedCompact++
		}
		if mapped.SupersededByID != "" {
			supersededMap[mapped.Document.ID] = mapped.SupersededByID
		}
		if dryRun {
			report.MigratedDocs++
			continue
		}
		d := mapped.Document
		tag, err := pool.Exec(ctx, insertSQL,
			d.ID, d.Scope.Owner, d.Scope.Agent, d.Scope.Workspace, d.Scope.Project,
			d.Scope.AudienceKind, d.Scope.AudienceID, d.Scope.Kind,
			d.Level, d.VirtualPath, d.Title, d.Summary, string(d.Type), string(d.Status),
			string(d.ReviewState), string(d.TrustTier), d.Enabled, d.Pinned,
			d.BodyMarkdown, mapped.StructuredRaw, mapped.HeadTokens, mapped.BodyTokens,
			mapped.MetadataRaw, mapped.SourceRaw, d.Revision, d.ExpiresAt, d.CreatedAt, d.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("insert migrated doc %s: %w", d.ID, err)
		}
		report.MigratedDocs += int(tag.RowsAffected())
	}
	return nil
}

func linkSuperseded(ctx context.Context, pool *pgxpool.Pool, dstSchema string, links map[string]string, report *Report) error {
	if len(links) == 0 {
		return nil
	}
	updateSQL := fmt.Sprintf(`
		UPDATE %s.fusion_memory_docs
		SET superseded_by = $2::uuid
		WHERE id = $1::uuid AND EXISTS (SELECT 1 FROM %s.fusion_memory_docs WHERE id = $2::uuid)`, dstSchema, dstSchema)
	for oldID, newID := range links {
		if _, err := uuid.Parse(oldID); err != nil {
			continue
		}
		if _, err := uuid.Parse(newID); err != nil {
			continue
		}
		tag, err := pool.Exec(ctx, updateSQL, oldID, newID)
		if err != nil {
			return fmt.Errorf("link superseded %s -> %s: %w", oldID, newID, err)
		}
		report.LinkedSupersedes += int(tag.RowsAffected())
	}
	return nil
}

type histRow struct {
	seq                                              int64
	id, memID, oldM, newM, event, actorID, actorRole string
	createdAt                                        time.Time
}

func migrateHistory(ctx context.Context, pool *pgxpool.Pool, srcSchema, dstSchema string, batchSize int, report *Report) error {
	ok, err := tableExists(ctx, pool, srcSchema, "mem0_history")
	if err != nil || !ok {
		return err
	}
	var lastSeq int64
	selectSQL := fmt.Sprintf(`
		SELECT sequence, id::text, memory_id, COALESCE(old_memory, ''), COALESCE(new_memory, ''), event,
		       COALESCE(actor_id, ''), COALESCE(role, ''), COALESCE(created_at, NOW())
		FROM %s.mem0_history
		WHERE sequence > $1
		ORDER BY sequence ASC
		LIMIT $2`, srcSchema)
	insertSQL := fmt.Sprintf(`
		INSERT INTO %s.fusion_memory_versions (
			id, doc_id, revision, event, old_markdown, new_markdown, actor_id, actor_role, reason, created_at
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, 'migrated_mem0_history', $9)
		ON CONFLICT (id) DO NOTHING`, dstSchema)

	for {
		batch, nextSeq, err := scanHistoryBatch(ctx, pool, selectSQL, lastSeq, batchSize)
		if err != nil || len(batch) == 0 {
			return err
		}
		lastSeq = nextSeq
		if err := insertHistoryBatch(ctx, pool, insertSQL, batch, report); err != nil {
			return err
		}
	}
}

func scanHistoryBatch(ctx context.Context, pool *pgxpool.Pool, selectSQL string, lastSeq int64, batchSize int) ([]histRow, int64, error) {
	rows, err := pool.Query(ctx, selectSQL, lastSeq, batchSize)
	if err != nil {
		return nil, lastSeq, fmt.Errorf("scan legacy history: %w", err)
	}
	defer rows.Close()
	var batch []histRow
	for rows.Next() {
		var r histRow
		if err := rows.Scan(&r.seq, &r.id, &r.memID, &r.oldM, &r.newM, &r.event, &r.actorID, &r.actorRole, &r.createdAt); err != nil {
			return nil, lastSeq, err
		}
		batch = append(batch, r)
		lastSeq = r.seq
	}
	return batch, lastSeq, rows.Err()
}

func insertHistoryBatch(ctx context.Context, pool *pgxpool.Pool, insertSQL string, batch []histRow, report *Report) error {
	for _, r := range batch {
		if _, err := uuid.Parse(r.memID); err != nil {
			continue
		}
		tag, err := pool.Exec(ctx, insertSQL, r.id, r.memID, max(r.seq, 1), r.event, r.oldM, r.newM, r.actorID, r.actorRole, r.createdAt)
		if err != nil {
			return fmt.Errorf("insert version history %s: %w", r.id, err)
		}
		report.MigratedVersions += int(tag.RowsAffected())
	}
	return nil
}

type msgRow struct {
	seq                  int64
	scope, role, content string
	createdAt            time.Time
}

func migrateRecentMessages(ctx context.Context, pool *pgxpool.Pool, srcSchema, dstSchema string, batchSize int, report *Report) error {
	ok, err := tableExists(ctx, pool, srcSchema, "mem0_recent_messages")
	if err != nil || !ok {
		return err
	}
	var lastSeq int64
	selectSQL := fmt.Sprintf(`
		SELECT sequence, session_scope, role, content, created_at
		FROM %s.mem0_recent_messages
		WHERE sequence > $1
		ORDER BY sequence ASC
		LIMIT $2`, srcSchema)
	insertSQL := fmt.Sprintf(`
		INSERT INTO %s.fusion_memory_recent_messages (session_scope, role, content, created_at)
		SELECT $1::text, $2::text, $3::text, $4::timestamptz
		WHERE NOT EXISTS (
			SELECT 1 FROM %s.fusion_memory_recent_messages
			WHERE session_scope = $1::text
			  AND role = $2::text
			  AND content = $3::text
			  AND created_at = $4::timestamptz
		)`, dstSchema, dstSchema)

	for {
		batch, nextSeq, err := scanRecentBatch(ctx, pool, selectSQL, lastSeq, batchSize)
		if err != nil || len(batch) == 0 {
			return err
		}
		lastSeq = nextSeq
		for _, r := range batch {
			tag, err := pool.Exec(ctx, insertSQL, r.scope, r.role, r.content, r.createdAt)
			if err != nil {
				return fmt.Errorf("insert recent message: %w", err)
			}
			report.MigratedMessages += int(tag.RowsAffected())
		}
	}
}

func scanRecentBatch(ctx context.Context, pool *pgxpool.Pool, selectSQL string, lastSeq int64, batchSize int) ([]msgRow, int64, error) {
	rows, err := pool.Query(ctx, selectSQL, lastSeq, batchSize)
	if err != nil {
		return nil, lastSeq, fmt.Errorf("scan legacy recent messages: %w", err)
	}
	defer rows.Close()
	var batch []msgRow
	for rows.Next() {
		var r msgRow
		if err := rows.Scan(&r.seq, &r.scope, &r.role, &r.content, &r.createdAt); err != nil {
			return nil, lastSeq, err
		}
		batch = append(batch, r)
		lastSeq = r.seq
	}
	return batch, lastSeq, rows.Err()
}

func vacuumTargetTables(ctx context.Context, pool *pgxpool.Pool, dstSchema string) error {
	for _, tbl := range []string{"fusion_memory_docs", "fusion_memory_versions", "fusion_memory_recent_messages"} {
		if _, err := pool.Exec(ctx, fmt.Sprintf("VACUUM ANALYZE %s.%s", dstSchema, tbl)); err != nil {
			return fmt.Errorf("vacuum analyze %s.%s: %w", dstSchema, tbl, err)
		}
	}
	return nil
}
