package knowledgesynctest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

type MemoryRepository struct {
	mu           sync.RWMutex
	writeLocks   sync.Map
	capabilities map[string]documentsync.Capability
	importTokens map[string]documentsync.ImportToken
	roots        map[string]documentsync.SourceRoot
	documents    map[string]documentsync.SourceDocument
	documentKeys map[string]string
	memberships  map[string]documentsync.SourceMembership
	runs         map[string][]documentsync.SyncRun
	leases       map[string]documentsync.Lease
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		importTokens: map[string]documentsync.ImportToken{},
		capabilities: map[string]documentsync.Capability{},
		roots:        map[string]documentsync.SourceRoot{},
		documents:    map[string]documentsync.SourceDocument{},
		documentKeys: map[string]string{},
		memberships:  map[string]documentsync.SourceMembership{},
		runs:         map[string][]documentsync.SyncRun{},
		leases:       map[string]documentsync.Lease{},
	}
}

func (r *MemoryRepository) GetRoot(_ context.Context, id string) (documentsync.SourceRoot, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.roots[id]
	if !ok {
		return documentsync.SourceRoot{}, documentsync.ErrNotFound
	}
	return cloneRoot(value), nil
}

func (r *MemoryRepository) ListRoots(context.Context) ([]documentsync.SourceRoot, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]documentsync.SourceRoot, 0, len(r.roots))
	for _, value := range r.roots {
		values = append(values, cloneRoot(value))
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values, nil
}

func (r *MemoryRepository) SaveRoot(ctx context.Context, value documentsync.SourceRoot, expected uint64) (result documentsync.SourceRoot, err error) {
	err = r.WithRootWrite(ctx, value.ID, func(context.Context) error {
		var saveErr error
		result, saveErr = r.saveRoot(value, expected)
		return saveErr
	})
	return
}

func (r *MemoryRepository) saveRoot(value documentsync.SourceRoot, expected uint64) (documentsync.SourceRoot, error) {
	if value.Status == "" {
		value.Status = documentsync.RootActive
	}
	if err := value.Validate(); err != nil {
		return documentsync.SourceRoot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.roots[value.ID]
	if !ok && expected != 0 || ok && current.Revision != expected {
		return documentsync.SourceRoot{}, documentsync.ErrRevision
	}
	if err := r.uniqueLegacyRoot(value); err != nil {
		return documentsync.SourceRoot{}, err
	}
	value.Revision = expected + 1
	r.roots[value.ID] = cloneRoot(value)
	return cloneRoot(value), nil
}

func (r *MemoryRepository) FindDocument(_ context.Context, connectionID, projectID, externalID string) (documentsync.SourceDocument, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.documentKeys[documentKey(connectionID, projectID, externalID)]
	if !ok {
		return documentsync.SourceDocument{}, documentsync.ErrNotFound
	}
	return r.documents[id], nil
}

func (r *MemoryRepository) ListDocuments(_ context.Context, rootID string) ([]documentsync.SourceDocument, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []documentsync.SourceDocument{}
	for _, membership := range r.memberships {
		if membership.RootID != rootID {
			continue
		}
		if value, ok := r.documents[membership.DocumentID]; ok && currentDocumentForRoot(value, r.roots[rootID]) {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values, nil
}

func (r *MemoryRepository) ListRootMemberships(_ context.Context, rootID string) ([]documentsync.SourceMembership, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []documentsync.SourceMembership{}
	for _, value := range r.memberships {
		if value.RootID == rootID && currentDocumentForRoot(r.documents[value.DocumentID], r.roots[rootID]) {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].DocumentID < values[j].DocumentID })
	return values, nil
}

func (r *MemoryRepository) ListDocumentMemberships(_ context.Context, documentID string) ([]documentsync.SourceMembership, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []documentsync.SourceMembership{}
	for _, value := range r.memberships {
		if value.DocumentID == documentID {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].RootID < values[j].RootID })
	return values, nil
}

func (r *MemoryRepository) Commit(ctx context.Context, request documentsync.CommitRequest) (result documentsync.SourceRoot, err error) {
	err = r.WithRootWrite(ctx, request.Root.ID, func(context.Context) error {
		var commitErr error
		result, commitErr = r.commit(request)
		return commitErr
	})
	return result, err
}

func (r *MemoryRepository) commit(request documentsync.CommitRequest) (documentsync.SourceRoot, error) {
	if err := validateCommit(request); err != nil {
		return documentsync.SourceRoot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.roots[request.Root.ID]
	if !ok {
		return documentsync.SourceRoot{}, documentsync.ErrNotFound
	}
	if current.Revision != request.Expected {
		return documentsync.SourceRoot{}, documentsync.ErrRevision
	}
	lease, ok := r.leases[request.Root.ID]
	if !ok || lease.Token != request.Lease.Token || lease.Owner != request.Lease.Owner {
		return documentsync.SourceRoot{}, documentsync.ErrLeaseLost
	}
	if err := r.validateDocumentIdentities(request.Documents); err != nil {
		return documentsync.SourceRoot{}, err
	}
	request.Root.Revision = request.Expected + 1
	r.roots[request.Root.ID] = cloneRoot(request.Root)
	for _, value := range request.Documents {
		r.documents[value.ID] = value
		r.documentKeys[documentKey(value.ConnectionID, docTargetScope(value), value.ExternalDocumentID)] = value.ID
	}
	for _, value := range request.Memberships {
		r.memberships[membershipKey(value.RootID, value.DocumentID)] = value
	}
	r.storeRun(request.Run)
	return cloneRoot(request.Root), nil
}

func (r *MemoryRepository) ListRuns(_ context.Context, rootID string) ([]documentsync.SyncRun, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]documentsync.SyncRun, len(r.runs[rootID]))
	for index := range values {
		values[index] = cloneRun(r.runs[rootID][index])
	}
	return values, nil
}

func (r *MemoryRepository) AcquireLease(_ context.Context, rootID, owner string, now time.Time, duration time.Duration) (documentsync.Lease, error) {
	if blank(rootID) || blank(owner) || duration <= 0 || now.IsZero() {
		return documentsync.Lease{}, documentsync.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.roots[rootID]; !ok {
		return documentsync.Lease{}, documentsync.ErrNotFound
	}
	if current, ok := r.leases[rootID]; ok && current.ExpiresAt.After(now) {
		return documentsync.Lease{}, documentsync.ErrLeaseHeld
	}
	lease := documentsync.Lease{RootID: rootID, Owner: owner, Token: randomID("lease"), ExpiresAt: now.UTC().Add(duration)}
	r.leases[rootID] = lease
	return lease, nil
}

func (r *MemoryRepository) RenewLease(_ context.Context, lease documentsync.Lease, now time.Time, duration time.Duration) (documentsync.Lease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.leases[lease.RootID]
	if !ok || current.Token != lease.Token || current.Owner != lease.Owner || !current.ExpiresAt.After(now) {
		return documentsync.Lease{}, documentsync.ErrLeaseLost
	}
	current.ExpiresAt = now.UTC().Add(duration)
	r.leases[lease.RootID] = current
	return current, nil
}

func (r *MemoryRepository) ReleaseLease(_ context.Context, lease documentsync.Lease) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.leases[lease.RootID]
	if !ok || current.Token != lease.Token || current.Owner != lease.Owner {
		return documentsync.ErrLeaseLost
	}
	delete(r.leases, lease.RootID)
	return nil
}

func (r *MemoryRepository) uniqueLegacyRoot(value documentsync.SourceRoot) error {
	if value.Task != nil {
		return nil
	}
	for otherID, other := range r.roots {
		if other.Task != nil || otherID == value.ID {
			continue
		}
		if other.ConnectionID == value.ConnectionID && other.ProjectID == value.ProjectID && other.ExternalRootID == value.ExternalRootID {
			return documentsync.ErrRevision
		}
	}
	return nil
}

func (r *MemoryRepository) validateDocumentIdentities(documents []documentsync.SourceDocument) error {
	for _, value := range documents {
		key := documentKey(value.ConnectionID, docTargetScope(value), value.ExternalDocumentID)
		if existing, ok := r.documents[value.ID]; ok && (documentKey(existing.ConnectionID, docTargetScope(existing), existing.ExternalDocumentID) != key || existing.Provider != value.Provider) {
			return documentsync.ErrInvalid
		}
		if existingID, exists := r.documentKeys[key]; exists && existingID != value.ID {
			return documentsync.ErrInvalid
		}
	}
	return nil
}

func (r *MemoryRepository) storeRun(run documentsync.SyncRun) {
	for index, previous := range r.runs[run.RootID] {
		if previous.ID == run.ID {
			r.runs[run.RootID][index] = cloneRun(run)
			return
		}
	}
	r.runs[run.RootID] = append(r.runs[run.RootID], cloneRun(run))
}

func validSyncRunDates(run documentsync.SyncRun) bool {
	if run.StartedAt.IsZero() {
		return false
	}
	if run.Status == documentsync.RunRunning {
		return run.FinishedAt.IsZero()
	}
	return !run.FinishedAt.IsZero() && !run.FinishedAt.Before(run.StartedAt)
}

func validateCommitRun(root documentsync.SourceRoot, run documentsync.SyncRun, lease documentsync.Lease) error {
	if root.Status == "" || run.ID == "" || run.RootID != root.ID {
		return documentsync.ErrInvalid
	}
	if blank(lease.Owner) || blank(lease.Token) || lease.RootID != root.ID || !validRunStatus(run.Status) {
		return documentsync.ErrInvalid
	}
	if !validSyncRunDates(run) {
		return documentsync.ErrInvalid
	}
	return nil
}

func validCommitDocument(root documentsync.SourceRoot, value documentsync.SourceDocument) bool {
	if blank(value.ID) || !currentDocumentForRoot(value, root) || value.ProjectID != root.ProjectID || value.Provider != root.Provider {
		return false
	}
	return !blank(value.ExternalDocumentID) && !blank(value.Name) && validDocumentState(value.State) && !value.UpdatedAt.IsZero()
}

func validCommitMembership(rootID string, value documentsync.SourceMembership) bool {
	if value.RootID != rootID || blank(value.DocumentID) || !validMembershipState(value.State) || value.UpdatedAt.IsZero() {
		return false
	}
	clean, err := cleanPath(value.Path)
	return err == nil && clean == value.Path
}

func validateCommitItems(root documentsync.SourceRoot, docs []documentsync.SourceDocument, memberships []documentsync.SourceMembership, items []documentsync.SyncItem) error {
	for _, value := range docs {
		if !validCommitDocument(root, value) {
			return documentsync.ErrInvalid
		}
	}
	for _, value := range memberships {
		if !validCommitMembership(root.ID, value) {
			return documentsync.ErrInvalid
		}
	}
	for _, item := range items {
		if blank(item.ExternalDocumentID) || !validItemStatus(item.Status) {
			return documentsync.ErrInvalid
		}
	}
	return nil
}

func validateCommit(request documentsync.CommitRequest) error {
	if err := request.Root.Validate(); err != nil {
		return err
	}
	if err := validateCommitRun(request.Root, request.Run, request.Lease); err != nil {
		return err
	}
	return validateCommitItems(request.Root, request.Documents, request.Memberships, request.Run.Items)
}

func blank(value string) bool { return strings.TrimSpace(value) == "" }

func cleanPath(value string) (string, error) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if value == "" || strings.HasPrefix(value, "/") {
		return "", documentsync.ErrInvalid
	}
	clean := path.Clean(value)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", documentsync.ErrInvalid
	}
	return clean, nil
}

func validRunStatus(value documentsync.RunStatus) bool {
	return value == documentsync.RunRunning || value == documentsync.RunSucceeded || value == documentsync.RunPartial || value == documentsync.RunFailed || value == documentsync.RunAuthorizationFailed || value == documentsync.RunStopped
}

func validDocumentState(value documentsync.DocumentState) bool {
	return value == documentsync.DocumentActive || value == documentsync.DocumentQuarantined || value == documentsync.DocumentArchived
}

func validMembershipState(value documentsync.MembershipState) bool {
	return value == documentsync.MembershipActive || value == documentsync.MembershipQuarantined || value == documentsync.MembershipArchived
}

func validItemStatus(value documentsync.ItemStatus) bool {
	return value == documentsync.ItemImported || value == documentsync.ItemUpdated || value == documentsync.ItemUnchanged || value == documentsync.ItemMoved || value == documentsync.ItemQuarantined || value == documentsync.ItemArchived || value == documentsync.ItemFailed
}

func documentKey(connectionID, projectID, externalID string) string {
	return connectionID + "\x00" + projectID + "\x00" + externalID
}

func membershipKey(rootID, documentID string) string { return rootID + "\x00" + documentID }

func docTargetScope(d documentsync.SourceDocument) string {
	if d.TargetScope != "" {
		return d.TargetScope
	}
	return d.ProjectID
}

func currentDocumentForRoot(document documentsync.SourceDocument, root documentsync.SourceRoot) bool {
	return document.ConnectionID == root.ConnectionID && document.Provider == root.Provider && docTargetScope(document) == root.TargetScope()
}

func cloneTask(value *documentsync.TaskConfig) *documentsync.TaskConfig {
	if value == nil {
		return nil
	}
	result := *value
	result.Selection.Include = slices.Clone(value.Selection.Include)
	result.Selection.Exclude = slices.Clone(value.Selection.Exclude)
	result.Selection.Rules = slices.Clone(value.Selection.Rules)
	result.Selection.Labels = maps.Clone(value.Selection.Labels)
	return &result
}

func cloneRoot(value documentsync.SourceRoot) documentsync.SourceRoot {
	value.Task = cloneTask(value.Task)
	if value.LastSyncAt != nil {
		copy := *value.LastSyncAt
		value.LastSyncAt = &copy
	}
	if value.LastSuccessAt != nil {
		copy := *value.LastSuccessAt
		value.LastSuccessAt = &copy
	}
	return value
}

func cloneRun(value documentsync.SyncRun) documentsync.SyncRun {
	value.Items = append([]documentsync.SyncItem(nil), value.Items...)
	return value
}

func randomID(prefix string) string {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return prefix + "-" + strings.ReplaceAll(time.Now().UTC().Format(time.RFC3339Nano), ":", "")
	}
	return prefix + "-" + hex.EncodeToString(bytes[:])
}

func (r *MemoryRepository) DocumentCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.documents)
}

func (r *MemoryRepository) MembershipCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.memberships)
}

var _ documentsync.Repository = (*MemoryRepository)(nil)
