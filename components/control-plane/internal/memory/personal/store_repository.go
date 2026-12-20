package personalmemory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// StoreRepository 使用统一分层记忆 Store 读写个人记忆，records 仅保存配置、交付回执与快照记录。
type StoreRepository struct {
	store   store.Store
	records *records.Store
}

// NewStoreRepository 创建基于分层 Store 与 records 的个人记忆仓储。
func NewStoreRepository(s store.Store, operations *records.Store) (*StoreRepository, error) {
	if s == nil || operations == nil {
		return nil, ErrInvalid
	}
	return &StoreRepository{store: s, records: operations}, nil
}

func personalScope(user string) store.Scope {
	return store.Scope{Owner: user, Kind: "personal"}.Normalize()
}

func memoryRecordScope(user, kind string) projectmemory.Scope {
	return projectmemory.Scope{UserID: user, WorkspaceID: "platform", ProjectID: "memory-" + kind}
}

func fromDocument(user string, doc store.Document) (Memory, error) {
	value, err := decodeDocumentCoreMeta(doc)
	if err != nil {
		return Memory{}, err
	}
	populateDocumentDefaults(&value, user, doc)
	if err := populateDocumentProvenance(&value, doc); err != nil {
		return Memory{}, err
	}
	return value, nil
}

func decodeDocumentCoreMeta(doc store.Document) (Memory, error) {
	var value Memory
	if fusionMeta, exists := doc.Metadata["fusion"]; exists {
		raw, err := json.Marshal(fusionMeta)
		if err != nil || json.Unmarshal(raw, &value) != nil {
			return Memory{}, ErrUnavailable
		}
	}
	if value.Source.Kind == "" {
		if srcMeta, exists := doc.Metadata["source"]; exists {
			raw, _ := json.Marshal(srcMeta)
			if json.Unmarshal(raw, &value.Source) != nil {
				return Memory{}, ErrUnavailable
			}
		}
	}
	return value, nil
}

func populateDocumentDefaults(value *Memory, user string, doc store.Document) {
	value.ID = doc.ID
	value.UserID = user
	value.Content = doc.BodyMarkdown
	value.CreatedAt = doc.CreatedAt
	value.UpdatedAt = doc.UpdatedAt
	if value.UpdatedAt.IsZero() {
		value.UpdatedAt = doc.CreatedAt
	}
	value.Revision = projectmemory.RevisionTime(value.UpdatedAt)
	value.Enabled = doc.Enabled && doc.Metadata["enabled"] != false
	value.ExpirationDate = formatDocExpiry(doc)
	if value.Title == "" {
		value.Title = firstNonEmptyStr(doc.Title, draftFromDocument(doc).Title)
	}
	value.Layer = LayerSemantic
}

func populateDocumentProvenance(value *Memory, doc store.Document) error {
	if value.Provenance != nil {
		return nil
	}
	delivery, ok := doc.Metadata["delivery_id"].(string)
	if !ok {
		return nil
	}
	var ids []string
	if rawIDs, exists := doc.Metadata["evidence_ids"]; exists {
		raw, _ := json.Marshal(rawIDs)
		if json.Unmarshal(raw, &ids) != nil {
			return ErrUnavailable
		}
	}
	value.Provenance = &MemoryProvenance{DistillationJobID: delivery, EvidenceIDs: ids}
	return nil
}

func firstNonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func formatDocExpiry(doc store.Document) string {
	if doc.ExpiresAt != nil {
		return doc.ExpiresAt.UTC().Format("2006-01-02")
	}
	if date, ok := doc.Metadata["expiration_date"].(string); ok {
		return date
	}
	return ""
}

func documentEntries(user string, docs []store.Document) ([]Memory, error) {
	values := make([]Memory, 0, len(docs))
	for _, doc := range docs {
		if doc.Metadata["stage"] == "pending" || doc.Level == store.LevelCore {
			continue
		}
		value, err := fromDocument(user, doc)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

func (r *StoreRepository) ListMemories(ctx context.Context, user string) ([]Memory, error) {
	scope := personalScope(user)
	var all []store.Document
	cursor := ""
	for {
		page, err := r.store.ListPage(ctx, scope, store.ListQuery{
			Cursor:         cursor,
			Size:           store.DefaultListPageSize,
			IncludeExpired: true,
			IncludeHidden:  true,
		})
		if err != nil {
			return nil, storeError(err)
		}
		all = append(all, page.Items...)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	return documentEntries(user, all)
}

func (r *StoreRepository) SearchMemories(ctx context.Context, user, query string, limit uint) ([]Memory, error) {
	hits, err := r.store.Search(ctx, store.SearchQuery{
		Scope: personalScope(user),
		Query: query,
		TopK:  int(limit),
	})
	if err != nil {
		return nil, storeError(err)
	}
	docs := make([]store.Document, 0, len(hits))
	for _, h := range hits {
		docs = append(docs, h.Document)
	}
	return documentEntries(user, docs)
}

func (r *StoreRepository) GetMemory(ctx context.Context, user, id string) (Memory, error) {
	doc, err := r.store.GetByID(ctx, personalScope(user), id)
	if err != nil {
		return Memory{}, storeError(err)
	}
	if doc.Metadata["stage"] == "pending" {
		return Memory{}, ErrNotFound
	}
	return fromDocument(user, doc)
}

func (r *StoreRepository) SaveMemory(ctx context.Context, value Memory, expected uint64) (Memory, error) {
	var saved Memory
	err := r.records.WithMemoryLock(ctx, "personal-memory:"+recordKey(value.UserID, []byte(value.ID), 0), func() error {
		var existingDoc store.Document
		hasExisting := false
		if value.ID != "" || expected != 0 {
			doc, err := r.store.GetByID(ctx, personalScope(value.UserID), value.ID)
			if err != nil {
				return storeError(err)
			}
			current, err := fromDocument(value.UserID, doc)
			if err != nil {
				return err
			}
			if current.Revision != expected {
				return ErrRevisionConflict
			}
			existingDoc = doc
			hasExisting = true
		}
		var err error
		saved, err = r.saveMemoryDoc(ctx, value, existingDoc, hasExisting)
		return err
	})
	return saved, err
}

func (r *StoreRepository) saveMemoryDoc(ctx context.Context, value Memory, existing store.Document, hasExisting bool) (Memory, error) {
	projection := value
	projection.Content, projection.Revision = "", 0
	metadata := map[string]any{
		"fusion":  projection,
		"enabled": value.Enabled,
	}
	if exp := nativeExpiration(value.ExpirationDate); exp != nil {
		metadata["expiration_date"] = exp
	}
	expiresAt := parseExpiryTime(value.ExpirationDate)

	var docID string
	var expectedRev uint64
	vpath := ""
	if hasExisting {
		docID = existing.ID
		expectedRev = existing.Revision
		vpath = existing.VirtualPath
	} else {
		newDocID := recordsNewUUID()
		docID = newDocID
		vpath = "topics/personal-" + newDocID + ".md"
	}
	memType := store.TypeFact
	if value.Category == CategoryPreference {
		memType = store.TypeInstruction
	}
	saved, err := r.store.Upsert(ctx, store.UpsertCommand{
		Scope:            personalScope(value.UserID),
		ExpectedRevision: expectedRev,
		Actor:            store.Actor{ID: value.UserID, Role: "user"},
		Document: store.Document{
			ID:           docID,
			Level:        store.LevelTopic,
			VirtualPath:  vpath,
			Title:        value.Title,
			Type:         memType,
			Status:       store.StatusActive,
			TrustTier:    store.TrustOwnerExplicit,
			Enabled:      value.Enabled,
			BodyMarkdown: value.Content,
			Metadata:     metadata,
			ExpiresAt:    expiresAt,
		},
	})
	if err != nil {
		return Memory{}, storeError(err)
	}
	return fromDocument(value.UserID, saved)
}

func (r *StoreRepository) DeleteMemory(ctx context.Context, user, id string, expected uint64) error {
	return r.records.WithMemoryLock(ctx, "personal-memory:"+recordKey(user, []byte(id), 0), func() error {
		doc, err := r.store.GetByID(ctx, personalScope(user), id)
		if err != nil {
			return storeError(err)
		}
		current, err := fromDocument(user, doc)
		if err != nil {
			return err
		}
		if current.Revision != expected {
			return ErrRevisionConflict
		}
		return storeError(r.store.Delete(ctx, personalScope(user), id, doc.Revision, store.Actor{ID: user, Role: "user"}))
	})
}

func (r *StoreRepository) History(ctx context.Context, user, id string) ([]Memory, error) {
	current, err := r.GetMemory(ctx, user, id)
	if err != nil {
		return nil, err
	}
	var all []store.VersionEntry
	cursor := ""
	for {
		page, err := r.store.HistoryPage(ctx, personalScope(user), id, cursor, store.DefaultListPageSize)
		if err != nil {
			return nil, storeError(err)
		}
		all = append(all, page.Items...)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	values := make([]Memory, 0, len(all))
	for _, item := range all {
		if item.NewMarkdown == "" && item.Event == "DELETE" {
			continue
		}
		value := current
		value.Content = item.NewMarkdown
		value.UpdatedAt = item.CreatedAt
		value.Revision = projectmemory.RevisionTime(item.CreatedAt)
		values = append(values, value)
	}
	return values, nil
}

func (r *StoreRepository) record(ctx context.Context, user, kind, id string, output any) (uint64, error) {
	value, err := r.records.Get(ctx, memoryRecordScope(user, kind), id)
	if err != nil {
		return 0, recordError(err)
	}
	return value.Revision, json.Unmarshal([]byte(value.Content), output)
}

func (r *StoreRepository) saveRecord(ctx context.Context, user, kind, id string, value any, expected uint64) (uint64, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return 0, err
	}
	saved, err := r.records.ApplyProjectMemory(ctx, projectmemory.Command{
		Scope:            memoryRecordScope(user, kind),
		Operation:        "project.memory.upsert",
		Memory:           api.ProjectMemory{ID: id, Title: kind, Content: string(raw)},
		ExpectedRevision: expected,
		IdempotencyKey:   recordKey(id, raw, expected),
	})
	return saved.Revision, recordError(err)
}

func storeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, store.ErrInvalid) {
		return ErrInvalid
	}
	if errors.Is(err, store.ErrUnavailable) {
		return errors.Join(ErrUnavailable, err)
	}
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if errors.Is(err, store.ErrForbidden) {
		return ErrForbidden
	}
	if errors.Is(err, store.ErrConflict) {
		return ErrRevisionConflict
	}
	return err
}

func recordError(err error) error {
	if errors.Is(err, projectmemory.ErrNotFound) {
		return ErrNotFound
	}
	if errors.Is(err, projectmemory.ErrConflict) {
		return ErrRevisionConflict
	}
	return err
}

func recordKey(id string, raw []byte, expected uint64) string {
	payload, _ := json.Marshal([]any{id, string(raw), expected})
	hash := sha256.Sum256(payload)
	return hex.EncodeToString(hash[:])
}

func expirationDate(at *time.Time) any {
	if at == nil {
		return nil
	}
	return at.UTC().Format("2006-01-02")
}

func nativeExpiration(date string) any {
	if date == "" {
		return nil
	}
	return date
}

func parseExpiryTime(date string) *time.Time {
	trimmed := strings.TrimSpace(date)
	if trimmed == "" {
		return nil
	}
	parsed, err := time.Parse("2006-01-02", trimmed)
	if err != nil {
		return nil
	}
	t := parsed.UTC().Add(24*time.Hour - time.Second)
	return &t
}
