package engine_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/engine"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/storepg"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	"github.com/jackc/pgx/v5/pgxpool"
)

// plainStore 仅暴露 store.Store 核心契约，屏蔽可选加速接口以验证顺序检索与单步 Upsert 回退路径。
type plainStore struct {
	store.Store
}

func TestCoreCacheAndContextualizeFallback(t *testing.T) {
	t.Parallel()
	_ = engine.NewCoreCache(0, 0, nil)
	engine.StartPGInvalidationListener(t.Context(), nil, nil, nil)

	ms := memstore.New()
	scope := store.Scope{Owner: "u1", Kind: "personal"}
	_, _ = ms.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelCore,
			VirtualPath:  "MEMORY.md",
			Type:         store.TypeInstruction,
			Enabled:      true,
			BodyMarkdown: store.RenderCorePersisted(store.CoreSections{Pinned: "- keep unit tests fast"}),
		},
	})

	cache := engine.NewCoreCache(time.Minute, 1, nil)
	eng, err := engine.NewEngine(engine.EngineConfig{
		Store: plainStore{Store: ms},
		Cache: cache,
	})
	if err != nil {
		t.Fatal(err)
	}
	res1, err := eng.Recall(t.Context(), engine.RecallRequest{
		ScopeInput: engine.ScopeInput{Owner: "u1", Kind: "personal"},
		Query:      "tests",
	})
	if err != nil || res1.RenderedCore == "" {
		t.Fatalf("expected core recall, got %+v err=%v", res1, err)
	}
	// 再次召回验证命中缓存；再覆盖写入另一 key 触发 capacity=1 LRU 淘汰
	res2, err := eng.Recall(t.Context(), engine.RecallRequest{
		ScopeInput: engine.ScopeInput{Owner: "u1", Kind: "personal"},
		Query:      "tests",
	})
	if err != nil || res2.RenderedCore != res1.RenderedCore {
		t.Fatalf("expected cache hit consistency: %+v", res2)
	}
	scope2 := store.Scope{Owner: "u2", Kind: "personal"}
	_, _ = ms.Upsert(t.Context(), store.UpsertCommand{
		Scope:    scope2,
		Document: store.Document{Level: store.LevelCore, VirtualPath: "MEMORY.md", Enabled: true, BodyMarkdown: "other"},
	})
	_, _ = eng.Recall(t.Context(), engine.RecallRequest{
		ScopeInput: engine.ScopeInput{Owner: "u2", Kind: "personal"},
		Query:      "other",
	})
	cache.Invalidate("")
	cache.Invalidate("personal:u2:::::")

	longPrev := strings.Repeat("PostgreSQL 连接池与慢查询优化参数 ", 6)
	out := engine.ContextualizeQuery(t.Context(), "它的超时多少？", []store.RecentMessage{
		{Role: "user", Content: longPrev},
	}, stubCompleter{fn: func(_ context.Context, _ chatbridge.CompletionRequest) (chatbridge.CompletionResult, error) {
		return chatbridge.CompletionResult{}, errors.New("timeout")
	}})
	if !strings.HasSuffix(out, "它的超时多少？") || len(out) > 160 {
		t.Fatalf("unexpected fallback rewrite: %q", out)
	}
}

func TestPlainStoreCompactionUpdateSupersedeAndSingleStepRoute(t *testing.T) {
	t.Parallel()
	ms := memstore.New()
	scope := store.Scope{Owner: "u2", Workspace: "ws2", Kind: "personal"}
	existing, err := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/cache.md",
			Title:        "Cache Policy",
			Summary:      "Redis TTL 15s",
			Type:         store.TypeFact,
			Enabled:      true,
			BodyMarkdown: "Use 15s TTL.",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.NewEngine(engine.EngineConfig{
		Store: plainStore{Store: ms},
		Completer: stubCompleter{fn: func(_ context.Context, req chatbridge.CompletionRequest) (chatbridge.CompletionResult, error) {
			sys := req.Messages[0].Content
			if strings.Contains(sys, "虚拟路径") {
				return chatbridge.CompletionResult{Content: `{"paths":["topics/cache.md"]}`}, nil
			}
			return chatbridge.CompletionResult{Content: `{
				"operations": [
					{"action":"update","targetId":"` + existing.ID + `","virtualPath":"topics/cache.md","title":"Cache Policy","summary":"Redis TTL 30s","type":"fact","bodyMarkdown":"Use 30s TTL.","evidenceQuote":"TTL 30s"},
					{"action":"supersede","targetId":"` + existing.ID + `","virtualPath":"topics/cache-v2.md","title":"Cache Policy v2","summary":"Memory TTL 60s","type":"fact","bodyMarkdown":"Use 60s TTL.","evidenceQuote":"TTL 60s"}
				]
			}`}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.FastWriteEpisode(t.Context(), engine.FastWriteRequest{
		Scope:     scope,
		Content:   "Updated TTL 30s then TTL 60s for LRU cache.",
		TrustTier: store.TrustOwnerExplicit,
	}); err != nil {
		t.Fatal(err)
	}
	rep, err := eng.CompactScope(t.Context(), engine.CompactRequest{Scope: scope, Force: true})
	if err != nil || len(rep.WrittenDocuments) < 2 {
		t.Fatalf("expected non-batch update/supersede commit, got %+v err=%v", rep, err)
	}
	routed, err := eng.Recall(t.Context(), engine.RecallRequest{
		ScopeInput:        engine.ScopeInput{Owner: "u2", Workspace: "ws2", Kind: "personal"},
		Query:             "completelyunmatchedtokenxyz",
		SingleStepNoTools: true,
	})
	if err != nil || len(routed.Hits) == 0 || routed.Hits[0].Channel != "index_router" {
		t.Fatalf("expected SingleStep index router fallback hit, got %+v err=%v", routed, err)
	}
}

func TestPromoteToBaseValidationAndHumanApproval(t *testing.T) {
	t.Parallel()
	if !engine.RequiresHumanApproval("automation") || !engine.RequiresHumanApproval("role") || engine.RequiresHumanApproval("project") {
		t.Fatalf("unexpected RequiresHumanApproval classification")
	}
	ms := memstore.New()
	fromScope := store.Scope{Owner: "alice", Workspace: "ws-1", Project: "p1", Kind: "project"}
	autoBase := store.Scope{Owner: "ws-1", Workspace: "ws-1", Agent: "flow-1", Kind: "automation"}
	if _, err := engine.PromoteToBase(t.Context(), nil, fromScope, "id", autoBase, store.Actor{}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected ErrInvalid on nil store, got %v", err)
	}
	coreDoc, _ := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope:    fromScope,
		Document: store.Document{Level: store.LevelCore, VirtualPath: "MEMORY.md", Enabled: true, BodyMarkdown: "core"},
	})
	if _, err := engine.PromoteToBase(t.Context(), ms, fromScope, coreDoc.ID, autoBase, store.Actor{}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected ErrInvalid on core promotion, got %v", err)
	}
	topicDoc, _ := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope:    fromScope,
		Document: store.Document{Level: store.LevelTopic, VirtualPath: "topics/ops.md", Title: "Ops", Enabled: true, BodyMarkdown: "v1"},
	})
	if same, err := engine.PromoteToBase(t.Context(), ms, fromScope, topicDoc.ID, fromScope, store.Actor{}); err != nil || same.ID != topicDoc.ID {
		t.Fatalf("expected same-scope no-op, got %+v err=%v", same, err)
	}
	p1, err := engine.PromoteToBase(t.Context(), ms, fromScope, topicDoc.ID, autoBase, store.Actor{ID: "alice"})
	if err != nil || p1.ReviewState != store.ReviewApproved {
		t.Fatalf("expected ReviewApproved on automation promote, got %+v err=%v", p1, err)
	}
	p2, err := engine.PromoteToBase(t.Context(), ms, fromScope, topicDoc.ID, autoBase, store.Actor{ID: "alice"})
	if err != nil || p2.Revision <= p1.Revision {
		t.Fatalf("expected revision increment on existing promote overwrite, got %+v err=%v", p2, err)
	}
}

func TestEnginePostgresAdvisoryLockAndInvalidationListener(t *testing.T) {
	if os.Getenv("FUSION_TEST_DATABASE_URL") == "" {
		t.Skip("FUSION_TEST_DATABASE_URL 未设置")
	}
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := storepg.EnsureSchema(t.Context(), pool, storepg.DefaultSchema); err != nil {
		t.Fatal(err)
	}
	st, err := storepg.New(pool, storepg.Config{Schema: storepg.DefaultSchema})
	if err != nil {
		t.Fatal(err)
	}
	cache := engine.NewCoreCache(time.Minute, 16, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	engine.StartPGInvalidationListener(ctx, pool, cache, nil)

	eng, err := engine.NewEngine(engine.EngineConfig{
		Store:  st,
		PGPool: pool,
		Cache:  cache,
		Completer: stubCompleter{fn: func(_ context.Context, _ chatbridge.CompletionRequest) (chatbridge.CompletionResult, error) {
			return chatbridge.CompletionResult{Content: `{
				"operations":[{"action":"add","virtualPath":"topics/pg.md","title":"PG","summary":"PG lock","type":"fact","bodyMarkdown":"PG advisory lock works.","evidenceQuote":"PG advisory lock"}]
			}`}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	scope := store.Scope{Owner: "pg-user", Kind: "personal"}
	if _, err := eng.FastWriteEpisode(t.Context(), engine.FastWriteRequest{
		Scope:     scope,
		Content:   "PG advisory lock works properly.",
		TrustTier: store.TrustOwnerExplicit,
	}); err != nil {
		t.Fatal(err)
	}
	rep, err := eng.CompactScope(t.Context(), engine.CompactRequest{Scope: scope, Force: true})
	if err != nil || len(rep.WrittenDocuments) == 0 {
		t.Fatalf("expected PG compaction success, got %+v err=%v", rep, err)
	}
}
