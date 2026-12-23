package storepg

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const docSelectCols = `
	d.id::text, d.owner, d.agent, d.workspace, d.project, d.audience_kind, d.audience_id, d.kind,
	d.level, d.virtual_path, d.title, d.summary, d.type, d.status, d.review_state, d.trust_tier,
	d.enabled, d.pinned, d.stale_suspected, d.body_markdown, d.structured_payload,
	d.head_tokens, d.body_tokens, d.metadata, d.source_ref,
	COALESCE(d.target_doc_id::text, ''), COALESCE(d.superseded_by::text, ''), COALESCE(d.compacted_into::text, ''),
	d.compacted_at, COALESCE(a.last_recalled_at, d.last_recalled_at),
	d.revision, d.expires_at, d.created_at, d.updated_at`

func mapPGError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return store.ErrConflict
	}
	return err
}

func nullableUUID(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	return trimmed
}

func encodeJSONBytes(v any, fallback string) ([]byte, error) {
	if v == nil {
		return []byte(fallback), nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if string(raw) == "null" {
		return []byte(fallback), nil
	}
	return raw, nil
}

func decodeJSONMap(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func scanDocument(row pgx.Row) (store.Document, error) {
	var doc store.Document
	var level int16
	var typ, status, review, trust string
	var structuredRaw, metaRaw, sourceRaw []byte
	var rev int64
	err := row.Scan(
		&doc.ID, &doc.Scope.Owner, &doc.Scope.Agent, &doc.Scope.Workspace, &doc.Scope.Project,
		&doc.Scope.AudienceKind, &doc.Scope.AudienceID, &doc.Scope.Kind,
		&level, &doc.VirtualPath, &doc.Title, &doc.Summary, &typ, &status, &review, &trust,
		&doc.Enabled, &doc.Pinned, &doc.StaleSuspected, &doc.BodyMarkdown, &structuredRaw,
		&doc.HeadTokens, &doc.BodyTokens, &metaRaw, &sourceRaw,
		&doc.TargetDocID, &doc.SupersededBy, &doc.CompactedInto,
		&doc.CompactedAt, &doc.LastRecalledAt, &rev, &doc.ExpiresAt, &doc.CreatedAt, &doc.UpdatedAt,
	)
	if err != nil {
		return store.Document{}, mapPGError(err)
	}
	doc.Level = clampLevel(level)
	doc.Type = store.MemoryType(typ)
	doc.Status = store.Status(status)
	doc.ReviewState = store.ReviewState(review)
	doc.TrustTier = store.TrustTier(trust)
	doc.Revision = uint64(max(0, rev))
	return finishScanDocument(doc, structuredRaw, metaRaw, sourceRaw)
}

func finishScanDocument(doc store.Document, structuredRaw, metaRaw, sourceRaw []byte) (store.Document, error) {
	var err error
	if doc.StructuredPayload, err = decodeJSONMap(structuredRaw); err != nil {
		return store.Document{}, err
	}
	if doc.Metadata, err = decodeJSONMap(metaRaw); err != nil {
		return store.Document{}, err
	}
	if doc.SourceRef, err = decodeJSONMap(sourceRaw); err != nil {
		return store.Document{}, err
	}
	return doc, nil
}

func scanVersion(row pgx.Row) (store.VersionEntry, error) {
	var entry store.VersionEntry
	var rev int64
	var snapRaw []byte
	err := row.Scan(
		&entry.ID, &entry.DocID, &rev, &entry.Event, &entry.OldMarkdown, &entry.NewMarkdown,
		&snapRaw, &entry.ActorID, &entry.ActorRole, &entry.Reason, &entry.CreatedAt,
	)
	if err != nil {
		return store.VersionEntry{}, mapPGError(err)
	}
	entry.Revision = uint64(max(0, rev))
	if entry.Snapshot, err = decodeJSONMap(snapRaw); err != nil {
		return store.VersionEntry{}, err
	}
	return entry, nil
}

func validateOptionalCursor(cursor string) (string, error) {
	trimmed := strings.TrimSpace(cursor)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := uuid.Parse(trimmed)
	if err != nil || parsed.String() != trimmed {
		return "", store.ErrInvalid
	}
	return trimmed, nil
}

type queryArgs struct {
	clauses []string
	args    []any
}

func (q *queryArgs) add(clause string, val any) {
	q.args = append(q.args, val)
	q.clauses = append(q.clauses, fmt.Sprintf(clause, len(q.args)))
}

func (q *queryArgs) addRaw(clause string) {
	q.clauses = append(q.clauses, clause)
}

func (q *queryArgs) whereSQL() string {
	if len(q.clauses) == 0 {
		return "TRUE"
	}
	return strings.Join(q.clauses, " AND ")
}

func appendScopeClauses(q *queryArgs, prefix string, s store.Scope) {
	n := s.Normalize()
	q.add(prefix+"owner = $%d", n.Owner)
	q.add(prefix+"agent = $%d", n.Agent)
	q.add(prefix+"workspace = $%d", n.Workspace)
	q.add(prefix+"project = $%d", n.Project)
	q.add(prefix+"audience_kind = $%d", n.AudienceKind)
	q.add(prefix+"audience_id = $%d", n.AudienceID)
	q.add(prefix+"kind = $%d", n.Kind)
}

func appendListFilters(q *queryArgs, prefix string, lq store.ListQuery, now time.Time) error {
	if lq.Cursor != "" {
		cur, err := validateOptionalCursor(lq.Cursor)
		if err != nil {
			return err
		}
		q.add(prefix+"id > $%d::uuid", cur)
	}
	if lq.Level != nil {
		q.add(prefix+"level = $%d", int16(*lq.Level))
	}
	appendStatusClauses(q, prefix, lq)
	if !lq.IncludeExpired {
		q.add("("+prefix+"expires_at IS NULL OR "+prefix+"expires_at > $%d)", now)
	}
	if len(lq.Filters) > 0 {
		raw, err := json.Marshal(lq.Filters)
		if err != nil {
			return store.ErrInvalid
		}
		q.add(prefix+"metadata @> $%d::jsonb", raw)
	}
	return nil
}

func appendStatusClauses(q *queryArgs, prefix string, lq store.ListQuery) {
	if lq.Status != nil {
		q.add(prefix+"status = $%d", string(*lq.Status))
		return
	}
	if !lq.IncludeHidden {
		if lq.IncludePending {
			q.addRaw(prefix + "status IN ('active', 'pending')")
		} else {
			q.addRaw(prefix + "status = 'active'")
		}
		q.addRaw(prefix + "enabled = TRUE")
		return
	}
	q.addRaw(prefix + "status <> 'deleted'")
}

func scopeDigest(s store.Scope) string {
	n := s.Normalize()
	return strings.Join([]string{n.Owner, n.Agent, n.Workspace, n.Project, n.AudienceKind, n.AudienceID, n.Kind}, "|")
}

func cleanVirtualPath(level store.Level, raw string) (string, error) {
	p, err := store.ValidateVirtualPath(level, raw)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(path.Clean("/"+p), "/"), nil
}

func clampLevel(v int16) store.Level {
	if v < 0 || v > int16(store.LevelEpisode) {
		return store.LevelEpisode
	}
	return store.Level(uint8(v))
}

func clampInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}
