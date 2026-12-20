package projectmemory

import (
	"bytes"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestHTTPListPagesLargeEscapedMemories(t *testing.T) {
	backend, err := newTestBackend(t, testConfig{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	master := bytes.Repeat([]byte("m"), 32)
	handler, err := NewHTTPHandler(backend, master)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	token, _ := TokenForUser(master, "user")
	client, err := NewHTTPBackend(HTTPConfig{Endpoint: server.URL, Token: token, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{UserID: "user", WorkspaceID: "workspace", ProjectID: "project"}
	for index := 0; index < 4; index++ {
		content := strings.Repeat("普通正文", 2000)
		if index == 0 {
			content = strings.Repeat("\x01", maxBodyBytes)
		}
		id := string(rune('a' + index))
		_, err := client.ApplyProjectMemory(t.Context(), Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: "create-" + id, Memory: api.ProjectMemory{ID: id, ProjectID: scope.ProjectID, Title: id, Content: content}})
		if err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	items, err := client.ListProjectMemories(t.Context(), scope, false)
	if err != nil || len(items) != 4 {
		t.Fatalf("paged list: count=%d error=%v", len(items), err)
	}
	found := map[string]bool{}
	for _, item := range items {
		if found[item.ID] {
			t.Fatalf("duplicate item %q", item.ID)
		}
		found[item.ID] = true
	}
	if len(items[0].Content) == 0 || !found["a"] || !found["b"] || !found["c"] || !found["d"] {
		t.Fatalf("missing paged entries: %#v", found)
	}
}

func TestHTTPNativePageIsScopedAndAcceptsDeletedCursor(t *testing.T) {
	backend, _ := newTestBackend(t, testConfig{})
	master := bytes.Repeat([]byte("m"), 32)
	handler, _ := NewHTTPHandler(backend, master)
	server := httptest.NewServer(handler)
	defer server.Close()
	token, _ := TokenForUser(master, "user")
	client, _ := NewHTTPBackend(HTTPConfig{Endpoint: server.URL, Token: token})
	scope := Scope{UserID: "user", WorkspaceID: "workspace", ProjectID: "project"}
	for _, id := range []string{"a", "b", "c"} {
		_, err := backend.ApplyProjectMemory(t.Context(), Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: id, Memory: api.ProjectMemory{ID: id, ProjectID: scope.ProjectID, Title: id, Content: id}})
		if err != nil {
			t.Fatal(err)
		}
	}
	first, err := client.PageProjectMemories(t.Context(), scope, PageQuery{Size: 1})
	if err != nil || len(first.Items) != 1 || first.NextCursor == "" {
		t.Fatalf("first=%+v %v", first, err)
	}
	row := first.Items[0]
	if _, err := backend.ApplyProjectMemory(t.Context(), Command{Operation: "project.memory.delete", Scope: scope, Memory: row, ExpectedRevision: row.Revision, IdempotencyKey: "delete"}); err != nil {
		t.Fatal(err)
	}
	second, err := client.PageProjectMemories(t.Context(), scope, PageQuery{Size: 1, Cursor: first.NextCursor})
	if err != nil || len(second.Items) != 1 || second.Items[0].ID == row.ID {
		t.Fatalf("second=%+v %v", second, err)
	}
	other := scope
	other.UserID = "other"
	if _, err := client.PageProjectMemories(t.Context(), other, PageQuery{Cursor: first.NextCursor}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross owner=%v", err)
	}
	if _, err := client.PageProjectMemories(t.Context(), scope, PageQuery{Cursor: first.NextCursor + "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid cursor=%v", err)
	}
}

func TestNativeLargeFactRemainsEditableThroughProjectHTTP(t *testing.T) {
	backend, err := newTestBackend(t, testConfig{})
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{UserID: "alice", WorkspaceID: "ws", ProjectID: "project"}
	body := strings.Repeat("fact", 10000)
	savedDoc, err := backend.store.Upsert(t.Context(), store.UpsertCommand{
		Scope: StoreScope(scope),
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/large.md",
			Type:         store.TypeFact,
			Enabled:      true,
			BodyMarkdown: body,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	value, err := projectEntry(scope, savedDoc)
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(value.Title)) > 200 || value.Content != body {
		t.Fatal("derived title truncated the body")
	}
	master := bytes.Repeat([]byte("m"), 32)
	handler, err := NewHTTPHandler(backend, master)
	if err != nil {
		t.Fatal(err)
	}
	token, _ := TokenForUser(master, "alice")
	server := httptest.NewServer(handler)
	defer server.Close()
	client, err := NewHTTPBackend(HTTPConfig{Endpoint: server.URL, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	value.Content += " edited"
	saved, err := client.ApplyProjectMemory(t.Context(), Command{Scope: scope, Operation: "project.memory.upsert", ExpectedRevision: value.Revision, IdempotencyKey: "edit-large", Memory: value})
	if err != nil || saved.Content != value.Content {
		t.Fatalf("large native fact cannot be edited: %+v %v", saved, err)
	}
}

func TestStoreBackendTargetedLookupByFusionIDAndExactDigest(t *testing.T) {
	backend, err := newTestBackend(t, testConfig{})
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{UserID: "alice", WorkspaceID: "ws", ProjectID: "project"}
	for i := range 40 {
		id := "project-" + strings.Repeat("0", 10) + string(rune('a'+(i%20))) + string(rune('0'+(i/20)))
		if _, err = backend.ApplyProjectMemory(t.Context(), Command{
			Operation:      "project.memory.upsert",
			Scope:          scope,
			IdempotencyKey: "seed-" + id,
			Memory:         api.ProjectMemory{ID: id, ProjectID: scope.ProjectID, Title: "标题-" + id, Content: "正文-" + id},
		}); err != nil {
			t.Fatal(err)
		}
	}
	targetID := "project-0000000000t1"
	byID, err := backend.PageProjectMemories(t.Context(), scope, PageQuery{ID: targetID, State: "enabled"})
	if err != nil || len(byID.Items) != 1 || byID.Items[0].ID != targetID {
		t.Fatalf("page by fusion_id = %+v, err=%v", byID, err)
	}
	byExact, err := backend.PageProjectMemories(t.Context(), scope, PageQuery{Query: "标题-" + targetID, ExactContent: "正文-" + targetID, State: "enabled"})
	if err != nil || len(byExact.Items) != 1 || byExact.Items[0].ID != targetID {
		t.Fatalf("page by fusion_exact = %+v, err=%v", byExact, err)
	}
	updated, err := backend.ApplyProjectMemory(t.Context(), Command{
		Operation:        "project.memory.upsert",
		Scope:            scope,
		ExpectedRevision: byID.Items[0].Revision,
		IdempotencyKey:   "update-" + targetID,
		Memory:           api.ProjectMemory{ID: targetID, ProjectID: scope.ProjectID, Title: "更新标题", Content: "更新正文"},
	})
	if err != nil || updated.Title != "更新标题" {
		t.Fatalf("update by fusion_id = %+v, err=%v", updated, err)
	}
	crossScope := scope
	crossScope.ProjectID = "other-project"
	empty, err := backend.PageProjectMemories(t.Context(), crossScope, PageQuery{ID: targetID, State: "enabled"})
	if err != nil || len(empty.Items) != 0 {
		t.Fatalf("cross-project lookup = %+v, err=%v", empty, err)
	}
}
