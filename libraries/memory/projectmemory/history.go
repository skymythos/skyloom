package projectmemory

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

const maxHistoryPageSize = 32

// HistoryEntry projects one recorded version of a project memory entry.
type HistoryEntry struct {
	ID        string    `json:"id"`
	Revision  uint64    `json:"revision"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	Event     string    `json:"event"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// HistoryPage holds one cursor-paginated slice of version history entries.
type HistoryPage struct {
	Items      []HistoryEntry `json:"items"`
	NextCursor string         `json:"nextCursor"`
}

// HistoryProjectMemory returns paginated version history for an active (enabled or disabled) project memory.
func (b *StoreBackend) HistoryProjectMemory(ctx context.Context, scope Scope, id, cursor string, size int) (HistoryPage, error) {
	id, size, err := normalizeHistoryRequest(scope, id, size)
	if err != nil {
		return HistoryPage{}, err
	}
	doc, current, err := b.findActiveEntry(ctx, scope, id)
	if err != nil {
		return HistoryPage{}, err
	}
	page, err := b.store.HistoryPage(ctx, StoreScope(scope), doc.ID, cursor, size)
	if err != nil {
		return HistoryPage{}, mapStoreError(err)
	}
	items := make([]HistoryEntry, 0, len(page.Items))
	for _, row := range page.Items {
		items = append(items, HistoryEntry{
			ID:        row.ID,
			Revision:  row.Revision,
			Title:     versionTitle(row, current.Title),
			Content:   row.NewMarkdown,
			Event:     row.Event,
			UpdatedAt: row.CreatedAt,
		})
	}
	return HistoryPage{Items: items, NextCursor: page.NextCursor}, nil
}

// RestoreProjectMemory creates a new revision restoring a recorded version's title and content while preserving disabled state and source metadata.
func (b *StoreBackend) RestoreProjectMemory(ctx context.Context, scope Scope, id string, revision, expectedRevision uint64, idempotencyKey string) (api.ProjectMemory, error) {
	id, err := validateRestoreArgs(scope, id, revision, expectedRevision, idempotencyKey)
	if err != nil {
		return api.ProjectMemory{}, err
	}
	var restored api.ProjectMemory
	err = b.WithScopeLock(ctx, scope, func() error {
		command, buildErr := b.buildRestoreCommand(ctx, scope, id, revision, expectedRevision, idempotencyKey)
		if buildErr != nil {
			return buildErr
		}
		restored, buildErr = b.applyWithReceipt(ctx, command)
		return buildErr
	})
	return restored, err
}

func normalizeHistoryRequest(scope Scope, id string, size int) (string, int, error) {
	id = strings.TrimSpace(id)
	if size == 0 {
		size = 20
	}
	if !validMemoryNamespace(scope) || id == "" || size < 1 || size > maxHistoryPageSize {
		return "", 0, ErrInvalid
	}
	return id, size, nil
}

func validateRestoreArgs(scope Scope, id string, revision, expectedRevision uint64, idempotencyKey string) (string, error) {
	id = strings.TrimSpace(id)
	if !validMemoryNamespace(scope) || id == "" || revision == 0 || expectedRevision == 0 || !validPart(idempotencyKey) {
		return "", ErrInvalid
	}
	return id, nil
}

func (b *StoreBackend) findActiveEntry(ctx context.Context, scope Scope, id string) (store.Document, api.ProjectMemory, error) {
	doc, found, err := b.find(ctx, scope, id)
	if err != nil {
		return store.Document{}, api.ProjectMemory{}, err
	}
	if !found {
		return store.Document{}, api.ProjectMemory{}, ErrNotFound
	}
	current, err := projectEntry(scope, doc)
	return doc, current, err
}

func (b *StoreBackend) buildRestoreCommand(ctx context.Context, scope Scope, id string, revision, expectedRevision uint64, idempotencyKey string) (Command, error) {
	doc, current, err := b.findActiveEntry(ctx, scope, id)
	if err != nil {
		return Command{}, err
	}
	target, ok, err := b.findVersion(ctx, StoreScope(scope), doc.ID, revision)
	if err != nil {
		return Command{}, err
	}
	if !ok {
		return Command{}, ErrNotFound
	}
	return Command{
		Operation: "project.memory.upsert",
		Scope:     scope,
		Memory: api.ProjectMemory{
			ID:                   current.ID,
			ProjectID:            current.ProjectID,
			Title:                versionTitle(target, current.Title),
			Content:              target.NewMarkdown,
			Disabled:             current.Disabled,
			SourceKind:           current.SourceKind,
			SourceURI:            current.SourceURI,
			SourceConversationID: current.SourceConversationID,
			SourceTurnID:         current.SourceTurnID,
		},
		ExpectedRevision: expectedRevision,
		IdempotencyKey:   idempotencyKey,
	}, nil
}

func (b *StoreBackend) findVersion(ctx context.Context, stScope store.Scope, docID string, revision uint64) (store.VersionEntry, bool, error) {
	cursor := ""
	for {
		page, err := b.store.HistoryPage(ctx, stScope, docID, cursor, maxHistoryPageSize)
		if err != nil {
			return store.VersionEntry{}, false, mapStoreError(err)
		}
		if matched, found, restorable := matchVersionRevision(page.Items, revision); found {
			return matched, restorable, nil
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			return store.VersionEntry{}, false, nil
		}
		cursor = page.NextCursor
	}
}

func matchVersionRevision(items []store.VersionEntry, revision uint64) (store.VersionEntry, bool, bool) {
	for _, item := range items {
		if item.Revision == revision {
			restorable := item.Event != "DELETE" && strings.TrimSpace(item.NewMarkdown) != ""
			return item, true, restorable
		}
	}
	return store.VersionEntry{}, false, false
}

type versionSnapshotView struct {
	Title    string `json:"title"`
	Metadata struct {
		Fusion struct {
			Title string `json:"title"`
		} `json:"fusion"`
	} `json:"metadata"`
}

func versionTitle(row store.VersionEntry, fallback string) string {
	if raw, err := json.Marshal(row.Snapshot); err == nil {
		var snap versionSnapshotView
		if json.Unmarshal(raw, &snap) == nil {
			if t := strings.TrimSpace(snap.Title); t != "" {
				return t
			}
			if t := strings.TrimSpace(snap.Metadata.Fusion.Title); t != "" {
				return t
			}
		}
	}
	if strings.TrimSpace(fallback) != "" {
		return strings.TrimSpace(fallback)
	}
	return derivedTitle(row.NewMarkdown)
}
