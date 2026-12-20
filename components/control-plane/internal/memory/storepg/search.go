package storepg

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// Search 实现 Store 单作用域检索接口。
func (s *Store) Search(ctx context.Context, sq store.SearchQuery) ([]store.SearchHit, error) {
	if !sq.Scope.Valid() {
		return nil, store.ErrInvalid
	}
	return s.SearchMultiScope(ctx, store.MultiScopeQuery{
		Mounts:         []store.MountPoint{{MountAlias: "current", Scope: sq.Scope, ScopeLevel: 0}},
		Query:          sq.Query,
		TopK:           sq.TopK,
		Levels:         sq.Levels,
		Types:          sq.Types,
		MetadataFilter: sq.MetadataFilter,
	})
}

// LexicalSearch 实现 LexicalSearcher 原生加权词法检索接口。
func (s *Store) LexicalSearch(ctx context.Context, q store.MultiScopeQuery) ([]store.SearchHit, error) {
	return s.SearchMultiScope(ctx, q)
}

// SearchMultiScope 按 3 层 Base Share 挂载链在单条 PostgreSQL 查询内执行词法加权排序。
func (s *Store) SearchMultiScope(ctx context.Context, q store.MultiScopeQuery) ([]store.SearchHit, error) {
	if len(q.Mounts) == 0 {
		return nil, nil
	}
	_, terms := store.TokenizeQuery(q.Query)
	singleHan, isSingleHan := store.SingleHanQuery(q.Query)
	if len(terms) == 0 && !isSingleHan {
		return nil, nil
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	sql, args, err := s.buildMultiScopeSearchSQL(q, terms, singleHan, isSingleHan, s.clock())
	if err != nil {
		return nil, err
	}
	rows, err := s.runner().Query(c, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectRankedHits(rows, q, s.clock())
}

func (s *Store) buildMultiScopeSearchSQL(
	q store.MultiScopeQuery,
	terms []string,
	singleHan string,
	isSingleHan bool,
	now time.Time,
) (string, []any, error) {
	args := queryArgs{}
	scopePred := appendMultiMountPredicates(&args, "d.", q.Mounts, q.MinSeqByScope)
	args.addRaw(scopePred)
	args.addRaw("d.status = 'active' AND d.review_state IN ('', 'approved') AND d.enabled = TRUE")
	args.add("(d.expires_at IS NULL OR d.expires_at > $%d)", now)

	levels := q.Levels
	if len(levels) == 0 {
		levels = []store.Level{store.LevelTopic, store.LevelEpisode}
	}
	lvlInts := make([]int16, 0, len(levels))
	for _, lv := range levels {
		lvlInts = append(lvlInts, int16(lv))
	}
	args.add("d.level = ANY($%d::smallint[])", lvlInts)

	if len(q.Types) > 0 {
		typStrs := make([]string, 0, len(q.Types))
		for _, t := range q.Types {
			typStrs = append(typStrs, string(t))
		}
		args.add("d.type = ANY($%d::text[])", typStrs)
	}
	if len(q.MetadataFilter) > 0 {
		raw, err := json.Marshal(q.MetadataFilter)
		if err != nil {
			return "", nil, store.ErrInvalid
		}
		args.add("d.metadata @> $%d::jsonb", raw)
	}

	var rankExpr string
	if isSingleHan {
		pattern := "%" + singleHan + "%"
		args.args = append(args.args, pattern)
		idx := len(args.args)
		args.addRaw(fmt.Sprintf("(d.head_tokens LIKE $%d OR d.body_tokens LIKE $%d)", idx, idx))
		rankExpr = "1.0::float8"
	} else {
		tsqExpr := buildORPlainTSQuery(&args, terms)
		args.addRaw("d.search_tsv @@ (" + tsqExpr + ")")
		rankExpr = "ts_rank_cd(d.search_tsv, (" + tsqExpr + "), 32)::float8"
	}

	limit := q.TopK
	if limit <= 0 {
		limit = 8
	}
	fetchLimit := min(200, max(limit*4, 32))
	sql := fmt.Sprintf(`SELECT %s, %s AS lex_score FROM %s d LEFT JOIN %s a ON a.doc_id = d.id
		WHERE %s ORDER BY lex_score DESC, d.updated_at DESC LIMIT %d`,
		docSelectCols, rankExpr, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"), args.whereSQL(), fetchLimit)
	return sql, args.args, nil
}

func buildORPlainTSQuery(args *queryArgs, terms []string) string {
	maxTerms := min(len(terms), 16)
	parts := make([]string, 0, maxTerms)
	for i := range maxTerms {
		args.args = append(args.args, terms[i])
		parts = append(parts, fmt.Sprintf("plainto_tsquery('simple', $%d)", len(args.args)))
	}
	return strings.Join(parts, " || ")
}

func appendMultiMountPredicates(args *queryArgs, prefix string, mounts []store.MountPoint, minSeq map[string]int64) string {
	orParts := make([]string, 0, len(mounts))
	for _, m := range mounts {
		sub := queryArgs{args: args.args}
		appendScopeClauses(&sub, prefix, m.Scope)
		if seq, ok := minSeq[scopeDigest(m.Scope)]; ok && seq > 0 {
			sub.add(fmt.Sprintf("COALESCE((%ssource_ref->>'source_seq')::bigint, 0) >= $%%d", prefix), seq)
		}
		args.args = sub.args
		orParts = append(orParts, "("+sub.whereSQL()+")")
	}
	return "(" + strings.Join(orParts, " OR ") + ")"
}

func collectRankedHits(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}, q store.MultiScopeQuery, now time.Time) ([]store.SearchHit, error) {
	mountLevelByScope := make(map[string]int, len(q.Mounts))
	for _, m := range q.Mounts {
		mountLevelByScope[scopeDigest(m.Scope)] = m.ScopeLevel
	}
	hits := []store.SearchHit{}
	for rows.Next() {
		doc, lexScore, err := scanRankedDocument(rows)
		if err != nil {
			return nil, err
		}
		scopeLevel := mountLevelByScope[scopeDigest(doc.Scope)]
		finalScore := computeHybridLexScore(doc, lexScore, scopeLevel, now)
		hits = append(hits, store.SearchHit{
			Document:   doc,
			Score:      finalScore,
			ScopeLevel: scopeLevel,
			Channel:    "lexical",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Document.ID < hits[j].Document.ID
	})
	for i := range hits {
		hits[i].LexicalRank = i + 1
	}
	topK := q.TopK
	if topK <= 0 {
		topK = 8
	}
	if len(hits) > topK {
		hits = hits[:topK]
	}
	return hits, nil
}

func scanRankedDocument(rows interface{ Scan(dest ...any) error }) (store.Document, float64, error) {
	var doc store.Document
	var level int16
	var typ, status, review, trust string
	var structuredRaw, metaRaw, sourceRaw []byte
	var rev int64
	var lexScore float64
	err := rows.Scan(
		&doc.ID, &doc.Scope.Owner, &doc.Scope.Agent, &doc.Scope.Workspace, &doc.Scope.Project,
		&doc.Scope.AudienceKind, &doc.Scope.AudienceID, &doc.Scope.Kind,
		&level, &doc.VirtualPath, &doc.Title, &doc.Summary, &typ, &status, &review, &trust,
		&doc.Enabled, &doc.Pinned, &doc.StaleSuspected, &doc.BodyMarkdown, &structuredRaw,
		&doc.HeadTokens, &doc.BodyTokens, &metaRaw, &sourceRaw,
		&doc.TargetDocID, &doc.SupersededBy, &doc.CompactedInto,
		&doc.CompactedAt, &doc.LastRecalledAt, &rev, &doc.ExpiresAt, &doc.CreatedAt, &doc.UpdatedAt,
		&lexScore,
	)
	if err != nil {
		return store.Document{}, 0, mapPGError(err)
	}
	doc.Level = clampLevel(level)
	doc.Type = store.MemoryType(typ)
	doc.Status = store.Status(status)
	doc.ReviewState = store.ReviewState(review)
	doc.TrustTier = store.TrustTier(trust)
	doc.Revision = uint64(max(0, rev))
	doc, err = finishScanDocument(doc, structuredRaw, metaRaw, sourceRaw)
	return doc, lexScore, err
}

func computeHybridLexScore(doc store.Document, lexScore float64, scopeLevel int, now time.Time) float64 {
	ageHours := max(0, now.Sub(doc.UpdatedAt).Hours())
	decay := 1.0 / (1.0 + ageHours/(24.0*30.0))
	scopeFactor := 1.0 / (1.0 + 0.15*float64(scopeLevel))
	return (lexScore*10.0 + 0.25*decay) * scopeFactor
}

// ExportScopeSnapshot 按 Base Share 继承链导出供 Task Sandbox 只读挂载的文件快照。
func (s *Store) ExportScopeSnapshot(ctx context.Context, chain store.ReadChain) ([]store.SnapshotFile, error) {
	if len(chain.Mounts) == 0 && chain.Writable.Valid() {
		chain.Mounts = []store.MountPoint{{MountAlias: "current", Scope: chain.Writable, ScopeLevel: 0}}
	}
	mounts := slices.Clone(chain.Mounts)
	sort.SliceStable(mounts, func(i, j int) bool { return mounts[i].ScopeLevel < mounts[j].ScopeLevel })
	out := []store.SnapshotFile{}
	for _, m := range mounts {
		files, err := s.buildMountSnapshots(ctx, m)
		if err != nil {
			return nil, err
		}
		out = append(out, files...)
	}
	return out, nil
}

func (s *Store) buildMountSnapshots(ctx context.Context, m store.MountPoint) ([]store.SnapshotFile, error) {
	docs, err := s.listCanonicalSnapshotDocs(ctx, m.Scope)
	if err != nil {
		return nil, err
	}
	coreDoc, l1Docs := splitSnapshotDocs(docs)
	prefix := strings.Trim(m.MountAlias, "/")
	if prefix != "" {
		prefix += "/"
	}
	var sections store.CoreSections
	if coreDoc != nil {
		sections = store.ParseCoreSections(coreDoc.BodyMarkdown)
	}
	renderedCore, virtualIndexes := store.RenderCoreWithIndex(sections, l1Docs)
	return appendMountFiles(prefix, m.MountAlias, coreDoc, renderedCore, virtualIndexes, l1Docs), nil
}

func splitSnapshotDocs(docs []store.Document) (*store.Document, []store.Document) {
	var coreDoc *store.Document
	l1Docs := make([]store.Document, 0, len(docs))
	for i := range docs {
		switch docs[i].Level {
		case store.LevelCore:
			coreDoc = &docs[i]
		case store.LevelTopic:
			l1Docs = append(l1Docs, docs[i])
		}
	}
	return coreDoc, l1Docs
}

func appendMountFiles(
	prefix, alias string,
	coreDoc *store.Document,
	renderedCore string,
	virtualIndexes map[string]string,
	l1Docs []store.Document,
) []store.SnapshotFile {
	files := make([]store.SnapshotFile, 0, len(l1Docs)+len(virtualIndexes)+1)
	if renderedCore != "" {
		var coreID string
		var coreRev uint64
		if coreDoc != nil {
			coreID, coreRev = coreDoc.ID, coreDoc.Revision
		}
		files = append(files, store.SnapshotFile{
			VirtualPath: prefix + "MEMORY.md", MountAlias: alias,
			Content: renderedCore, DocID: coreID, Revision: coreRev,
		})
	}
	for vpath, idxContent := range virtualIndexes {
		files = append(files, store.SnapshotFile{
			VirtualPath: prefix + vpath, MountAlias: alias, Content: idxContent,
		})
	}
	for _, d := range l1Docs {
		files = append(files, store.SnapshotFile{
			VirtualPath: prefix + d.VirtualPath, MountAlias: alias,
			Content: d.BodyMarkdown, DocID: d.ID, Revision: d.Revision,
		})
	}
	return files
}

func (s *Store) listCanonicalSnapshotDocs(ctx context.Context, scope store.Scope) ([]store.Document, error) {
	if !scope.Valid() {
		return nil, store.ErrInvalid
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	q := queryArgs{}
	appendScopeClauses(&q, "d.", scope)
	q.addRaw("d.level IN (0, 1) AND d.status = 'active' AND d.review_state IN ('', 'approved') AND d.enabled = TRUE")
	q.add("(d.expires_at IS NULL OR d.expires_at > $%d)", s.clock())
	sql := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE %s ORDER BY d.level ASC, d.virtual_path ASC`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"), q.whereSQL())
	rows, err := s.runner().Query(c, sql, q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.Document{}
	for rows.Next() {
		doc, err := scanDocument(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}
