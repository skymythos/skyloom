package employee

import (
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func feedbackPostgresService(t *testing.T) (*Service, *PostgresStore, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(t.Context(), SchemaSQL); err != nil {
		t.Fatal(err)
	}
	store := NewPostgresStore(pool)
	return New(Config{Store: store, Feedback: store}), store, pool
}

func saveFeedbackEmployee(t *testing.T, service *Service, key string) View {
	t.Helper()
	view, err := service.Save(t.Context(), iamPrincipal("alice", "ws"), key, SaveRequest{
		DisplayName: "研究助理", ExpectedRevision: 0,
		Configuration:  Configuration{Instructions: "先核对来源", Capabilities: []CapabilityRef{}},
		ExecutionScope: ExecutionScope{WorkspaceID: "ws"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestFeedbackPostgresSubmitReplayListAndSourceMapping(t *testing.T) {
	service, store, _ := feedbackPostgresService(t)
	alice := iamPrincipal("alice", "ws")
	employee := saveFeedbackEmployee(t, service, "create")
	createdAt := time.Date(2026, time.November, 22, 21, 48, 45, 109523789, time.UTC)
	service.now = func() time.Time { return createdAt }
	request := FeedbackSubmitRequest{EmployeeID: employee.EmployeeID, Content: "引用不足", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}

	first, err := service.SubmitFeedback(t.Context(), alice, "feedback", request)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.SubmitFeedback(t.Context(), alice, "feedback", request)
	want := Feedback{ID: first.ID, EmployeeID: employee.EmployeeID, AuthorUserID: "alice", WorkspaceID: "ws", Content: request.Content, CreatedAt: createdAt.Truncate(time.Microsecond)}
	if err != nil || first != want || replay != want {
		t.Fatalf("first = %#v, replay = %#v, want = %#v, err = %v", first, replay, want, err)
	}
	request.Content = "改变后的正文"
	if _, err = service.SubmitFeedback(t.Context(), alice, "feedback", request); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed payload error = %v", err)
	}
	page, err := service.FeedbackList(t.Context(), alice, FeedbackQuery{EmployeeID: employee.EmployeeID, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}, Page: 1, Size: 20})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0] != want {
		t.Fatalf("list = %#v %v", page, err)
	}

	source := Instance{EmployeeID: "source", OwnerUserID: "alice", Kind: Professional, DisplayName: "来源员工", Lifecycle: Active, Revision: 1, AuthoringWorkspaceID: "ws", ShareAssetID: "asset", ShareVersion: "1.0.0", Configuration: &Configuration{Instructions: "来源", Capabilities: []CapabilityRef{}}}
	hire := Instance{EmployeeID: "hire", OwnerUserID: "bob", Kind: Professional, DisplayName: "雇佣员工", Lifecycle: Active, Revision: 1, ReadOnly: true, SourceAssetID: "asset", SourceVersion: "1.0.0", Configuration: &Configuration{Instructions: "雇佣", Capabilities: []CapabilityRef{}}}
	for _, value := range []Instance{source, hire} {
		if err = store.Transaction(t.Context(), value.OwnerUserID, func(tx Transaction) error { return tx.Save(value) }); err != nil {
			t.Fatal(err)
		}
	}
	external, err := service.SubmitFeedback(t.Context(), iamPrincipal("bob", ""), "external", FeedbackSubmitRequest{EmployeeID: "hire", Content: "外部反馈"})
	if err != nil {
		t.Fatal(err)
	}
	if external.SourceEmployeeID != "source" {
		t.Fatalf("source mapping = %#v", external)
	}
	received, err := service.FeedbackList(t.Context(), alice, FeedbackQuery{EmployeeID: "source", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}, Page: 1, Size: 20})
	if err != nil || received.Total != 1 || received.Items[0].AuthorUserID != "bob" {
		t.Fatalf("source feedback = %#v %v", received, err)
	}
}
