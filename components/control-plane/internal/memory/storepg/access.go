package storepg

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const defaultAccessThrottle = 24 * time.Hour

type accessThrottle struct {
	mu     sync.Mutex
	window time.Duration
	last   map[string]time.Time
}

func newAccessThrottle(window time.Duration) *accessThrottle {
	if window <= 0 {
		window = defaultAccessThrottle
	}
	return &accessThrottle{
		window: window,
		last:   map[string]time.Time{},
	}
}

func (a *accessThrottle) filterDue(docIDs []string, at time.Time) []string {
	if a == nil || len(docIDs) == 0 {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneIfNeeded(at)
	due := make([]string, 0, len(docIDs))
	seen := make(map[string]struct{}, len(docIDs))
	for _, id := range docIDs {
		trimmed, ok := normalizeNewUUID(id, seen)
		if !ok {
			continue
		}
		if prev, exists := a.last[trimmed]; exists && at.Sub(prev) < a.window {
			continue
		}
		a.last[trimmed] = at
		due = append(due, trimmed)
	}
	return due
}

func (a *accessThrottle) pruneIfNeeded(at time.Time) {
	if len(a.last) <= 10000 {
		return
	}
	cutoff := at.Add(-a.window)
	for k, ts := range a.last {
		if ts.Before(cutoff) {
			delete(a.last, k)
		}
	}
}

func normalizeNewUUID(raw string, seen map[string]struct{}) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if _, dup := seen[trimmed]; dup || trimmed == "" {
		return "", false
	}
	if _, err := uuid.Parse(trimmed); err != nil {
		return "", false
	}
	seen[trimmed] = struct{}{}
	return trimmed, true
}

// TouchRecalled 经 24 小时进程内去重节流后，仅向窄表 fusion_memory_access 写入热点访问时间戳。
func (s *Store) TouchRecalled(ctx context.Context, docIDs []string, at time.Time) error {
	if at.IsZero() {
		at = s.clock()
	}
	due := s.throttle.filterDue(docIDs, at)
	if len(due) == 0 {
		return nil
	}
	c, cancel := s.writeCtx(ctx)
	defer cancel()
	sql := fmt.Sprintf(`
		INSERT INTO %s (doc_id, recall_count, last_recalled_at)
		SELECT d.id, 1, $2
		FROM %s d
		WHERE d.id = ANY($1::uuid[]) AND d.status <> 'deleted'
		ON CONFLICT (doc_id) DO UPDATE SET
			recall_count = %s.recall_count + 1,
			last_recalled_at = GREATEST(COALESCE(%s.last_recalled_at, EXCLUDED.last_recalled_at), EXCLUDED.last_recalled_at)`,
		s.tbl("fusion_memory_access"), s.tbl("fusion_memory_docs"),
		s.tbl("fusion_memory_access"), s.tbl("fusion_memory_access"),
	)
	_, err := s.runner().Exec(c, sql, due, at)
	return err
}

// ArchiveStaleDocs 将超过阈期未召回的非锁定活跃 L1 文档转为 archived 状态并审计。
func (s *Store) ArchiveStaleDocs(ctx context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		limit = 100
	}
	c, cancel := s.writeCtx(ctx)
	defer cancel()
	now := s.clock()
	sql := fmt.Sprintf(`
		WITH candidates AS (
			SELECT d.id, d.body_markdown
			FROM %s d
			LEFT JOIN %s a ON a.doc_id = d.id
			WHERE d.level = 1 AND d.status = 'active' AND d.pinned = FALSE
				AND COALESCE(a.last_recalled_at, d.last_recalled_at, d.updated_at) < $1
			ORDER BY COALESCE(a.last_recalled_at, d.last_recalled_at, d.updated_at) ASC
			LIMIT $2
		),
		upd AS (
			UPDATE %s d
			SET status = 'archived', revision = d.revision + 1, updated_at = $3
			FROM candidates c
			WHERE d.id = c.id
			RETURNING d.id, d.revision, c.body_markdown
		)
		INSERT INTO %s (id, doc_id, revision, event, old_markdown, new_markdown, actor_id, actor_role, reason, created_at)
		SELECT gen_random_uuid(), id, revision, 'ARCHIVE', body_markdown, body_markdown, 'system', 'hygiene', 'stale 90d', $3
		FROM upd`,
		s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"),
		s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_versions"),
	)
	tag, err := s.runner().Exec(c, sql, before, limit, now)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
