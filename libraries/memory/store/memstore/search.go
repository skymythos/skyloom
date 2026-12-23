package memstore

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// Search 在单个作用域内执行词法加权检索。
func (m *MemStore) Search(ctx context.Context, q store.SearchQuery) ([]store.SearchHit, error) {
	if !q.Scope.Valid() || strings.TrimSpace(q.Query) == "" || q.TopK < 1 || q.TopK > 100 {
		return nil, store.ErrInvalid
	}
	levels := q.Levels
	if len(levels) == 0 {
		levels = []store.Level{store.LevelTopic}
	}
	return m.LexicalSearch(ctx, store.MultiScopeQuery{
		Mounts:         []store.MountPoint{{Scope: q.Scope, ScopeLevel: 0}},
		Query:          q.Query,
		TopK:           q.TopK,
		Levels:         levels,
		Types:          q.Types,
		MetadataFilter: q.MetadataFilter,
	})
}

// SearchMultiScope 沿 Base Share 继承链执行多作用域词法检索。
func (m *MemStore) SearchMultiScope(ctx context.Context, q store.MultiScopeQuery) ([]store.SearchHit, error) {
	return m.LexicalSearch(ctx, q)
}

// LexicalSearch 对多作用域挂载集合执行 CJK Bigram + 标识符加权词法检索。
func (m *MemStore) LexicalSearch(_ context.Context, q store.MultiScopeQuery) ([]store.SearchHit, error) {
	if len(q.Mounts) == 0 || strings.TrimSpace(q.Query) == "" || q.TopK < 1 || q.TopK > 100 {
		return nil, store.ErrInvalid
	}
	_, terms := store.TokenizeQuery(q.Query)
	singleHan, isSingleHan := store.SingleHanQuery(q.Query)
	if len(terms) == 0 && !isSingleHan {
		return []store.SearchHit{}, nil
	}
	levels := defaultSearchLevels(q.Levels)
	now := m.clock()
	m.mu.RLock()
	hits := m.collectLexicalHitsLocked(q, levels, terms, singleHan, isSingleHan, now)
	m.mu.RUnlock()
	return rankLexicalHits(hits, q.TopK), nil
}

func defaultSearchLevels(levels []store.Level) []store.Level {
	if len(levels) == 0 {
		return []store.Level{store.LevelTopic}
	}
	return levels
}

func (m *MemStore) collectLexicalHitsLocked(
	q store.MultiScopeQuery,
	levels []store.Level,
	terms []string,
	singleHan string,
	isSingleHan bool,
	now time.Time,
) []store.SearchHit {
	var hits []store.SearchHit
	for _, doc := range m.docs {
		scopeLevel, ok := matchMount(doc.Scope, q.Mounts)
		if !ok || !isSearchEligible(doc, levels, q, now) {
			continue
		}
		score := scoreDocument(doc, terms, singleHan, isSingleHan)
		if score <= 0 {
			continue
		}
		hits = append(hits, store.SearchHit{
			Document: m.hydrateAccess(cloneDoc(doc)), Score: score, ScopeLevel: scopeLevel, Channel: "lexical",
		})
	}
	return hits
}

func rankLexicalHits(hits []store.SearchHit, topK int) []store.SearchHit {
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].ScopeLevel != hits[j].ScopeLevel {
			return hits[i].ScopeLevel < hits[j].ScopeLevel
		}
		if !hits[i].Document.UpdatedAt.Equal(hits[j].Document.UpdatedAt) {
			return hits[i].Document.UpdatedAt.After(hits[j].Document.UpdatedAt)
		}
		return hits[i].Document.ID < hits[j].Document.ID
	})
	if len(hits) > topK {
		hits = hits[:topK]
	}
	for i := range hits {
		hits[i].LexicalRank = i + 1
	}
	return hits
}

// ExportScopeSnapshot 导出授权作用域继承链上的只读虚拟文件快照供 Task Sandbox 预冻结使用。
func (m *MemStore) ExportScopeSnapshot(_ context.Context, chain store.ReadChain) ([]store.SnapshotFile, error) {
	now := m.clock()
	m.mu.RLock()
	defer m.mu.RUnlock()
	var files []store.SnapshotFile
	for _, mount := range chain.Mounts {
		l0Doc, l1Docs := m.collectMountDocsLocked(mount.Scope, now)
		files = append(files, buildMountSnapshots(mount, l0Doc, l1Docs)...)
	}
	return files, nil
}

func (m *MemStore) collectMountDocsLocked(scope store.Scope, now time.Time) (*store.Document, []store.Document) {
	var l0Doc *store.Document
	var l1Docs []store.Document
	for _, doc := range m.docs {
		if !isSnapshotEligible(doc, scope, now) {
			continue
		}
		switch doc.Level {
		case store.LevelCore:
			cp := cloneDoc(doc)
			l0Doc = &cp
		case store.LevelTopic:
			l1Docs = append(l1Docs, cloneDoc(doc))
		}
	}
	return l0Doc, l1Docs
}

func isSnapshotEligible(doc store.Document, scope store.Scope, now time.Time) bool {
	if !sameScope(doc.Scope, scope) || doc.Status != store.StatusActive || !doc.Enabled || isExpired(doc, now) {
		return false
	}
	return doc.ReviewState == store.ReviewNone || doc.ReviewState == store.ReviewApproved
}

func buildMountSnapshots(mount store.MountPoint, l0Doc *store.Document, l1Docs []store.Document) []store.SnapshotFile {
	prefix := strings.Trim(mount.MountAlias, "/")
	if prefix == "" {
		prefix = "current"
	}
	var out []store.SnapshotFile
	var sec store.CoreSections
	var l0ID string
	var l0Rev uint64
	if l0Doc != nil {
		sec = store.ParseCoreSections(l0Doc.BodyMarkdown)
		l0ID, l0Rev = l0Doc.ID, l0Doc.Revision
	}
	coreText, subIndexes := store.RenderCoreWithIndex(sec, l1Docs)
	out = append(out, store.SnapshotFile{
		VirtualPath: prefix + "/MEMORY.md",
		MountAlias:  mount.MountAlias,
		Content:     coreText,
		DocID:       l0ID,
		Revision:    l0Rev,
	})
	for p, text := range subIndexes {
		out = append(out, store.SnapshotFile{VirtualPath: prefix + "/" + p, MountAlias: mount.MountAlias, Content: text})
	}
	sort.Slice(l1Docs, func(i, j int) bool { return l1Docs[i].VirtualPath < l1Docs[j].VirtualPath })
	for _, d := range l1Docs {
		out = append(out, store.SnapshotFile{
			VirtualPath: prefix + "/" + d.VirtualPath,
			MountAlias:  mount.MountAlias,
			Content:     d.BodyMarkdown,
			DocID:       d.ID,
			Revision:    d.Revision,
		})
	}
	return out
}

func matchMount(scope store.Scope, mounts []store.MountPoint) (int, bool) {
	best := 0
	found := false
	for _, mp := range mounts {
		if sameScope(scope, mp.Scope) && (!found || mp.ScopeLevel < best) {
			best = mp.ScopeLevel
			found = true
		}
	}
	return best, found
}

func isSearchEligible(doc store.Document, levels []store.Level, q store.MultiScopeQuery, now time.Time) bool {
	if doc.Status != store.StatusActive || !doc.Enabled || isExpired(doc, now) {
		return false
	}
	if doc.ReviewState != store.ReviewNone && doc.ReviewState != store.ReviewApproved {
		return false
	}
	if !slices.Contains(levels, doc.Level) {
		return false
	}
	if len(q.Types) > 0 && !slices.Contains(q.Types, doc.Type) {
		return false
	}
	return matchesMetadata(doc.Metadata, q.MetadataFilter)
}

func scoreDocument(doc store.Document, terms []string, singleHan string, isSingleHan bool) float64 {
	if isSingleHan {
		if strings.Contains(doc.Title+"\n"+doc.Summary+"\n"+doc.BodyMarkdown, singleHan) {
			return 1.0
		}
		return 0
	}
	headSet := toWordSet(doc.HeadTokens)
	bodySet := toWordSet(doc.BodyTokens)
	score := 0.0
	for _, term := range terms {
		if _, ok := headSet[term]; ok {
			score += 2.0
		}
		if _, ok := bodySet[term]; ok {
			score += 1.0
		}
	}
	return score
}

func toWordSet(tokens string) map[string]struct{} {
	fields := strings.Fields(tokens)
	out := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		out[f] = struct{}{}
	}
	return out
}

func matchesTreeQuery(doc store.Document, q store.TreeQuery) bool {
	if doc.Status == store.StatusDeleted || doc.Status == store.StatusSuperseded || doc.Status == store.StatusArchived {
		return false
	}
	if !q.IncludePending && doc.Status == store.StatusPending {
		return false
	}
	if q.Level != nil && doc.Level != *q.Level {
		return false
	}
	return q.Prefix == "" || strings.HasPrefix(doc.VirtualPath, q.Prefix)
}

func matchesListQuery(doc store.Document, q store.ListQuery, now time.Time) bool {
	if !matchesListVisibility(doc, q, now) {
		return false
	}
	if q.Level != nil && doc.Level != *q.Level {
		return false
	}
	if q.Status != nil && doc.Status != *q.Status {
		return false
	}
	return matchesMetadata(doc.Metadata, q.Filters)
}

func matchesListVisibility(doc store.Document, q store.ListQuery, now time.Time) bool {
	if doc.Status == store.StatusDeleted {
		return false
	}
	hidden := doc.Status == store.StatusSuperseded || doc.Status == store.StatusArchived || doc.Status == store.StatusCompacted
	if !q.IncludeHidden && hidden {
		return false
	}
	if !q.IncludePending && doc.Status == store.StatusPending {
		return false
	}
	return q.IncludeExpired || !isExpired(doc, now)
}

func matchesMetadata(meta, filter map[string]any) bool {
	for k, want := range filter {
		got, ok := meta[k]
		if !ok || fmt.Sprintf("%v", got) != fmt.Sprintf("%v", want) {
			return false
		}
	}
	return true
}

func isExpired(doc store.Document, now time.Time) bool {
	return doc.ExpiresAt != nil && !doc.ExpiresAt.After(now)
}
