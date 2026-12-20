package personalmemory_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
)

func TestPersonalPageFiltersTheTailOfACompleteNativeScope(t *testing.T) {
	_, _, _, _, operations := memorytest.NativeService(t)
	s := memstore.New()
	repository, _ := memory.NewStoreRepository(s, operations)
	service, _ := memory.New(repository)
	scope := store.Scope{Owner: "alice", Kind: "personal"}.Normalize()
	first, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/base.md",
			Title:        "base",
			Enabled:      true,
			BodyMarkdown: "base",
			Metadata:     map[string]any{"enabled": true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(t.Context(), scope, first.ID, first.Revision, store.Actor{ID: "alice"}); err != nil {
		t.Fatal(err)
	}
	rows := make([]store.Document, 1105)
	for i := range rows {
		text := "ordinary"
		if i >= 1100 {
			text = "tail needle"
		}
		d, err := s.Upsert(t.Context(), store.UpsertCommand{
			Scope: scope,
			Document: store.Document{
				ID:           fmt.Sprintf("00000000-0000-0000-0000-%012x", i+1),
				Level:        store.LevelTopic,
				VirtualPath:  fmt.Sprintf("topics/row-%04d.md", i+1),
				Title:        "row",
				Enabled:      true,
				BodyMarkdown: text,
				Metadata:     map[string]any{"enabled": true},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		rows[i] = d
	}
	page, err := service.PageMemories(t.Context(), testPrincipal("alice"), memory.MemoryQuery{PageQuery: projectmemory.PageQuery{Size: 2, Query: "needle"}, Category: "universal"})
	if err != nil || len(page.Items) != 2 || page.Items[0].ID != rows[1100].ID || page.NextCursor == "" {
		t.Fatalf("tail page: %+v %v", page, err)
	}
	next, err := service.PageMemories(t.Context(), testPrincipal("alice"), memory.MemoryQuery{PageQuery: projectmemory.PageQuery{Size: 10, Query: "needle", Cursor: page.NextCursor}})
	if err != nil || len(next.Items) != 3 || next.NextCursor != "" {
		t.Fatalf("tail continuation: %+v %v", next, err)
	}
	other, err := service.PageMemories(t.Context(), testPrincipal("bob"), memory.MemoryQuery{})
	if err != nil || len(other.Items) != 0 {
		t.Fatalf("cross owner: %+v %v", other, err)
	}
}

func TestNativeUnclassifiedFactRemainsEditableAndExpiryIsExplicit(t *testing.T) {
	service, _, _, s, _ := memorytest.NativeService(t)
	scope := store.Scope{Owner: "alice", Kind: "personal"}.Normalize()
	row, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/native-fact.md",
			Title:        "Native fact",
			Enabled:      true,
			BodyMarkdown: "Native fact",
			Metadata:     map[string]any{"enabled": true, "expiration_date": "2099-01-02"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	value, err := service.GetMemory(t.Context(), testPrincipal("alice"), row.ID)
	if err != nil || value.Category != "" {
		t.Fatalf("invented category: %+v %v", value, err)
	}
	edited, err := service.SaveMemory(t.Context(), testPrincipal("alice"), memory.SaveMemoryRequest{ID: value.ID, Title: value.Title, Content: "Edited native fact", ExpectedRevision: value.Revision})
	if err != nil || edited.ExpirationDate != "2099-01-02" || edited.Content != "Edited native fact" {
		t.Fatalf("edit: %+v %v", edited, err)
	}
	clear := ""
	edited, err = service.SaveMemory(t.Context(), testPrincipal("alice"), memory.SaveMemoryRequest{ID: edited.ID, Title: edited.Title, Content: edited.Content, ExpectedRevision: edited.Revision, ExpirationDate: &clear})
	if err != nil || edited.ExpirationDate != "" {
		t.Fatalf("explicit expiry clear: %+v %v", edited, err)
	}
	if _, err = service.SaveMemory(t.Context(), testPrincipal("alice"), memory.SaveMemoryRequest{Title: "manual", Content: "manual"}); !errors.Is(err, memory.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestPersonalNativeHistoryReadsEveryPageBeyondOneHundred(t *testing.T) {
	service, _, _, s, _ := memorytest.NativeService(t)
	scope := store.Scope{Owner: "alice", Kind: "personal"}.Normalize()
	cur, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/hist.md",
			Enabled:      true,
			BodyMarkdown: "initial",
			Metadata:     map[string]any{"enabled": true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 130 {
		cur.BodyMarkdown = fmt.Sprint(i) + strings.Repeat("x", 32<<10)
		cur, err = s.Upsert(t.Context(), store.UpsertCommand{Scope: scope, ExpectedRevision: cur.Revision, Document: cur})
		if err != nil {
			t.Fatal(err)
		}
	}
	count, cursor := 0, ""
	for {
		page, err := service.HistoryPage(t.Context(), testPrincipal("alice"), cur.ID, cursor, 20)
		if err != nil {
			t.Fatal(err)
		}
		count += len(page.Items)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if count != 131 {
		t.Fatalf("history truncated: %d", count)
	}
	if _, err = service.HistoryPage(t.Context(), testPrincipal("bob"), cur.ID, "", 20); !errors.Is(err, memory.ErrForbidden) {
		t.Fatalf("cross-owner history: %v", err)
	}
	if _, err = service.HistoryPage(t.Context(), testPrincipal("alice"), cur.ID, "-1", 20); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("invalid cursor: %v", err)
	}
}

type currentSourceAccess struct {
	denied  bool
	failure error
}

func (a *currentSourceAccess) AuthorizeLearningScope(_ context.Context, _ iam.Principal, ws string, scope memory.Scope, id string) error {
	if ws != "ws" || scope != memory.ScopeTask || id != "task" {
		return memory.ErrForbidden
	}
	if a.failure != nil {
		return a.failure
	}
	if a.denied {
		return memory.ErrForbidden
	}
	return nil
}
func TestPersonalReadsRecheckCurrentWorkspaceAndSourceAccess(t *testing.T) {
	service, _, _, _, _ := memorytest.NativeService(t)
	access := &currentSourceAccess{}
	if err := memory.SetSourceAuthorizer(service, access); err != nil {
		t.Fatal(err)
	}
	p := iam.Principal{SubjectID: "alice", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	evidence, err := service.CaptureEvidence(t.Context(), p, memory.CaptureEvidenceRequest{IdempotencyKey: "source", WorkspaceID: "ws", Scope: memory.ScopeTask, ScopeID: "task", Title: "Source", Content: "Durable scoped fact", Source: memory.Source{Kind: "workflow", URI: "task:task", Label: "Task"}})
	if err != nil || len(evidence.Results) != 1 {
		t.Fatalf("capture: %+v %v", evidence, err)
	}
	id := evidence.Results[0].ID
	if page, err := service.PageMemories(t.Context(), p, memory.MemoryQuery{}); err != nil || len(page.Items) != 1 {
		t.Fatalf("authorized: %+v %v", page, err)
	}
	access.denied = true
	if page, err := service.PageMemories(t.Context(), p, memory.MemoryQuery{}); err != nil || len(page.Items) != 0 {
		t.Fatalf("revoked source: %+v %v", page, err)
	}
	if _, err := service.GetMemory(t.Context(), p, id); !errors.Is(err, memory.ErrForbidden) {
		t.Fatalf("revoked direct get: %v", err)
	}
	if _, err := service.HistoryPage(t.Context(), p, id, "", 20); !errors.Is(err, memory.ErrForbidden) {
		t.Fatalf("revoked history: %v", err)
	}
	access.denied = false
	p.WorkspaceIDs = nil
	if page, err := service.PageMemories(t.Context(), p, memory.MemoryQuery{}); err != nil || len(page.Items) != 0 {
		t.Fatalf("revoked workspace: %+v %v", page, err)
	}
	p.WorkspaceIDs = []string{"ws"}
	access.failure = errors.New("authority unavailable")
	if page, err := service.PageMemories(t.Context(), p, memory.MemoryQuery{}); err == nil || page.Items != nil {
		t.Fatalf("source failure became empty success: %+v %v", page, err)
	}
}

func TestSourceAuthorizerRejectsMissingDependencies(t *testing.T) {
	service, _, _, _, _ := memorytest.NativeService(t)
	if err := memory.SetSourceAuthorizer(nil, &currentSourceAccess{}); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("missing service: %v", err)
	}
	if err := memory.SetSourceAuthorizer(service, nil); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("missing authority: %v", err)
	}
}

func TestNativeMemoryCorrectionRequiresCurrentRevisionIncludingZero(t *testing.T) {
	service, _, _, _, _ := memorytest.NativeService(t)
	owner := testPrincipal("alice")
	original, err := service.SaveMemory(t.Context(), owner, memory.SaveMemoryRequest{Category: memory.CategoryPreference, Title: "Language", Content: "French"})
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range []uint64{0, original.Revision + 1} {
		if _, err = service.SaveMemory(t.Context(), owner, memory.SaveMemoryRequest{ID: original.ID, Category: original.Category, Title: original.Title, Content: "German", ExpectedRevision: revision}); !errors.Is(err, memory.ErrRevisionConflict) {
			t.Fatalf("revision %d overwrote existing memory: %v", revision, err)
		}
	}
	current, err := service.GetMemory(t.Context(), owner, original.ID)
	if err != nil || current.Content != original.Content || current.Revision != original.Revision {
		t.Fatalf("rejected edit changed memory: %+v %v", current, err)
	}
	updated, err := service.SaveMemory(t.Context(), owner, memory.SaveMemoryRequest{ID: original.ID, Category: original.Category, Title: original.Title, Content: "German", ExpectedRevision: original.Revision})
	if err != nil || updated.ID != original.ID || updated.Revision <= original.Revision || updated.Content != "German" {
		t.Fatalf("correction failed: %+v %v", updated, err)
	}
}
