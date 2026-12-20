package memstore_test

import (
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/storetest"
)

func TestMemStoreConformance(t *testing.T) {
	storetest.Run(t, func(testing.TB) store.Store {
		return memstore.New()
	})
}

func TestMemStoreOpenViaRegistryAndSnapshot(t *testing.T) {
	s, err := store.Open(t.Context(), "memstore", nil)
	if err != nil {
		t.Fatalf("open memstore: %v", err)
	}
	defer func() { _ = s.Close() }()

	scope := store.Scope{Owner: "alice", Workspace: "ws", Project: "p1", Kind: "project"}
	if _, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelCore,
			VirtualPath:  "MEMORY.md",
			Type:         store.TypeInstruction,
			Enabled:      true,
			BodyMarkdown: store.RenderCorePersisted(store.CoreSections{Pinned: "- 铁律"}),
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/env.md",
			Title:        "环境",
			Enabled:      true,
			BodyMarkdown: "使用 Go 1.26",
		},
	}); err != nil {
		t.Fatal(err)
	}
	proj := s.(store.TreeProjector)
	files, err := proj.ExportScopeSnapshot(t.Context(), store.ReadChain{
		Writable: scope,
		Mounts:   []store.MountPoint{{MountAlias: "current", Scope: scope, ScopeLevel: 0}},
	})
	if err != nil || len(files) != 2 {
		t.Fatalf("unexpected snapshot files: %+v err=%v", files, err)
	}
}

func TestMemStoreAdditionalOperationsAndGuards(t *testing.T) {
	s := memstore.New()
	if s.Name() != "memstore" {
		t.Fatalf("unexpected driver name: %s", s.Name())
	}
	if err := s.Health(t.Context()); err != nil {
		t.Fatalf("expected healthy store, got %v", err)
	}

	scope := store.Scope{Owner: "bob", Workspace: "ws", Project: "p2", Kind: "project"}
	receipt := store.DeliveryReceipt{
		DeliveryKey: "deliver-1",
		ScopeDigest: "digest-1",
		Fingerprint: "fp-1",
		DocIDs:      []string{"mem-1"},
	}
	if err := s.RecordDelivery(t.Context(), receipt); err != nil {
		t.Fatalf("record delivery: %v", err)
	}
	rec, err := s.GetDelivery(t.Context(), "deliver-1")
	if err != nil || len(rec.DocIDs) != 1 || rec.DocIDs[0] != "mem-1" {
		t.Fatalf("get delivery failed: rec=%+v err=%v", rec, err)
	}
	if rec, err := s.GetDelivery(t.Context(), "missing"); err != nil || rec != nil {
		t.Fatalf("expected nil receipt for missing delivery, got rec=%+v err=%v", rec, err)
	}

	doc, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/cache.md",
			Title:        "缓存策略",
			BodyMarkdown: "本地缓存 TTL=15s",
			Enabled:      true,
			Metadata:     map[string]any{"tag": "perf"},
			SourceRef:    map[string]any{"conversationId": "conv-1", "messageId": "msg-1"},
		},
	})
	if err != nil {
		t.Fatalf("upsert failed: %v", err)
	}
	now := time.Now().UTC()
	if err := s.TouchRecalled(t.Context(), []string{doc.ID}, now); err != nil {
		t.Fatalf("touch recalled failed: %v", err)
	}
	got, err := s.GetByAgent(t.Context(), scope.Owner, "root", scope.Kind, doc.ID)
	if err != nil || got.LastRecalledAt == nil {
		t.Fatalf("expected last recalled timestamp, got %+v err=%v", got, err)
	}

	tree, err := s.ListTree(t.Context(), scope, store.TreeQuery{Prefix: "topics/"})
	if err != nil || len(tree) != 1 {
		t.Fatalf("unexpected list tree: %+v err=%v", tree, err)
	}
	page, err := s.ListPage(t.Context(), scope, store.ListQuery{Size: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("unexpected list page: %+v err=%v", page, err)
	}
	hits, err := s.Search(t.Context(), store.SearchQuery{
		Scope:          scope,
		Query:          "缓存 TTL",
		TopK:           5,
		Levels:         []store.Level{store.LevelTopic},
		MetadataFilter: map[string]any{"tag": "perf"},
	})
	if err != nil || len(hits) != 1 {
		t.Fatalf("unexpected search hits: %+v err=%v", hits, err)
	}
	agentPage, err := s.ListAgentPage(t.Context(), scope.Owner, "root", scope.Kind, store.ListQuery{Filters: map[string]any{"tag": "perf"}, Size: 10})
	if err != nil || len(agentPage.Items) != 1 {
		t.Fatalf("unexpected agent page: %+v err=%v", agentPage, err)
	}
	if _, err := s.CommitBatch(t.Context(), store.BatchCommit{
		Scope: scope,
		Deletes: []store.DeleteCommand{{
			Scope:            scope,
			ID:               doc.ID,
			ExpectedRevision: doc.Revision,
		}},
		Actor:  store.Actor{ID: "bob", Role: "user"},
		Reason: "batch delete",
	}); err != nil {
		t.Fatalf("batch delete failed: %v", err)
	}
	if _, err := s.GetByID(t.Context(), scope, doc.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after batch delete, got %v", err)
	}

	epOld, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/old.md",
			BodyMarkdown: "旧专题记录",
			Status:       store.StatusActive,
			Enabled:      true,
		},
	})
	if err != nil {
		t.Fatalf("upsert old topic: %v", err)
	}
	archived, err := s.ArchiveStaleDocs(t.Context(), time.Now().UTC().Add(time.Minute), 10)
	if err != nil || archived < 1 {
		t.Fatalf("expected archived >= 1, got %d err=%v", archived, err)
	}
	checkOld, err := s.GetByID(t.Context(), scope, epOld.ID)
	if err != nil || checkOld.Status != store.StatusArchived {
		t.Fatalf("expected archived status, got %+v err=%v", checkOld, err)
	}
	lv := store.LevelTopic
	archivedPage, err := s.ListPage(t.Context(), scope, store.ListQuery{Level: &lv, IncludeHidden: true, Size: 10})
	if err != nil || len(archivedPage.Items) == 0 {
		t.Fatalf("unexpected archived list page: %+v err=%v", archivedPage, err)
	}
	if err := s.SaveRecentMessages(t.Context(), "sess-extra", []store.RecentMessage{
		{Role: "user", Content: "m1"},
		{Role: "assistant", Content: "m2"},
	}, 1); err != nil {
		t.Fatalf("save recent messages: %v", err)
	}
	recent, err := s.ListRecentMessages(t.Context(), "sess-extra", 5)
	if err != nil || len(recent) != 1 || recent[0].Content != "m2" {
		t.Fatalf("unexpected recent messages: %+v err=%v", recent, err)
	}

	if err := s.Delete(t.Context(), scope, checkOld.ID, checkOld.Revision, store.Actor{ID: "bob", Role: "user"}); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if err := s.PurgeScope(t.Context(), scope, store.Actor{ID: "bob", Role: "user"}); err != nil {
		t.Fatalf("purge scope failed: %v", err)
	}
	if _, err := s.GetByPath(t.Context(), scope, "topics/cache.md"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after purge, got %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if err := s.Health(t.Context()); err != nil {
		t.Fatalf("expected healthy memstore, got %v", err)
	}
}
