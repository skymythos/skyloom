package knowledgetest

import (
	"context"
	"sort"
	"time"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

func externalDocumentKey(workspaceID, projectID, provider, externalDocumentID string) string {
	return workspaceID + "\x00" + projectID + "\x00" + provider + "\x00" + externalDocumentID
}

func (r *MemoryRepository) GetExternalDocument(_ context.Context, workspaceID, projectID, provider, externalDocumentID string) (knowledge.ExternalDocumentBinding, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, exists := r.external[externalDocumentKey(workspaceID, projectID, provider, externalDocumentID)]
	if !exists {
		return knowledge.ExternalDocumentBinding{}, knowledge.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) HasExternalDocumentBinding(_ context.Context, knowledgeBaseID, backendDocumentID string) (bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, value := range r.external {
		if value.KnowledgeBaseID == knowledgeBaseID && value.BackendDocumentID == backendDocumentID {
			return true, nil
		}
	}
	return false, nil
}

func (r *MemoryRepository) SaveExternalDocument(_ context.Context, value knowledge.ExternalDocumentBinding, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := externalDocumentKey(value.WorkspaceID, value.ProjectID, value.Provider, value.ExternalDocumentID)
	current, exists := r.external[key]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return knowledge.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.external[key] = value
	return nil
}

func (r *MemoryRepository) SaveRecallEvidence(_ context.Context, value knowledge.RecallEvidence) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.recallEvidence[value.ID]; exists {
		return knowledge.ErrConflict
	}
	value.AuthorizedKBs = append([]string(nil), value.AuthorizedKBs...)
	value.IndexVersions = append([]string(nil), value.IndexVersions...)
	value.Hits = append([]knowledge.RecallEvidenceHit(nil), value.Hits...)
	r.recallEvidence[value.ID] = value
	return nil
}

func (r *MemoryRepository) SaveOrganizationRuntime(_ context.Context, value knowledge.OrganizationRuntimeBinding, credential knowledge.RuntimeCredential, expected uint64) (knowledge.OrganizationRuntimeBinding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.runtimes[value.OrganizationID]
	if !exists && expected != 0 {
		return knowledge.OrganizationRuntimeBinding{}, knowledge.ErrRevisionConflict
	}
	if exists && current.binding.Revision != expected {
		return knowledge.OrganizationRuntimeBinding{}, knowledge.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.runtimes[value.OrganizationID] = runtimeRecord{binding: value, credential: credential}
	return value, nil
}

func (r *MemoryRepository) GetOrganizationRuntime(_ context.Context, organizationID string) (knowledge.OrganizationRuntimeBinding, knowledge.RuntimeCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.runtimes[organizationID]
	if !ok {
		return knowledge.OrganizationRuntimeBinding{}, knowledge.RuntimeCredential{}, knowledge.ErrNotFound
	}
	return value.binding, value.credential, nil
}

func (r *MemoryRepository) ListOrganizationRuntimes(_ context.Context) ([]knowledge.OrganizationRuntimeBinding, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]knowledge.OrganizationRuntimeBinding, 0, len(r.runtimes))
	for _, value := range r.runtimes {
		values = append(values, value.binding)
	}
	sort.Slice(values, func(i, j int) bool { return values[i].OrganizationID < values[j].OrganizationID })
	return values, nil
}

func (r *MemoryRepository) SavePlatformModel(_ context.Context, value knowledge.PlatformModel, expected uint64) (knowledge.PlatformModel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.platformModels[value.ID]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return knowledge.PlatformModel{}, knowledge.ErrRevisionConflict
	}
	if value.Default {
		for id, other := range r.platformModels {
			if other.Type != value.Type || !other.Default || id == value.ID {
				continue
			}
			other.Default = false
			other.Revision++
			r.platformModels[id] = other
		}
	}
	value.Revision = expected + 1
	r.platformModels[value.ID] = value
	return value, nil
}
func (r *MemoryRepository) GetPlatformModel(_ context.Context, id string) (knowledge.PlatformModel, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.platformModels[id]
	if !ok {
		return knowledge.PlatformModel{}, knowledge.ErrNotFound
	}
	return value, nil
}
func (r *MemoryRepository) ListPlatformModels(_ context.Context) ([]knowledge.PlatformModel, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]knowledge.PlatformModel, 0, len(r.platformModels))
	for _, value := range r.platformModels {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].Type != values[j].Type {
			return values[i].Type < values[j].Type
		}
		return values[i].DisplayName < values[j].DisplayName
	})
	return values, nil
}

func (r *MemoryRepository) CreateKnowledgeBase(_ context.Context, value knowledge.KnowledgeBase) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.bases[value.ID]; exists {
		return knowledge.ErrConflict
	}
	r.bases[value.ID] = cloneKnowledgeBase(value)
	return nil
}

func (r *MemoryRepository) GetKnowledgeBase(_ context.Context, id string) (knowledge.KnowledgeBase, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.bases[id]
	if !ok {
		return knowledge.KnowledgeBase{}, knowledge.ErrNotFound
	}
	return cloneKnowledgeBase(value), nil
}

func (r *MemoryRepository) ListKnowledgeBases(_ context.Context) ([]knowledge.KnowledgeBase, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]knowledge.KnowledgeBase, 0, len(r.bases))
	for _, value := range r.bases {
		values = append(values, cloneKnowledgeBase(value))
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].UpdatedAt.Equal(values[j].UpdatedAt) {
			return values[i].ID < values[j].ID
		}
		return values[i].UpdatedAt.After(values[j].UpdatedAt)
	})
	return values, nil
}

func (r *MemoryRepository) UpdateKnowledgeBase(_ context.Context, value knowledge.KnowledgeBase, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.bases[value.ID]
	if !ok {
		return knowledge.ErrNotFound
	}
	if current.Revision != expected {
		return knowledge.ErrRevisionConflict
	}
	value.Embedding = current.Embedding
	value.CreatedBy, value.CreatedAt = current.CreatedBy, current.CreatedAt
	value.Revision = expected + 1
	r.bases[value.ID] = cloneKnowledgeBase(value)
	return nil
}

func (r *MemoryRepository) CreateRelease(_ context.Context, value knowledge.Release) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.releases[value.ID]; exists {
		return knowledge.ErrConflict
	}
	r.releases[value.ID] = value
	return nil
}

func (r *MemoryRepository) GetRelease(_ context.Context, id string) (knowledge.Release, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.releases[id]
	if !ok {
		return knowledge.Release{}, knowledge.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) ListReleases(_ context.Context, knowledgeBaseID string) ([]knowledge.Release, error) {
	return collectSortedLocked(r, r.releases, func(v knowledge.Release) bool {
		return v.KnowledgeBaseID == knowledgeBaseID
	}, func(a, b knowledge.Release) bool { return a.CreatedAt.After(b.CreatedAt) }), nil
}

func (r *MemoryRepository) UpdateRelease(_ context.Context, value knowledge.Release) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.releases[value.ID]; !ok {
		return knowledge.ErrNotFound
	}
	r.releases[value.ID] = value
	return nil
}

func (r *MemoryRepository) PromoteRelease(_ context.Context, release knowledge.Release, base knowledge.KnowledgeBase, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.releases[release.ID]; !ok {
		return knowledge.ErrNotFound
	}
	current, ok := r.bases[base.ID]
	if !ok {
		return knowledge.ErrNotFound
	}
	if current.Revision != expected {
		return knowledge.ErrRevisionConflict
	}
	base.CreatedBy, base.CreatedAt = current.CreatedBy, current.CreatedAt
	base.Revision = expected + 1
	r.releases[release.ID] = release
	r.bases[base.ID] = base
	return nil
}

func (r *MemoryRepository) SaveGrant(_ context.Context, value knowledge.Grant) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, grant := range r.grants {
		if grant.KnowledgeBaseID == value.KnowledgeBaseID && grant.GranteeType == value.GranteeType && grant.WorkspaceID == value.WorkspaceID && grant.Active() {
			if id == value.ID {
				r.grants[id] = value
				return nil
			}
			return knowledge.ErrConflict
		}
	}
	r.grants[value.ID] = value
	return nil
}

func (r *MemoryRepository) ListGrants(_ context.Context, knowledgeBaseID string) ([]knowledge.Grant, error) {
	return collectSortedLocked(r, r.grants, func(v knowledge.Grant) bool {
		return v.KnowledgeBaseID == knowledgeBaseID
	}, func(a, b knowledge.Grant) bool { return a.GrantedAt.After(b.GrantedAt) }), nil
}

func (r *MemoryRepository) RevokeGrant(_ context.Context, id, revokedBy string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.grants[id]
	if !ok || !value.Active() {
		return knowledge.ErrNotFound
	}
	value.RevokedBy = revokedBy
	value.RevokedAt = &at
	r.grants[id] = value
	return nil
}

func (r *MemoryRepository) SaveTombstone(_ context.Context, value knowledge.Tombstone) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if current, exists := r.tombstones[value.KnowledgeBaseID]; exists {
		if current.OwnerWorkspaceID == value.OwnerWorkspaceID && current.Name == value.Name && current.PurgedBy == value.PurgedBy {
			return nil
		}
		return knowledge.ErrConflict
	}
	r.tombstones[value.KnowledgeBaseID] = value
	return nil
}

// SetDocumentSourceBytes 只回填相同原文快照的未知大小，不改变业务版本或更新时间。
func (r *MemoryRepository) SetDocumentSourceBytes(ctx context.Context, document knowledge.Document, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if size < 0 {
		return knowledge.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.documents[document.ID]
	if !ok || current.SourceBytes != nil || current.DraftRevision != document.DraftRevision || current.DraftSource.ObjectKey != document.DraftSource.ObjectKey || current.DraftSource.SHA256 != document.DraftSource.SHA256 {
		return nil
	}
	current.SourceBytes = &size
	r.documents[document.ID] = current
	return nil
}

// ListCurrentDocumentRevisions 批量投影当前发布版本和待处理版本，避免文章逐行查询。
func (r *MemoryRepository) ListCurrentDocumentRevisions(ctx context.Context, baseID string) (map[string]knowledge.DocumentRevision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := map[string]knowledge.DocumentRevision{}
	for _, document := range r.documents {
		if document.KnowledgeBaseID != baseID || document.ArchivedAt != nil {
			continue
		}
		for _, id := range []string{document.PublishedRevisionID, document.PendingPublishedRevisionID} {
			if revision, exists := r.documentRevisions[id]; exists {
				values[id] = revision
			}
		}
	}
	return values, nil
}

func cloneKnowledgeBase(value knowledge.KnowledgeBase) knowledge.KnowledgeBase {
	if value.Embedding != nil {
		binding := *value.Embedding
		value.Embedding = &binding
	}
	return value
}
