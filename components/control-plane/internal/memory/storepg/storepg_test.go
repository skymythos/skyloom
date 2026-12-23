package storepg

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/storetest"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestBuildSchemaDDLAndValidation(t *testing.T) {
	if err := EnsureSchema(t.Context(), nil, ""); err == nil {
		t.Fatal("expected error for nil pool")
	}
	ddl := buildSchemaDDL(DefaultSchema)
	for _, want := range []string{
		"CREATE SCHEMA IF NOT EXISTS fusion_agent_memory",
		"fusion_agent_memory.fusion_memory_docs",
		"fusion_agent_memory.fusion_memory_versions",
		"fusion_agent_memory.fusion_memory_deliveries",
		"fusion_agent_memory.fusion_memory_recent_messages",
		"fusion_agent_memory.fusion_memory_access",
		"WITH (fillfactor = 70)",
		"uq_fmd_scope_path_canonical",
		"idx_fmd_hot_l1_recall",
		"idx_fmd_search_tsv",
		"USING GIN (search_tsv)",
		"ON DELETE SET NULL",
	} {
		if !strings.Contains(ddl, want) {
			t.Fatalf("DDL missing %q", want)
		}
	}
	if _, err := New(nil, Config{}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for nil pool, got %v", err)
	}
	if !validSchemaPattern.MatchString(DefaultSchema) || validSchemaPattern.MatchString("BAD-SCHEMA;") {
		t.Fatal("unexpected schema pattern check result")
	}
	var nilStore *Store
	if err := nilStore.Health(t.Context()); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for nil store, got %v", err)
	}
}

func TestHelpersAccessThrottleAndSQLBuilders(t *testing.T) {
	if !errors.Is(mapPGError(pgx.ErrNoRows), store.ErrNotFound) {
		t.Fatal("expected ErrNotFound for ErrNoRows")
	}
	if !errors.Is(mapPGError(&pgconn.PgError{Code: "23505"}), store.ErrConflict) {
		t.Fatal("expected ErrConflict for 23505")
	}
	if nullableUUID("  ") != nil {
		t.Fatal("expected nil for empty uuid")
	}
	raw, err := encodeJSONBytes(nil, "{}")
	if err != nil || string(raw) != "{}" {
		t.Fatalf("unexpected fallback encode: %s %v", raw, err)
	}
	decoded, err := decodeJSONMap([]byte(`{}`))
	if err != nil || decoded != nil {
		t.Fatalf("expected nil map for empty json, got %v %v", decoded, err)
	}

	id1 := uuid.NewString()
	id2 := uuid.NewString()
	th := newAccessThrottle(time.Hour)
	now := time.Now().UTC()
	due1 := th.filterDue([]string{id1, id1, "bad-uuid", id2}, now)
	if len(due1) != 2 {
		t.Fatalf("expected 2 unique valid uuids, got %v", due1)
	}
	if len(th.filterDue([]string{id1}, now.Add(10*time.Minute))) != 0 {
		t.Fatal("expected throttled second touch within window")
	}
	if len(th.filterDue([]string{id1}, now.Add(2*time.Hour))) != 1 {
		t.Fatal("expected due after throttle window")
	}

	s := &Store{schema: DefaultSchema, notifyChannel: defaultNotifyChannel}
	sql, args, err := s.buildMultiScopeSearchSQL(store.MultiScopeQuery{
		Mounts: []store.MountPoint{
			{MountAlias: "current", Scope: store.Scope{Owner: "u1", Kind: "project"}, ScopeLevel: 0},
		},
		Query:         "回滚 pgx/v5",
		TopK:          5,
		Types:         []store.MemoryType{store.TypeMethod},
		MinSeqByScope: map[string]int64{scopeDigest(store.Scope{Owner: "u1", Kind: "project"}): 42},
	}, []string{"回滚", "pgx/v5"}, "", false, now)
	if err != nil || len(args) == 0 || !strings.Contains(sql, "plainto_tsquery") {
		t.Fatalf("unexpected lexical SQL: err=%v sql=%s", err, sql)
	}
	sqlSingle, _, err := s.buildMultiScopeSearchSQL(store.MultiScopeQuery{
		Mounts: []store.MountPoint{{MountAlias: "current", Scope: store.Scope{Owner: "u1", Kind: "project"}, ScopeLevel: 0}},
		Query:  "锁",
	}, nil, "锁", true, now)
	if err != nil || !strings.Contains(sqlSingle, "head_tokens LIKE") {
		t.Fatalf("unexpected single han SQL: err=%v sql=%s", err, sqlSingle)
	}

	var qa queryArgs
	lv := store.LevelTopic
	if err := appendListFilters(&qa, "d.", store.ListQuery{
		Cursor: id1, Level: &lv, Filters: map[string]any{"k": "v"},
	}, now); err != nil {
		t.Fatalf("appendListFilters failed: %v", err)
	}
	if _, err := validateOptionalCursor("bad"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad cursor, got %v", err)
	}
	scoreCur := computeHybridLexScore(store.Document{UpdatedAt: now}, 0.5, 0, now)
	scoreBase := computeHybridLexScore(store.Document{UpdatedAt: now.Add(-60 * 24 * time.Hour)}, 0.5, 1, now)
	if scoreCur <= scoreBase {
		t.Fatalf("expected current fresher doc to score higher: %v <= %v", scoreCur, scoreBase)
	}
}

func TestStorePGConformance(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := EnsureSchema(t.Context(), pool, DefaultSchema); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSchema(t.Context(), pool, DefaultSchema); err != nil {
		t.Fatal(err)
	}
	s, err := New(pool, Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Health(t.Context()); err != nil {
		t.Fatalf("health check failed: %v", err)
	}
	storetest.Run(t, func(testing.TB) store.Store {
		return s
	})

	// 补充覆盖 ListTree、ListAgentPage、ExportScopeSnapshot、WithTx 与 ArchiveStaleDocs
	extraScope := store.Scope{Owner: "pg-extra", Agent: "root", Workspace: "ws", Project: "p", Kind: "project"}
	if _, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope: extraScope,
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
	topicDoc, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope: extraScope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/pg.md",
			Title:        "PG 约定",
			Enabled:      true,
			BodyMarkdown: "使用 STORED tsvector",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.LexicalSearch(t.Context(), store.MultiScopeQuery{
		Mounts: []store.MountPoint{{MountAlias: "current", Scope: extraScope, ScopeLevel: 0}},
		Query:  "tsvector",
		TopK:   5,
	}); err != nil {
		t.Fatal(err)
	}
	tree, err := s.ListTree(t.Context(), extraScope, store.TreeQuery{Prefix: "topics/"})
	if err != nil || len(tree) != 1 || tree[0].DocID != topicDoc.ID {
		t.Fatalf("unexpected tree: %+v err=%v", tree, err)
	}
	agentPage, err := s.ListAgentPage(t.Context(), extraScope.Owner, "root", extraScope.Kind, store.ListQuery{Size: 10})
	if err != nil || len(agentPage.Items) < 2 {
		t.Fatalf("unexpected agent page: %+v err=%v", agentPage, err)
	}
	snap, err := s.ExportScopeSnapshot(t.Context(), store.ReadChain{Writable: extraScope})
	if err != nil || len(snap) != 2 {
		t.Fatalf("unexpected snapshot: %+v err=%v", snap, err)
	}
	if err := s.RecordDelivery(t.Context(), store.DeliveryReceipt{DeliveryKey: "pg-deliv", ScopeDigest: "d", Fingerprint: "f", DocIDs: []string{topicDoc.ID}}); err != nil {
		t.Fatal(err)
	}
	if rec, err := s.GetDelivery(t.Context(), "pg-deliv"); err != nil || rec == nil || rec.Fingerprint != "f" {
		t.Fatalf("unexpected delivery: %+v err=%v", rec, err)
	}
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	txStore := s.WithTx(tx)
	if archived, err := txStore.ArchiveStaleDocs(t.Context(), time.Now().UTC().Add(time.Minute), 10); err != nil || archived < 1 {
		t.Fatalf("expected archived >= 1 in tx, got %d err=%v", archived, err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
