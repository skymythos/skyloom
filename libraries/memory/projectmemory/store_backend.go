package projectmemory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
)

// RevisionTime 将更新时间转换为微秒级单调递增修订号。
func RevisionTime(at time.Time) uint64 { return uint64(at.UnixMicro()) }

// MutationLock 串行化同一项目作用域下的非事务并发变更。
type MutationLock func(context.Context, string, func() error) error

// StoreBackend 基于可插拔 store.Store 实现 Project Memory 领域端口。
type StoreBackend struct {
	store store.Store
	lock  MutationLock
}

// NewStoreBackend 创建基于统一 Store SPI 的项目记忆后端。
func NewStoreBackend(s store.Store, lock MutationLock) (*StoreBackend, error) {
	if s == nil {
		return nil, ErrInvalid
	}
	return &StoreBackend{store: s, lock: lock}, nil
}

// StoreScope 将 projectmemory.Scope 映射为存储层标准六元组 Scope。
func StoreScope(scope Scope) store.Scope {
	kind := scope.Kind
	if kind == "" {
		kind = "project"
	}
	audienceKind := "personal"
	if strings.HasPrefix(scope.AudienceID, "group:") {
		audienceKind = "group"
	}
	return store.Scope{
		Owner:        scope.UserID,
		Agent:        scope.AgentID,
		Workspace:    scope.WorkspaceID,
		Project:      scope.ProjectID,
		AudienceKind: audienceKind,
		AudienceID:   scope.AudienceID,
		Kind:         kind,
	}.Normalize()
}

// ListProjectMemories 列出当前项目作用域下的可见记忆列表。
func (b *StoreBackend) ListProjectMemories(ctx context.Context, scope Scope, disabled bool) ([]api.ProjectMemory, error) {
	stScope := StoreScope(scope)
	level := store.LevelTopic
	out := []api.ProjectMemory{}
	cursor := ""
	for {
		page, err := b.store.ListPage(ctx, stScope, store.ListQuery{
			Cursor:         cursor,
			Size:           store.DefaultListPageSize,
			Level:          &level,
			IncludeHidden:  disabled,
			IncludeExpired: true,
		})
		if err != nil {
			return nil, mapStoreError(err)
		}
		for _, item := range page.Items {
			if item.Status != store.StatusActive {
				continue
			}
			value, err := projectEntry(scope, item)
			if err != nil {
				return nil, err
			}
			if !value.Disabled || disabled {
				out = append(out, value)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ApplyProjectMemory 幂等应用单条项目记忆的创建、更新或删除命令。
func (b *StoreBackend) ApplyProjectMemory(ctx context.Context, command Command) (api.ProjectMemory, error) {
	var result api.ProjectMemory
	err := b.WithScopeLock(ctx, command.Scope, func() error {
		var applyErr error
		result, applyErr = b.applyWithReceipt(ctx, command)
		return applyErr
	})
	return result, err
}

// WithScopeLock 在需要串行化同一项目变更时获取作用域锁。
func (b *StoreBackend) WithScopeLock(ctx context.Context, scope Scope, operation func() error) error {
	if b.lock == nil {
		return operation()
	}
	raw, _ := json.Marshal(scope)
	sum := sha256.Sum256(raw)
	return b.lock(ctx, "project-memory:"+hex.EncodeToString(sum[:]), operation)
}

func (b *StoreBackend) applyWithReceipt(ctx context.Context, command Command) (api.ProjectMemory, error) {
	if !validMemoryNamespace(command.Scope) {
		return api.ProjectMemory{}, ErrInvalid
	}
	stScope := StoreScope(command.Scope)
	key, fingerprint := commandDeliveryKey(stScope, command)
	if replayed, handled, err := b.checkDeliveryReplay(ctx, command, stScope, key, fingerprint); err != nil || handled {
		return replayed, err
	}
	current, found, err := b.findAndVerifyCAS(ctx, command)
	if err != nil {
		return api.ProjectMemory{}, err
	}
	if command.Operation == "project.memory.delete" {
		return b.deleteWithReceipt(ctx, command, stScope, current, found, key, fingerprint)
	}
	if !validNativeUpsert(command) {
		return api.ProjectMemory{}, ErrInvalid
	}
	return b.upsertWithReceipt(ctx, command, stScope, current, found, key, fingerprint)
}

func (b *StoreBackend) checkDeliveryReplay(
	ctx context.Context,
	command Command,
	stScope store.Scope,
	key, fingerprint string,
) (api.ProjectMemory, bool, error) {
	receipt, err := b.store.GetDelivery(ctx, key)
	if err != nil {
		return api.ProjectMemory{}, true, mapStoreError(err)
	}
	if receipt == nil {
		return api.ProjectMemory{}, false, nil
	}
	replayed, err := b.replayReceipt(ctx, command, stScope, receipt, fingerprint)
	return replayed, true, err
}

func (b *StoreBackend) findAndVerifyCAS(ctx context.Context, command Command) (store.Document, bool, error) {
	current, found, err := b.find(ctx, command.Scope, command.Memory.ID)
	if err != nil {
		return store.Document{}, false, err
	}
	if !found && command.ExpectedRevision != 0 {
		return store.Document{}, false, ErrNotFound
	}
	if found && current.Revision != command.ExpectedRevision {
		return store.Document{}, false, ErrConflict
	}
	return current, found, nil
}

func (b *StoreBackend) replayReceipt(
	ctx context.Context,
	command Command,
	stScope store.Scope,
	receipt *store.DeliveryReceipt,
	fingerprint string,
) (api.ProjectMemory, error) {
	if receipt.Fingerprint != fingerprint {
		return api.ProjectMemory{}, ErrConflict
	}
	if len(receipt.DocIDs) == 0 {
		at := receipt.UpdatedAt
		return api.ProjectMemory{
			ID:        command.Memory.ID,
			ProjectID: command.Scope.ProjectID,
			Revision:  command.ExpectedRevision,
			DeletedAt: &at,
		}, nil
	}
	doc, err := b.store.GetByID(ctx, stScope, receipt.DocIDs[0])
	if err != nil {
		return api.ProjectMemory{}, mapStoreError(err)
	}
	return projectEntry(command.Scope, doc)
}

func (b *StoreBackend) upsertWithReceipt(
	ctx context.Context,
	command Command,
	stScope store.Scope,
	current store.Document,
	found bool,
	key, fingerprint string,
) (api.ProjectMemory, error) {
	doc := buildProjectDocument(command, current, found)
	receipt := store.DeliveryReceipt{
		DeliveryKey: key,
		ScopeDigest: scopeDigest(stScope),
		Fingerprint: fingerprint,
		Profile:     "project_memory",
		DocIDs:      []string{doc.ID},
	}
	cmd := store.UpsertCommand{
		Scope:            stScope,
		Document:         doc,
		ExpectedRevision: command.ExpectedRevision,
		Actor:            store.Actor{ID: command.Scope.UserID, Role: "user"},
		Reason:           command.IdempotencyKey,
	}
	if txStore, ok := b.store.(store.TransactionalStore); ok {
		res, err := txStore.CommitBatch(ctx, store.BatchCommit{
			Scope:    stScope,
			Upserts:  []store.UpsertCommand{cmd},
			Delivery: &receipt,
			Actor:    cmd.Actor,
			Reason:   command.IdempotencyKey,
		})
		if err != nil {
			return api.ProjectMemory{}, mapStoreError(err)
		}
		return projectEntry(command.Scope, res.Documents[0])
	}
	saved, err := b.store.Upsert(ctx, cmd)
	if err != nil {
		return api.ProjectMemory{}, mapStoreError(err)
	}
	if err := b.store.RecordDelivery(ctx, receipt); err != nil {
		return api.ProjectMemory{}, mapStoreError(err)
	}
	return projectEntry(command.Scope, saved)
}

func (b *StoreBackend) deleteWithReceipt(
	ctx context.Context,
	command Command,
	stScope store.Scope,
	current store.Document,
	found bool,
	key, fingerprint string,
) (api.ProjectMemory, error) {
	if !found {
		return api.ProjectMemory{}, ErrNotFound
	}
	receipt := store.DeliveryReceipt{
		DeliveryKey: key,
		ScopeDigest: scopeDigest(stScope),
		Fingerprint: fingerprint,
		Profile:     "project_memory",
		DocIDs:      []string{},
	}
	actor := store.Actor{ID: command.Scope.UserID, Role: "user"}
	if txStore, ok := b.store.(store.TransactionalStore); ok {
		if _, err := txStore.CommitBatch(ctx, store.BatchCommit{
			Scope: stScope,
			Deletes: []store.DeleteCommand{{
				Scope:            stScope,
				ID:               current.ID,
				ExpectedRevision: command.ExpectedRevision,
				Actor:            actor,
			}},
			Delivery: &receipt,
			Actor:    actor,
			Reason:   command.IdempotencyKey,
		}); err != nil {
			return api.ProjectMemory{}, mapStoreError(err)
		}
		return projectEntry(command.Scope, current)
	}
	if err := b.store.Delete(ctx, stScope, current.ID, command.ExpectedRevision, actor); err != nil {
		return api.ProjectMemory{}, mapStoreError(err)
	}
	if err := b.store.RecordDelivery(ctx, receipt); err != nil {
		return api.ProjectMemory{}, mapStoreError(err)
	}
	return projectEntry(command.Scope, current)
}

func buildProjectDocument(command Command, current store.Document, found bool) store.Document {
	value := command.Memory
	value.Content, value.Revision = "", 0
	title := strings.TrimSpace(value.Title)
	if title == "" {
		title = derivedTitle(command.Memory.Content)
	}
	docID := uuid.NewString()
	virtualPath := "topics/" + sanitizePathPart(command.Memory.ID, docID) + ".md"
	if parsed, err := uuid.Parse(command.Memory.ID); err == nil && parsed.String() == command.Memory.ID {
		docID = parsed.String()
	}
	if found {
		docID = current.ID
		if current.VirtualPath != "" {
			virtualPath = current.VirtualPath
		}
	}
	meta := map[string]any{
		"fusion":          value,
		"fusion_id":       command.Memory.ID,
		"fusion_exact":    exactMemoryDigest(title, command.Memory.Content),
		"enabled":         !value.Disabled,
		"delivery_id":     command.IdempotencyKey,
		"delivery_digest": commandFingerprint(command),
	}
	var srcRef map[string]any
	if value.SourceConversationID != "" && value.SourceTurnID != "" {
		srcRef = map[string]any{
			"kind":        "conversation_ref",
			"workspaceId": command.Scope.WorkspaceID,
			"uri":         "conversation:" + value.SourceConversationID + "/turn:" + value.SourceTurnID,
		}
	} else if value.SourceKind != "" || value.SourceURI != "" {
		srcRef = map[string]any{"kind": value.SourceKind, "uri": value.SourceURI, "workspaceId": command.Scope.WorkspaceID}
	}
	return store.Document{
		ID:           docID,
		Level:        store.LevelTopic,
		VirtualPath:  virtualPath,
		Title:        title,
		Summary:      derivedTitle(command.Memory.Content),
		Type:         store.TypeFact,
		Status:       store.StatusActive,
		TrustTier:    store.TrustOwnerExplicit,
		Enabled:      !value.Disabled,
		BodyMarkdown: command.Memory.Content,
		Metadata:     meta,
		SourceRef:    srcRef,
	}
}

func (b *StoreBackend) find(ctx context.Context, scope Scope, id string) (store.Document, bool, error) {
	if id == "" {
		return store.Document{}, false, nil
	}
	stScope := StoreScope(scope)
	level := store.LevelTopic
	page, err := b.store.ListPage(ctx, stScope, store.ListQuery{
		Size:           store.DefaultListPageSize,
		Level:          &level,
		IncludeHidden:  true,
		IncludeExpired: true,
		Filters:        map[string]any{"fusion_id": id},
	})
	if err != nil {
		return store.Document{}, false, mapStoreError(err)
	}
	for _, item := range page.Items {
		if item.Status == store.StatusActive {
			return item, true, nil
		}
	}
	if parsed, parseErr := uuid.Parse(id); parseErr == nil && parsed.String() == id {
		doc, err := b.store.GetByID(ctx, stScope, id)
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrForbidden) {
			return store.Document{}, false, nil
		}
		if err != nil {
			return store.Document{}, false, mapStoreError(err)
		}
		if doc.Status != store.StatusActive {
			return store.Document{}, false, nil
		}
		return doc, true, nil
	}
	return store.Document{}, false, nil
}

// Recall 在当前项目作用域内按关键词检索启用的项目记忆。
func (b *StoreBackend) Recall(ctx context.Context, scope Scope, query string, limit int) ([]api.ProjectMemory, error) {
	hits, err := b.store.Search(ctx, store.SearchQuery{
		Scope:  StoreScope(scope),
		Query:  query,
		TopK:   limit,
		Levels: []store.Level{store.LevelTopic},
	})
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]api.ProjectMemory, 0, len(hits))
	for _, hit := range hits {
		value, err := projectEntry(scope, hit.Document)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, nil
}

// PurgeProjectMemories 永久清除指定项目作用域的所有记忆。
func (b *StoreBackend) PurgeProjectMemories(ctx context.Context, scope Scope, _ string) error {
	return mapStoreError(b.store.PurgeScope(ctx, StoreScope(scope), store.Actor{ID: scope.UserID, Role: "user"}))
}

func projectEntry(scope Scope, doc store.Document) (api.ProjectMemory, error) {
	var value api.ProjectMemory
	if rawMeta, ok := doc.Metadata["fusion"]; ok {
		raw, err := json.Marshal(rawMeta)
		if err != nil || json.Unmarshal(raw, &value) != nil {
			return api.ProjectMemory{}, ErrUnavailable
		}
	}
	if value.ID == "" {
		value.ID = doc.ID
	}
	value.ProjectID, value.Content = scope.ProjectID, doc.BodyMarkdown
	value.CreatedAt, value.UpdatedAt = doc.CreatedAt, doc.UpdatedAt
	value.Revision = doc.Revision
	value.Disabled = !doc.Enabled
	if value.Title == "" {
		value.Title = doc.Title
	}
	if value.Title == "" {
		value.Title = derivedTitle(doc.BodyMarkdown)
	}
	return projectSource(scope, doc, value)
}

func derivedTitle(text string) string {
	title := []rune(strings.SplitN(text, "\n", 2)[0])
	return string(title[:min(len(title), 200)])
}

func exactMemoryDigest(title, content string) string {
	if title == "" {
		title = derivedTitle(content)
	}
	sum := sha256.Sum256([]byte(title + "\x00" + content))
	return hex.EncodeToString(sum[:])
}

func commandFingerprint(command Command) string {
	raw, _ := json.Marshal(command)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func commandDeliveryKey(scope store.Scope, command Command) (string, string) {
	raw, _ := json.Marshal([]any{scope, command.IdempotencyKey})
	keySum := sha256.Sum256(raw)
	return "project:" + hex.EncodeToString(keySum[:]), commandFingerprint(command)
}

func scopeDigest(scope store.Scope) string {
	raw, _ := json.Marshal(scope)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func sanitizePathPart(id, fallback string) string {
	cleaned := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, strings.TrimSpace(id))
	if cleaned == "" {
		return fallback
	}
	return cleaned
}

func mapStoreError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if errors.Is(err, store.ErrForbidden) {
		return ErrForbidden
	}
	if errors.Is(err, store.ErrConflict) {
		return ErrConflict
	}
	if errors.Is(err, store.ErrInvalid) {
		return ErrInvalid
	}
	return errors.Join(ErrUnavailable, err)
}

func validMemoryNamespace(scope Scope) bool {
	return scope.UserID != "" && scope.WorkspaceID != "" && scope.ProjectID != ""
}

func validNativeUpsert(command Command) bool {
	return command.Operation == "project.memory.upsert" && strings.TrimSpace(command.Memory.Content) != ""
}
