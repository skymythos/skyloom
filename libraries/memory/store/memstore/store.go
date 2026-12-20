// Package memstore 提供可插拔 Store SPI 的纯 Go 并发安全内存驱动，用于单元测试与契约基准。
package memstore

import (
	"context"
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func init() {
	store.Register("memstore", func(_ context.Context, _ map[string]any) (store.Store, error) {
		return New(), nil
	})
}

// MemStore 实现完整 Store SPI 及全部可选能力接口的内存参考驱动。
type MemStore struct {
	mu         sync.RWMutex
	docs       map[string]store.Document
	versions   map[string][]store.VersionEntry
	deliveries map[string]store.DeliveryReceipt
	recent     map[string][]store.RecentMessage
	access     map[string]time.Time
	clock      func() time.Time
}

// New 创建一个新的内存记忆存储实例。
func New() *MemStore {
	return &MemStore{
		docs:       map[string]store.Document{},
		versions:   map[string][]store.VersionEntry{},
		deliveries: map[string]store.DeliveryReceipt{},
		recent:     map[string][]store.RecentMessage{},
		access:     map[string]time.Time{},
		clock:      func() time.Time { return time.Now().UTC() },
	}
}

// Name 返回存储驱动名称。
func (m *MemStore) Name() string { return "memstore" }

// Health 检查内存存储是否可用。
func (m *MemStore) Health(context.Context) error { return nil }

// Close 释放驱动资源。
func (m *MemStore) Close() error { return nil }

// GetByID 按作用域和主键读取单篇记忆文档。
func (m *MemStore) GetByID(_ context.Context, scope store.Scope, id string) (store.Document, error) {
	if !scope.Valid() || id == "" {
		return store.Document{}, store.ErrInvalid
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	doc, ok := m.docs[id]
	if !ok || doc.Status == store.StatusDeleted {
		return store.Document{}, store.ErrNotFound
	}
	if !sameScope(doc.Scope, scope) {
		return store.Document{}, store.ErrForbidden
	}
	return m.hydrateAccess(cloneDoc(doc)), nil
}

// GetByPath 按作用域和虚拟路径读取当前主干或唯一匹配记忆文档。
func (m *MemStore) GetByPath(_ context.Context, scope store.Scope, virtualPath string) (store.Document, error) {
	if !scope.Valid() || virtualPath == "" {
		return store.Document{}, store.ErrInvalid
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var fallback *store.Document
	for _, doc := range m.docs {
		if !matchesActivePath(doc, scope, virtualPath) {
			continue
		}
		if isCanonical(doc) {
			return m.hydrateAccess(cloneDoc(doc)), nil
		}
		if fallback == nil {
			cp := cloneDoc(doc)
			fallback = &cp
		}
	}
	if fallback != nil {
		return m.hydrateAccess(*fallback), nil
	}
	return store.Document{}, store.ErrNotFound
}

func matchesActivePath(doc store.Document, scope store.Scope, virtualPath string) bool {
	if !sameScope(doc.Scope, scope) || doc.VirtualPath != virtualPath {
		return false
	}
	return doc.Status != store.StatusDeleted && doc.Status != store.StatusSuperseded && doc.Status != store.StatusArchived
}

// GetByAgent 按 owner、agent、kind 与文档 ID 读取员工或自动化文档。
func (m *MemStore) GetByAgent(_ context.Context, owner, agent, kind, id string) (store.Document, error) {
	if owner == "" || kind == "" || id == "" {
		return store.Document{}, store.ErrInvalid
	}
	if agent == "" {
		agent = "root"
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	doc, ok := m.docs[id]
	if !ok || doc.Status == store.StatusDeleted {
		return store.Document{}, store.ErrNotFound
	}
	norm := doc.Scope.Normalize()
	if norm.Owner != owner || norm.Agent != agent || norm.Kind != kind {
		return store.Document{}, store.ErrForbidden
	}
	return m.hydrateAccess(cloneDoc(doc)), nil
}

// ListTree 列出指定作用域下的虚拟文档树节点。
func (m *MemStore) ListTree(_ context.Context, scope store.Scope, q store.TreeQuery) ([]store.TreeNode, error) {
	if !scope.Valid() {
		return nil, store.ErrInvalid
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var nodes []store.TreeNode
	for _, doc := range m.docs {
		if !sameScope(doc.Scope, scope) || !matchesTreeQuery(doc, q) {
			continue
		}
		nodes = append(nodes, store.TreeNode{
			DocID:       doc.ID,
			Level:       doc.Level,
			VirtualPath: doc.VirtualPath,
			Title:       doc.Title,
			Summary:     doc.Summary,
			Type:        doc.Type,
			Status:      doc.Status,
			ReviewState: doc.ReviewState,
			Enabled:     doc.Enabled,
			Pinned:      doc.Pinned,
			Revision:    doc.Revision,
			UpdatedAt:   doc.UpdatedAt,
		})
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Level != nodes[j].Level {
			return nodes[i].Level < nodes[j].Level
		}
		return nodes[i].VirtualPath < nodes[j].VirtualPath
	})
	return nodes, nil
}

// ListPage 按 UUID keyset 游标分页读取指定作用域文档。
func (m *MemStore) ListPage(_ context.Context, scope store.Scope, q store.ListQuery) (store.ResultPage[store.Document], error) {
	if !scope.Valid() {
		return store.ResultPage[store.Document]{}, store.ErrInvalid
	}
	return m.listMatchedPage(q, func(doc store.Document) bool { return sameScope(doc.Scope, scope) })
}

// ListAgentPage 按 owner、agent 与 kind 跨项目分页读取文档。
func (m *MemStore) ListAgentPage(_ context.Context, owner, agent, kind string, q store.ListQuery) (store.ResultPage[store.Document], error) {
	if owner == "" || kind == "" {
		return store.ResultPage[store.Document]{}, store.ErrInvalid
	}
	if agent == "" {
		agent = "root"
	}
	return m.listMatchedPage(q, func(doc store.Document) bool {
		n := doc.Scope.Normalize()
		return n.Owner == owner && n.Agent == agent && n.Kind == kind
	})
}

func (m *MemStore) listMatchedPage(q store.ListQuery, scopeMatch func(store.Document) bool) (store.ResultPage[store.Document], error) {
	size := q.Size
	if size == 0 {
		size = store.DefaultListPageSize
	}
	if size < 1 || size > store.DefaultListPageSize {
		return store.ResultPage[store.Document]{}, store.ErrInvalid
	}
	now := m.clock()
	m.mu.RLock()
	defer m.mu.RUnlock()
	var matched []store.Document
	for _, doc := range m.docs {
		if doc.ID <= q.Cursor || !scopeMatch(doc) || !matchesListQuery(doc, q, now) {
			continue
		}
		matched = append(matched, m.hydrateAccess(cloneDoc(doc)))
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].ID < matched[j].ID })
	var next string
	if len(matched) > size {
		matched = matched[:size]
		next = matched[size-1].ID
	}
	if matched == nil {
		matched = []store.Document{}
	}
	return store.ResultPage[store.Document]{Items: matched, NextCursor: next}, nil
}

// HistoryPage 分页读取单篇文档的版本审计记录。
func (m *MemStore) HistoryPage(_ context.Context, scope store.Scope, id, cursor string, size int) (store.ResultPage[store.VersionEntry], error) {
	size, err := normalizeHistorySize(scope, id, size)
	if err != nil {
		return store.ResultPage[store.VersionEntry]{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	doc, ok := m.docs[id]
	if !ok {
		return store.ResultPage[store.VersionEntry]{}, store.ErrNotFound
	}
	if !sameScope(doc.Scope, scope) {
		return store.ResultPage[store.VersionEntry]{}, store.ErrForbidden
	}
	return sliceVersionPage(m.versions[id], cursor, size)
}

func normalizeHistorySize(scope store.Scope, id string, size int) (int, error) {
	if !scope.Valid() || id == "" {
		return 0, store.ErrInvalid
	}
	if size == 0 {
		return 16, nil
	}
	if size < 1 || size > 32 {
		return 0, store.ErrInvalid
	}
	return size, nil
}

func sliceVersionPage(rows []store.VersionEntry, cursor string, size int) (store.ResultPage[store.VersionEntry], error) {
	start := parseIntCursor(cursor)
	if start < 0 || start > len(rows) {
		return store.ResultPage[store.VersionEntry]{}, store.ErrInvalid
	}
	end := min(start+size, len(rows))
	items := make([]store.VersionEntry, 0, end-start)
	for _, v := range rows[start:end] {
		items = append(items, cloneVersion(v))
	}
	next := ""
	if end < len(rows) {
		next = intToStr(end)
	}
	return store.ResultPage[store.VersionEntry]{Items: items, NextCursor: next}, nil
}

func (m *MemStore) hydrateAccess(doc store.Document) store.Document {
	if at, ok := m.access[doc.ID]; ok {
		cp := at
		doc.LastRecalledAt = &cp
	}
	return doc
}

func sameScope(a, b store.Scope) bool {
	return a.Normalize() == b.Normalize()
}

func isCanonical(doc store.Document) bool {
	return doc.Status == store.StatusActive && (doc.ReviewState == store.ReviewNone || doc.ReviewState == store.ReviewApproved)
}

func cloneDoc(doc store.Document) store.Document {
	if doc.Metadata != nil {
		doc.Metadata = maps.Clone(doc.Metadata)
	}
	if doc.SourceRef != nil {
		doc.SourceRef = maps.Clone(doc.SourceRef)
	}
	if doc.StructuredPayload != nil {
		doc.StructuredPayload = maps.Clone(doc.StructuredPayload)
	}
	return doc
}

func cloneVersion(v store.VersionEntry) store.VersionEntry {
	if v.Snapshot != nil {
		v.Snapshot = maps.Clone(v.Snapshot)
	}
	return v
}
