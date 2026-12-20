package migrator_test

import (
	"maps"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/migrator"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMapLegacyRowScopesAndAutoCompactRules(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)

	groupRow, err := migrator.MapLegacyRow(migrator.LegacyRow{
		ID: "11111111-1111-1111-1111-111111111111",
		Payload: map[string]any{
			"user_id":     "alice",
			"run_id":      "groupchat:room-1",
			"data":        "Team prefers releasing on Tuesday mornings.",
			"category":    "fact",
			"audience_id": "room-1",
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if groupRow.AutoCompact || groupRow.Document.Scope.Kind != "groupchat" || groupRow.Document.Scope.AudienceKind != "shared" {
		t.Fatalf("unexpected groupchat mapping: %+v", groupRow)
	}

	autoApproved, err := migrator.MapLegacyRow(migrator.LegacyRow{
		ID: "22222222-2222-2222-2222-222222222222",
		Payload: map[string]any{
			"user_id":         "workspace:ws-1",
			"agent_id":        "invoice-flow",
			"run_id":          "automation-scope",
			"review_state":    "approved",
			"data":            "Reconcile invoice totals against ledger.",
			"expiration_date": "2027-12-31",
			"kind":            "method",
			"superseded_by":   "33333333-3333-3333-3333-333333333333",
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if autoApproved.AutoCompact || autoApproved.Document.ReviewState != store.ReviewApproved || autoApproved.Document.Status != store.StatusSuperseded {
		t.Fatalf("unexpected approved automation mapping: %+v", autoApproved)
	}
	if autoApproved.Document.ExpiresAt == nil || autoApproved.Document.Type != store.TypeMethod {
		t.Fatalf("expected expires_at and method type: %+v", autoApproved.Document)
	}
}

func TestMigratorRunPostgresStrategyBEndToEnd(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	// 验证源表不存在时安全返回提示而非失败
	emptyRep, err := migrator.Run(t.Context(), pool, migrator.Options{SourceSchema: "fusion_memory", TargetSchema: "fusion_agent_memory"})
	if err != nil || emptyRep.MissingSourceNote == "" {
		t.Fatalf("expected missing source note, got rep=%+v err=%v", emptyRep, err)
	}

	// 构造旧 Mem0 Schema 与隔离数据
	oldID := uuid.NewString()
	newID := uuid.NewString()
	histID := uuid.NewString()
	setupSQL := `
		CREATE SCHEMA fusion_memory;
		CREATE TABLE fusion_memory.fusion_mem0_memories (id UUID PRIMARY KEY, payload JSONB NOT NULL);
		CREATE TABLE fusion_memory.mem0_history (
			sequence BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			id UUID NOT NULL UNIQUE,
			memory_id TEXT NOT NULL,
			old_memory TEXT,
			new_memory TEXT,
			event TEXT NOT NULL,
			created_at TIMESTAMPTZ,
			updated_at TIMESTAMPTZ,
			is_deleted INTEGER NOT NULL DEFAULT 0,
			actor_id TEXT,
			role TEXT
		);
		CREATE TABLE fusion_memory.mem0_recent_messages (
			sequence BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			session_scope TEXT NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			name TEXT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);`
	if _, err := pool.Exec(t.Context(), setupSQL); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO fusion_memory.fusion_mem0_memories (id, payload) VALUES ($1, $2), ($3, $4)`,
		oldID, fmtPayload(oldID, "alice", "Run unit tests first.", map[string]any{"superseded_by": newID, "category": "preference"}),
		newID, fmtPayload(newID, "alice", "Run go test -race before commit.", map[string]any{"category": "preference"}),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO fusion_memory.mem0_history (id, memory_id, old_memory, new_memory, event, actor_id, role) VALUES ($1, $2, '', 'Run unit tests first.', 'ADD', 'alice', 'user')`,
		histID, oldID,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO fusion_memory.mem0_recent_messages (session_scope, role, content) VALUES ('u:alice:chat:1', 'user', 'remember tests')`,
	); err != nil {
		t.Fatal(err)
	}

	dryRep, err := migrator.Run(t.Context(), pool, migrator.Options{DryRun: true})
	if err != nil || dryRep.MigratedDocs != 2 {
		t.Fatalf("dry run failed: %+v err=%v", dryRep, err)
	}

	rep, err := migrator.Run(t.Context(), pool, migrator.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.MigratedDocs != 2 || rep.LinkedSupersedes != 1 || rep.MigratedVersions != 1 || rep.MigratedMessages != 1 || !rep.Vacuumed {
		t.Fatalf("unexpected migration report: %+v", rep)
	}

	// 二次重跑必须保持幂等（迁移文档与近期消息均不重复增长）
	rep2, err := migrator.Run(t.Context(), pool, migrator.Options{SkipVacuum: true})
	if err != nil || rep2.MigratedDocs != 0 || rep2.MigratedMessages != 0 {
		t.Fatalf("expected idempotent second run, got %+v err=%v", rep2, err)
	}

	var linked string
	if err := pool.QueryRow(t.Context(), `SELECT superseded_by::text FROM fusion_agent_memory.fusion_memory_docs WHERE id = $1`, oldID).Scan(&linked); err != nil || linked != newID {
		t.Fatalf("expected superseded_by=%s, got %q err=%v", newID, linked, err)
	}
}

func TestMigratorMappingEdgeCasesAndErrors(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)

	if _, err := migrator.Run(t.Context(), nil, migrator.Options{}); err == nil {
		t.Fatalf("expected error on nil pool")
	}
	if _, err := migrator.MapLegacyRow(migrator.LegacyRow{ID: "  ", Payload: map[string]any{"data": "x"}}, now); err == nil {
		t.Fatalf("expected error on blank ID")
	}
	if _, err := migrator.MapLegacyRow(migrator.LegacyRow{ID: uuid.NewString(), Payload: nil}, now); err == nil {
		t.Fatalf("expected error on nil payload")
	}
	if os.Getenv("FUSION_TEST_DATABASE_URL") != "" {
		pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
		if err == nil {
			defer pool.Close()
			if _, err := migrator.Run(t.Context(), pool, migrator.Options{SourceSchema: "BAD-SCHEMA"}); err == nil {
				t.Fatalf("expected invalid schema error")
			}
		}
	}

	projRow, err := migrator.MapLegacyRow(migrator.LegacyRow{
		ID: uuid.NewString(),
		Payload: map[string]any{
			"user_id":      "u1",
			"project_id":   "proj-9",
			"data":         strings.Repeat("x", 200),
			"review_state": "rejected",
			"revision":     float64(4),
			"created_at":   "2026-12-01T10:00:00Z",
			"enabled":      false,
		},
	}, now)
	if err != nil || projRow.Document.Scope.Kind != "project" || projRow.Document.ReviewState != store.ReviewRejected || projRow.Document.Revision != 4 || len(projRow.Document.Summary) != 160 {
		t.Fatalf("unexpected project row mapping: %+v err=%v", projRow, err)
	}

	empRow, err := migrator.MapLegacyRow(migrator.LegacyRow{
		ID: uuid.NewString(),
		Payload: map[string]any{
			"user_id":      "u1",
			"agent_id":     "emp-42",
			"review_state": "candidate",
			"data":         "Handle rollback checks first.",
			"revision":     int64(2),
		},
	}, now)
	if err != nil || empRow.Document.Scope.Kind != "employee" || empRow.Document.ReviewState != store.ReviewCandidate || empRow.Document.Revision != 2 {
		t.Fatalf("unexpected employee row mapping: %+v err=%v", empRow, err)
	}
}

func TestMapLegacyRowFusionScopeEmployeeAndUTF8Summary(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	longChinese := strings.Repeat("中文经验记忆内容", 30)

	row, err := migrator.MapLegacyRow(migrator.LegacyRow{
		ID: uuid.NewString(),
		Payload: map[string]any{
			"user_id":  "fusion:874dc42a55edbeaf5218",
			"agent_id": "root",
			"data":     longChinese,
			"fusion_scope": map[string]any{
				"owner":     "1e065c22-a7fd-4cd8-ad54-e250f7bdab25",
				"agent":     "7e06602a-5e59-4e0b-9aa5-69db18adcb37",
				"workspace": "31137e65-a048-4b47-813f-1501ad34feee",
				"project":   "",
				"audience":  "personal",
				"kind":      "employee",
			},
			"employee": map[string]any{
				"excluded": true,
				"experience": map[string]any{
					"title": "飞书机器人接入推荐验证步骤",
					"kind":  "method",
					"state": "candidate",
				},
			},
		},
	}, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	doc := row.Document
	if doc.Scope.Owner != "1e065c22-a7fd-4cd8-ad54-e250f7bdab25" ||
		doc.Scope.Agent != "7e06602a-5e59-4e0b-9aa5-69db18adcb37" ||
		doc.Scope.Workspace != "31137e65-a048-4b47-813f-1501ad34feee" ||
		doc.Scope.AudienceKind != "personal" ||
		doc.Scope.Kind != "employee" {
		t.Fatalf("unexpected fusion_scope mapping: %+v", doc.Scope)
	}
	if doc.Title != "飞书机器人接入推荐验证步骤" || doc.Type != store.TypeMethod || doc.ReviewState != store.ReviewCandidate || doc.Enabled {
		t.Fatalf("unexpected employee experience fields: title=%q type=%q review=%q enabled=%v", doc.Title, doc.Type, doc.ReviewState, doc.Enabled)
	}
	if !utf8.ValidString(doc.Summary) || len([]rune(doc.Summary)) != 160 {
		t.Fatalf("expected valid UTF-8 160-rune summary, valid=%v runes=%d", utf8.ValidString(doc.Summary), len([]rune(doc.Summary)))
	}
}

func fmtPayload(_, userID, data string, extra map[string]any) map[string]any {
	out := map[string]any{"user_id": userID, "data": data}
	maps.Copy(out, extra)
	return out
}
