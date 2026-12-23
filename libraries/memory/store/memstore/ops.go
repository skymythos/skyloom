package memstore

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
)

// Upsert 执行单文档 CAS 写入并追加版本记录。
func (m *MemStore) Upsert(_ context.Context, cmd store.UpsertCommand) (store.Document, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.upsertLocked(cmd)
}

func (m *MemStore) upsertLocked(cmd store.UpsertCommand) (store.Document, error) {
	doc, cleanPath, err := m.normalizeUpsertInput(cmd)
	if err != nil {
		return store.Document{}, err
	}
	doc.Scope, doc.VirtualPath = cmd.Scope.Normalize(), cleanPath
	now := m.clock()
	existing, hasExisting, err := m.verifyUpsertTargetLocked(doc.Scope, doc.ID, cmd.ExpectedRevision)
	if err != nil {
		return store.Document{}, err
	}
	doc = prepareDocument(doc, existing, hasExisting, now)
	if err := m.checkCanonicalPathLocked(doc); err != nil {
		return store.Document{}, err
	}
	m.docs[doc.ID] = cloneDoc(doc)
	event, oldBody := resolveUpsertVersionMeta(cmd.Event, existing, hasExisting)
	m.appendVersionLocked(doc, event, oldBody, cmd.Actor, cmd.Reason, now)
	return m.hydrateAccess(cloneDoc(doc)), nil
}

func (m *MemStore) normalizeUpsertInput(cmd store.UpsertCommand) (store.Document, string, error) {
	if !cmd.Scope.Valid() || strings.TrimSpace(cmd.Document.BodyMarkdown) == "" {
		return store.Document{}, "", store.ErrInvalid
	}
	cleanPath, err := store.ValidateVirtualPath(cmd.Document.Level, cmd.Document.VirtualPath)
	if err != nil {
		return store.Document{}, "", err
	}
	return cmd.Document, cleanPath, nil
}

func (m *MemStore) verifyUpsertTargetLocked(scope store.Scope, id string, expected uint64) (store.Document, bool, error) {
	existing, hasExisting := m.findForUpsertLocked(id)
	if hasExisting && !sameScope(existing.Scope, scope) {
		return store.Document{}, false, store.ErrForbidden
	}
	if err := validateUpsertCAS(existing, hasExisting, expected); err != nil {
		return store.Document{}, false, err
	}
	return existing, hasExisting, nil
}

func resolveUpsertVersionMeta(event string, existing store.Document, hasExisting bool) (string, string) {
	if event != "" {
		if hasExisting {
			return event, existing.BodyMarkdown
		}
		return event, ""
	}
	if hasExisting {
		return "UPDATE", existing.BodyMarkdown
	}
	return "ADD", ""
}

func (m *MemStore) findForUpsertLocked(id string) (store.Document, bool) {
	if id == "" {
		return store.Document{}, false
	}
	doc, ok := m.docs[id]
	if !ok || doc.Status == store.StatusDeleted {
		return store.Document{}, false
	}
	return doc, true
}

func validateUpsertCAS(existing store.Document, hasExisting bool, expected uint64) error {
	if !hasExisting {
		if expected != 0 {
			return store.ErrNotFound
		}
		return nil
	}
	if existing.Revision != expected {
		return store.ErrConflict
	}
	return nil
}

func prepareDocument(doc, existing store.Document, hasExisting bool, now time.Time) store.Document {
	if doc.ID == "" {
		doc.ID = uuid.NewString()
	}
	if doc.Status == "" {
		doc.Status = store.StatusActive
	}
	if doc.Type == "" {
		doc.Type = store.TypeFact
	}
	if doc.TrustTier == "" {
		doc.TrustTier = store.TrustOwnerSession
	}
	if hasExisting {
		doc.CreatedAt = existing.CreatedAt
		doc.Revision = existing.Revision + 1
	} else {
		doc.CreatedAt = now
		doc.Revision = 1
	}
	doc.UpdatedAt = now
	if doc.Type == store.TypeMethod {
		doc.StructuredPayload = store.DeriveMethodPayload(doc.BodyMarkdown)
	}
	doc.HeadTokens = store.BuildTokens(doc.Title + " " + doc.Summary + " " + doc.VirtualPath)
	doc.BodyTokens = store.BuildTokens(doc.BodyMarkdown)
	return doc
}

func (m *MemStore) checkCanonicalPathLocked(doc store.Document) error {
	if !isCanonical(doc) {
		return nil
	}
	for _, other := range m.docs {
		if other.ID == doc.ID || !sameScope(other.Scope, doc.Scope) || other.VirtualPath != doc.VirtualPath {
			continue
		}
		if isCanonical(other) {
			return store.ErrConflict
		}
	}
	return nil
}

// Delete 执行逻辑删除并校验乐观锁版本。
func (m *MemStore) Delete(_ context.Context, scope store.Scope, id string, expectedRevision uint64, actor store.Actor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.deleteLocked(scope, id, expectedRevision, actor)
}

func (m *MemStore) deleteLocked(scope store.Scope, id string, expectedRevision uint64, actor store.Actor) error {
	if !scope.Valid() || id == "" {
		return store.ErrInvalid
	}
	doc, ok := m.docs[id]
	if !ok || doc.Status == store.StatusDeleted {
		return store.ErrNotFound
	}
	if !sameScope(doc.Scope, scope) {
		return store.ErrForbidden
	}
	if doc.Revision != expectedRevision {
		return store.ErrConflict
	}
	now := m.clock()
	oldBody := doc.BodyMarkdown
	doc.Status = store.StatusDeleted
	doc.Revision++
	doc.UpdatedAt = now
	m.docs[id] = doc
	m.appendVersionLocked(doc, "DELETE", oldBody, actor, "deleted", now)
	return nil
}

// PurgeScope 物理清除作用域内文档，并清理跨文档引用指针避免悬空错误。
func (m *MemStore) PurgeScope(_ context.Context, scope store.Scope, _ store.Actor) error {
	if !scope.Valid() {
		return store.ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	purged := map[string]bool{}
	for id, doc := range m.docs {
		if !sameScope(doc.Scope, scope) {
			continue
		}
		purged[id] = true
		delete(m.docs, id)
		delete(m.versions, id)
		delete(m.access, id)
	}
	for id, doc := range m.docs {
		changed := false
		if purged[doc.TargetDocID] {
			doc.TargetDocID = ""
			changed = true
		}
		if purged[doc.SupersededBy] {
			doc.SupersededBy = ""
			changed = true
		}
		if purged[doc.CompactedInto] {
			doc.CompactedInto = ""
			changed = true
		}
		if changed {
			m.docs[id] = doc
		}
	}
	return nil
}

// CommitBatch 在单把锁内原子提交全部更新、替代链接、L2 沉淀标记与交付回执。
func (m *MemStore) CommitBatch(_ context.Context, batch store.BatchCommit) (store.BatchResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	snapshotDocs := mapsCloneDocs(m.docs)
	snapshotVers := mapsCloneVersions(m.versions)
	out, err := m.applyBatchLocked(batch)
	if err != nil {
		m.docs = snapshotDocs
		m.versions = snapshotVers
		return store.BatchResult{}, err
	}
	return out, nil
}

func (m *MemStore) applyBatchLocked(batch store.BatchCommit) (store.BatchResult, error) {
	if batch.Delivery != nil {
		if prior, ok := m.deliveries[batch.Delivery.DeliveryKey]; ok {
			if prior.Fingerprint != batch.Delivery.Fingerprint {
				return store.BatchResult{}, store.ErrConflict
			}
			return m.replayDeliveryDocsLocked(batch.Scope, prior.DocIDs), nil
		}
	}
	docs := make([]store.Document, 0, len(batch.Upserts))
	for _, cmd := range batch.Upserts {
		saved, err := m.upsertLocked(cmd)
		if err != nil {
			return store.BatchResult{}, err
		}
		docs = append(docs, saved)
	}
	for _, del := range batch.Deletes {
		if err := m.deleteLocked(del.Scope, del.ID, del.ExpectedRevision, del.Actor); err != nil {
			return store.BatchResult{}, err
		}
	}
	if err := m.applyLinksLocked(batch); err != nil {
		return store.BatchResult{}, err
	}
	if batch.Delivery != nil {
		now := m.clock()
		receipt := *batch.Delivery
		receipt.Revision = 1
		receipt.CreatedAt, receipt.UpdatedAt = now, now
		receipt.DocIDs = slices.Clone(receipt.DocIDs)
		m.deliveries[receipt.DeliveryKey] = receipt
	}
	return store.BatchResult{Documents: docs}, nil
}

func (m *MemStore) applyLinksLocked(batch store.BatchCommit) error {
	now := m.clock()
	for _, link := range batch.Supersedes {
		doc, ok := m.docs[link.OldDocID]
		if !ok || doc.Status == store.StatusDeleted {
			return store.ErrNotFound
		}
		if doc.Revision != link.ExpectedRevision {
			return store.ErrConflict
		}
		oldBody := doc.BodyMarkdown
		doc.Status = store.StatusSuperseded
		doc.SupersededBy = link.NewDocID
		doc.Revision++
		doc.UpdatedAt = now
		m.docs[doc.ID] = doc
		m.appendVersionLocked(doc, "SUPERSEDE", oldBody, batch.Actor, batch.Reason, now)
	}
	for _, link := range batch.MarkCompacted {
		doc, ok := m.docs[link.EpisodeDocID]
		if !ok || doc.Status == store.StatusDeleted {
			return store.ErrNotFound
		}
		oldBody := doc.BodyMarkdown
		doc.Status = store.StatusCompacted
		doc.CompactedInto = link.TargetDocID
		cp := now
		doc.CompactedAt = &cp
		doc.Revision++
		doc.UpdatedAt = now
		m.docs[doc.ID] = doc
		m.appendVersionLocked(doc, "COMPACT", oldBody, batch.Actor, batch.Reason, now)
	}
	return nil
}

func (m *MemStore) replayDeliveryDocsLocked(scope store.Scope, ids []string) store.BatchResult {
	docs := make([]store.Document, 0, len(ids))
	for _, id := range ids {
		doc, ok := m.docs[id]
		if !ok || doc.Status == store.StatusDeleted || !sameScope(doc.Scope, scope) {
			continue
		}
		docs = append(docs, m.hydrateAccess(cloneDoc(doc)))
	}
	return store.BatchResult{Documents: docs}
}

// GetDelivery 按交付键读取幂等回执。
func (m *MemStore) GetDelivery(_ context.Context, key string) (*store.DeliveryReceipt, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.deliveries[key]
	if !ok {
		return nil, nil
	}
	cp := r
	cp.DocIDs = slices.Clone(r.DocIDs)
	return &cp, nil
}

// RecordDelivery 保存或更新幂等交付回执。
func (m *MemStore) RecordDelivery(_ context.Context, receipt store.DeliveryReceipt) error {
	if receipt.DeliveryKey == "" {
		return store.ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock()
	if receipt.CreatedAt.IsZero() {
		receipt.CreatedAt = now
	}
	receipt.UpdatedAt = now
	receipt.DocIDs = slices.Clone(receipt.DocIDs)
	m.deliveries[receipt.DeliveryKey] = receipt
	return nil
}

// SaveRecentMessages 追加近期消息并仅保留最近 maxKeep 条。
func (m *MemStore) SaveRecentMessages(_ context.Context, sessionScope string, msgs []store.RecentMessage, maxKeep int) error {
	if sessionScope == "" {
		return store.ErrInvalid
	}
	if maxKeep <= 0 {
		maxKeep = 10
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	combined := append(m.recent[sessionScope], msgs...)
	if len(combined) > maxKeep {
		combined = combined[len(combined)-maxKeep:]
	}
	m.recent[sessionScope] = slices.Clone(combined)
	return nil
}

// ListRecentMessages 读取对话滑窗中的近期消息。
func (m *MemStore) ListRecentMessages(_ context.Context, sessionScope string, limit int) ([]store.RecentMessage, error) {
	if limit <= 0 {
		limit = 10
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows := m.recent[sessionScope]
	if len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	return slices.Clone(rows), nil
}

// TouchRecalled 记录命中召回的文档访问时间戳。
func (m *MemStore) TouchRecalled(_ context.Context, docIDs []string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range docIDs {
		if _, ok := m.docs[id]; ok {
			m.access[id] = at
		}
	}
	return nil
}

// ArchiveStaleDocs 将长期未召回且未锁定的活跃 L1 文档归档。
func (m *MemStore) ArchiveStaleDocs(_ context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		limit = 100
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	archived := 0
	for id, doc := range m.docs {
		if archived >= limit || doc.Level != store.LevelTopic || doc.Status != store.StatusActive || doc.Pinned {
			continue
		}
		last := doc.UpdatedAt
		if at, ok := m.access[id]; ok {
			last = at
		}
		if !last.Before(before) {
			continue
		}
		oldBody := doc.BodyMarkdown
		now := m.clock()
		doc.Status = store.StatusArchived
		doc.Revision++
		doc.UpdatedAt = now
		m.docs[id] = doc
		m.appendVersionLocked(doc, "ARCHIVE", oldBody, store.Actor{ID: "system", Role: "hygiene"}, "stale 90d", now)
		archived++
	}
	return archived, nil
}

func (m *MemStore) appendVersionLocked(doc store.Document, event, oldBody string, actor store.Actor, reason string, now time.Time) {
	m.versions[doc.ID] = append(m.versions[doc.ID], store.VersionEntry{
		ID:          uuid.NewString(),
		DocID:       doc.ID,
		Revision:    doc.Revision,
		Event:       event,
		OldMarkdown: oldBody,
		NewMarkdown: doc.BodyMarkdown,
		Snapshot: map[string]any{
			"virtualPath": doc.VirtualPath,
			"level":       doc.Level,
			"status":      doc.Status,
			"reviewState": doc.ReviewState,
			"enabled":     doc.Enabled,
			"pinned":      doc.Pinned,
			"metadata":    doc.Metadata,
		},
		ActorID:   actor.ID,
		ActorRole: actor.Role,
		Reason:    reason,
		CreatedAt: now,
	})
}

func mapsCloneDocs(src map[string]store.Document) map[string]store.Document {
	out := make(map[string]store.Document, len(src))
	for k, v := range src {
		out[k] = cloneDoc(v)
	}
	return out
}

func mapsCloneVersions(src map[string][]store.VersionEntry) map[string][]store.VersionEntry {
	out := make(map[string][]store.VersionEntry, len(src))
	for k, list := range src {
		cp := make([]store.VersionEntry, len(list))
		for i, v := range list {
			cp[i] = cloneVersion(v)
		}
		out[k] = cp
	}
	return out
}

func parseIntCursor(cursor string) int {
	if cursor == "" {
		return 0
	}
	v, err := strconv.Atoi(cursor)
	if err != nil {
		return -1
	}
	return v
}

func intToStr(v int) string { return strconv.Itoa(v) }
