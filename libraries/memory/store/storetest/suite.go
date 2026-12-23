// Package storetest 为所有可插拔 Store 驱动提供黑盒一致性测试套件。
package storetest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// Run 执行完整的 Store SPI 与可选能力黑盒一致性验证。
func Run(t *testing.T, factory func(testing.TB) store.Store) {
	t.Helper()
	t.Run("ScopeIsolationAndCAS", func(t *testing.T) { testScopeIsolationAndCAS(t, factory(t)) })
	t.Run("CanonicalPathAndProposalCoexistence", func(t *testing.T) { testPathAndProposals(t, factory(t)) })
	t.Run("PaginationHistoryAndRecentMessages", func(t *testing.T) { testPaginationAndHistory(t, factory(t)) })
	t.Run("SearchCJKIdentifiersAndMultiScope", func(t *testing.T) { testSearchCapabilities(t, factory(t)) })
	t.Run("TransactionalBatchAndPurgeSafety", func(t *testing.T) { testBatchAndPurge(t, factory(t)) })
}

func testScopeIsolationAndCAS(t *testing.T, s store.Store) {
	ctx := t.Context()
	alice := store.Scope{Owner: "alice", Workspace: "ws-1", Project: "proj-1", Kind: "project"}
	bob := store.Scope{Owner: "bob", Workspace: "ws-1", Project: "proj-1", Kind: "project"}

	doc, err := s.Upsert(ctx, store.UpsertCommand{
		Scope: alice,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/ports.md",
			Title:        "端口约定",
			Summary:      "控制面监听 8080",
			Type:         store.TypeMethod,
			Enabled:      true,
			BodyMarkdown: "## When\n启动本地服务\n## How\n使用 :8080\n## Verify\n请求 /healthz",
		},
	})
	if err != nil || doc.Revision != 1 || doc.StructuredPayload["verify"] != "请求 /healthz" {
		t.Fatalf("unexpected upsert result: %+v err=%v", doc, err)
	}
	verifyIsolationAndCAS(t, s, ctx, alice, bob, doc)
	verifyUpdateAndDeleteCAS(t, s, ctx, alice, doc)
}

func verifyIsolationAndCAS(t *testing.T, s store.Store, ctx context.Context, alice, bob store.Scope, doc store.Document) {
	t.Helper()
	if _, err := s.GetByID(ctx, bob, doc.ID); !errors.Is(err, store.ErrForbidden) {
		t.Fatalf("expected ErrForbidden cross-owner GetByID, got %v", err)
	}
	if _, err := s.Upsert(ctx, store.UpsertCommand{
		Scope: alice, ExpectedRevision: 999, Document: doc,
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict on stale revision, got %v", err)
	}
}

func verifyUpdateAndDeleteCAS(t *testing.T, s store.Store, ctx context.Context, alice store.Scope, doc store.Document) {
	t.Helper()
	doc.BodyMarkdown += "\n## Pitfall\n不要占 8001"
	updated, err := s.Upsert(ctx, store.UpsertCommand{
		Scope: alice, ExpectedRevision: doc.Revision, Document: doc,
	})
	if err != nil || updated.Revision != 2 {
		t.Fatalf("expected revision 2, got %+v err=%v", updated, err)
	}
	if err := s.Delete(ctx, alice, updated.ID, 1, store.Actor{ID: "alice"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict on stale delete, got %v", err)
	}
	if err := s.Delete(ctx, alice, updated.ID, updated.Revision, store.Actor{ID: "alice"}); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if _, err := s.GetByID(ctx, alice, updated.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func testPathAndProposals(t *testing.T, s store.Store) {
	ctx := t.Context()
	flowScope := store.Scope{Owner: "automation:ws", Agent: "flow-1", Workspace: "ws", Kind: "automation"}
	live, err := s.Upsert(ctx, store.UpsertCommand{
		Scope: flowScope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "methods/sync.md",
			Title:        "同步方法",
			Type:         store.TypeMethod,
			Status:       store.StatusActive,
			ReviewState:  store.ReviewApproved,
			Enabled:      true,
			BodyMarkdown: "当前正式步骤",
		},
	})
	if err != nil {
		t.Fatalf("create live failed: %v", err)
	}
	// 同路径再创建第二个正式生效主干文档必须冲突
	if _, err := s.Upsert(ctx, store.UpsertCommand{
		Scope: flowScope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "methods/sync.md",
			Status:       store.StatusActive,
			ReviewState:  store.ReviewApproved,
			Enabled:      true,
			BodyMarkdown: "冲突主干",
		},
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict for duplicate canonical path, got %v", err)
	}
	// 待审修订提案允许与现役文档同路径共存
	proposal, err := s.Upsert(ctx, store.UpsertCommand{
		Scope: flowScope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "methods/sync.md",
			Status:       store.StatusActive,
			ReviewState:  store.ReviewCandidate,
			TargetDocID:  live.ID,
			Enabled:      true,
			BodyMarkdown: "候选新版步骤",
		},
	})
	if err != nil || proposal.TargetDocID != live.ID {
		t.Fatalf("expected candidate proposal coexistence, got %+v err=%v", proposal, err)
	}
	got, err := s.GetByPath(ctx, flowScope, "methods/sync.md")
	if err != nil || got.ID != live.ID {
		t.Fatalf("expected GetByPath to prefer canonical live doc %s, got %+v err=%v", live.ID, got, err)
	}
}

func testPaginationAndHistory(t *testing.T, s store.Store) {
	ctx := t.Context()
	scope := store.Scope{Owner: "emp-owner", Agent: "emp-1", Workspace: "ws", Project: "p1", Kind: "employee"}
	targetID := seedSampleTopics(t, s, ctx, scope, 5)
	verifyListPagination(t, s, ctx, scope, 5)
	verifyHistoryAndAgentLookup(t, s, ctx, scope, targetID)
	verifyRecentMessagesWindow(t, s, ctx)
}

func seedSampleTopics(t *testing.T, s store.Store, ctx context.Context, scope store.Scope, n int) string {
	t.Helper()
	var targetID string
	for i := range n {
		d, err := s.Upsert(ctx, store.UpsertCommand{
			Scope: scope,
			Document: store.Document{
				Level: store.LevelTopic, VirtualPath: "topics/doc-" + string(rune('a'+i)) + ".md",
				Title: "doc", Enabled: true, BodyMarkdown: "body " + string(rune('a'+i)),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		targetID = d.ID
	}
	return targetID
}

func verifyListPagination(t *testing.T, s store.Store, ctx context.Context, scope store.Scope, want int) {
	t.Helper()
	seen := map[string]bool{}
	for cursor := ""; ; {
		p, err := s.ListPage(ctx, scope, store.ListQuery{Cursor: cursor, Size: 2})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range p.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate paged id %s", item.ID)
			}
			seen[item.ID] = true
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	if len(seen) != want {
		t.Fatalf("expected %d paged items, got %d", want, len(seen))
	}
}

func verifyHistoryAndAgentLookup(t *testing.T, s store.Store, ctx context.Context, scope store.Scope, targetID string) {
	t.Helper()
	hist, err := s.HistoryPage(ctx, scope, targetID, "", 16)
	if err != nil || len(hist.Items) != 1 || hist.Items[0].Revision != 1 {
		t.Fatalf("unexpected history: %+v err=%v", hist, err)
	}
	if _, err := s.GetByAgent(ctx, "emp-owner", "emp-1", "employee", targetID); err != nil {
		t.Fatalf("GetByAgent failed: %v", err)
	}
}

func verifyRecentMessagesWindow(t *testing.T, s store.Store, ctx context.Context) {
	t.Helper()
	msgs := []store.RecentMessage{
		{Role: "user", Content: "m1"}, {Role: "assistant", Content: "m2"},
		{Role: "user", Content: "m3"}, {Role: "assistant", Content: "m4"},
	}
	if err := s.SaveRecentMessages(ctx, "s1", msgs, 3); err != nil {
		t.Fatal(err)
	}
	gotMsgs, err := s.ListRecentMessages(ctx, "s1", 10)
	if err != nil || len(gotMsgs) != 3 || gotMsgs[0].Content != "m2" || gotMsgs[2].Content != "m4" {
		t.Fatalf("unexpected recent messages: %+v err=%v", gotMsgs, err)
	}
}

func testSearchCapabilities(t *testing.T, s store.Store) {
	ctx := t.Context()
	projScope := store.Scope{Owner: "u1", Agent: "emp-1", Workspace: "ws", Project: "p1", Kind: "employee"}
	globalScope := store.Scope{Owner: "u1", Agent: "emp-1", Kind: "employee"}
	seedSearchFixtures(t, s, ctx, projScope, globalScope)
	verifyLexicalQueries(t, s, ctx, projScope)
	verifyMultiScopeSearch(t, s, ctx, projScope, globalScope)
}

func seedSearchFixtures(t *testing.T, s store.Store, ctx context.Context, projScope, globalScope store.Scope) {
	t.Helper()
	_, err := s.Upsert(ctx, store.UpsertCommand{
		Scope: projScope,
		Document: store.Document{
			Level: store.LevelTopic, VirtualPath: "methods/rollback.md", Title: "流量排空与回滚",
			Summary: "发布异常时先排空流量再回滚镜像", Type: store.TypeMethod, Enabled: true,
			BodyMarkdown: "使用 pgx/v5 与 --strict 检查状态后执行回滚。",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Upsert(ctx, store.UpsertCommand{
		Scope: globalScope,
		Document: store.Document{
			Level: store.LevelTopic, VirtualPath: "methods/ledger.md", Title: "全局对账步骤",
			Summary: "跨项目对账金额", Type: store.TypeMethod, Enabled: true, BodyMarkdown: "核对总账单与子账目。",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func verifyLexicalQueries(t *testing.T, s store.Store, ctx context.Context, projScope store.Scope) {
	t.Helper()
	for _, q := range []string{"回滚", "pgx/v5", "--strict"} {
		hits, err := s.Search(ctx, store.SearchQuery{Scope: projScope, Query: q, TopK: 5})
		if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Document.VirtualPath, "rollback.md") {
			t.Fatalf("search %q failed: %+v err=%v", q, hits, err)
		}
	}
	hits, err := s.Search(ctx, store.SearchQuery{Scope: projScope, Query: "锁", TopK: 5})
	if err != nil || len(hits) != 0 {
		t.Fatalf("expected zero hits for single han, got %+v err=%v", hits, err)
	}
}

func verifyMultiScopeSearch(t *testing.T, s store.Store, ctx context.Context, projScope, globalScope store.Scope) {
	t.Helper()
	ms, ok := s.(store.MultiScopeSearcher)
	if !ok {
		return
	}
	hits, err := ms.SearchMultiScope(ctx, store.MultiScopeQuery{
		Mounts: []store.MountPoint{
			{MountAlias: "current", Scope: projScope, ScopeLevel: 0},
			{MountAlias: "shared/global", Scope: globalScope, ScopeLevel: 1, ReadOnly: true},
		},
		Query: "回滚 对账", TopK: 10,
	})
	if err != nil || len(hits) != 2 {
		t.Fatalf("multi-scope search expected 2 hits, got %+v err=%v", hits, err)
	}
}

func testBatchAndPurge(t *testing.T, s store.Store) {
	ctx := t.Context()
	scope := store.Scope{Owner: "u2", Workspace: "ws", Project: "p2", Kind: "project"}
	oldDoc, epDoc := seedBatchFixtureDocs(t, s, ctx, scope)
	verifyTransactionalBatch(t, s, ctx, scope, oldDoc, epDoc)
	if tracker, ok := s.(store.AccessTracker); ok {
		if err := tracker.TouchRecalled(ctx, []string{oldDoc.ID}, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PurgeScope(ctx, scope, store.Actor{ID: "u2"}); err != nil {
		t.Fatalf("PurgeScope failed: %v", err)
	}
	if _, err := s.GetByID(ctx, scope, epDoc.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after purge, got %v", err)
	}
}

func seedBatchFixtureDocs(t *testing.T, s store.Store, ctx context.Context, scope store.Scope) (store.Document, store.Document) {
	t.Helper()
	oldDoc, err := s.Upsert(ctx, store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level: store.LevelTopic, VirtualPath: "topics/old.md", Title: "旧约定", Enabled: true, BodyMarkdown: "旧规则",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	epDoc, err := s.Upsert(ctx, store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level: store.LevelEpisode, VirtualPath: "episodes/2026-12/001.md", Enabled: true, BodyMarkdown: "新证据替代旧规则",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return oldDoc, epDoc
}

func verifyTransactionalBatch(t *testing.T, s store.Store, ctx context.Context, scope store.Scope, oldDoc, epDoc store.Document) {
	t.Helper()
	txStore, ok := s.(store.TransactionalStore)
	if !ok {
		return
	}
	newCmd := store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			ID: "00000000-0000-4000-8000-000000000099", Level: store.LevelTopic,
			VirtualPath: "topics/new.md", Title: "新约定", Enabled: true, BodyMarkdown: "新规则",
		},
	}
	batch := store.BatchCommit{
		Scope: scope, Upserts: []store.UpsertCommand{newCmd},
		Supersedes:    []store.SupersedeLink{{OldDocID: oldDoc.ID, ExpectedRevision: oldDoc.Revision, NewDocID: newCmd.Document.ID}},
		MarkCompacted: []store.CompactedLink{{EpisodeDocID: epDoc.ID, TargetDocID: newCmd.Document.ID}},
		Delivery:      &store.DeliveryReceipt{DeliveryKey: "deliv-1", Fingerprint: "fp-1", DocIDs: []string{newCmd.Document.ID}},
		Actor:         store.Actor{ID: "compactor"}, Reason: "compact",
	}
	res, err := txStore.CommitBatch(ctx, batch)
	if err != nil || len(res.Documents) != 1 {
		t.Fatalf("CommitBatch failed: %+v err=%v", res, err)
	}
	if err := s.Delete(ctx, scope, newCmd.Document.ID, 1, store.Actor{ID: "u2"}); err != nil {
		t.Fatal(err)
	}
	replay, err := txStore.CommitBatch(ctx, batch)
	if err != nil || len(replay.Documents) != 0 {
		t.Fatalf("replay resurrected deleted doc: %+v err=%v", replay, err)
	}
}
