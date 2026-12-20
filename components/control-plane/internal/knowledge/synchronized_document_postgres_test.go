package knowledge_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresSynchronizedDocumentsMigrationAndLifecycle(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc, owner, base := testSynchronizedLifecycle(t, repository)
	for _, kind := range []knowledge.DocumentSourceKind{knowledge.DocumentSourceFeishu, knowledge.DocumentSourceLark, knowledge.DocumentSourceAPI} {
		input := synchronizedInput(base.ID)
		input.SourceKey, input.Path, input.SourceKind = string(kind), string(kind)+".md", kind
		if _, err = svc.UpsertSynchronizedDocument(t.Context(), owner, input); err != nil {
			t.Fatal(err)
		}
	}
	manual, err := svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, Path: "manual.md", Title: "Keep manual", Content: "existing history"})
	if err != nil {
		t.Fatal(err)
	}
	var before int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM knowledge_control.documents`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	// Migrate 会重跑全部 SQL，验证 013 对旧来源和新来源都不破坏数据且可重复执行。
	for range 2 {
		if err = repository.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	var after int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM knowledge_control.documents`).Scan(&after); err != nil || before != after {
		t.Fatalf("documents before=%d after=%d err=%v", before, after, err)
	}
	reopened, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	read, err := reopened.GetDocument(t.Context(), manual.ID)
	if err != nil || read.SourceKind != knowledge.DocumentSourceManual {
		t.Fatalf("existing manual=%+v err=%v", read, err)
	}
	assertSynchronizedHistory(t, reopened, manual.ID, 1)
	restarted, err := knowledge.New(knowledge.Config{Repository: reopened, Backend: knowledge.GetBackend(svc), Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	input := synchronizedInput(base.ID)
	input.Path, input.Title, input.ContentType, input.Content = "renamed/deeper/plain.txt", "Renamed", "text/plain", "updated body"
	resumed, err := restarted.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || resumed.Revision != 3 || resumed.IndexStatus != "ready" {
		t.Fatalf("service restart=%+v err=%v", resumed, err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE knowledge_control.documents SET source_kind='unsupported' WHERE id=$1`, manual.ID); err == nil {
		t.Fatal("unsupported source kind escaped database constraint")
	}
}

func TestPostgresSynchronizedDocumentFailureRecovery(t *testing.T) {
	for _, promotionFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "submission", true: "promotion"}[promotionFailure], func(t *testing.T) {
			pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			repository, err := knowledge.NewPostgresRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			if err = repository.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			testSynchronizedFailureRecovery(t, repository, promotionFailure)
		})
	}
}
