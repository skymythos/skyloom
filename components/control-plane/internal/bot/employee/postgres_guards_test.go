package employee

import (
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func employeePostgresStore(t *testing.T) (*PostgresStore, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(t.Context(), SchemaSQL); err != nil {
		t.Fatal(err)
	}
	return NewPostgresStore(pool), pool
}

func postgresEmployee() Instance {
	now := time.Unix(0, 0).UTC()
	return Instance{
		EmployeeID: "e1", OwnerUserID: "alice", Kind: Professional, DisplayName: "员工", Lifecycle: Active, Revision: 1,
		AuthoringWorkspaceID: "ws", FormationKey: "fk", TemplateID: "template",
		Configuration: &Configuration{Instructions: "work", Capabilities: []CapabilityRef{}}, CreatedAt: now, UpdatedAt: now,
	}
}

func TestPostgresStoreRejectsWrongOwnerStaleCasAndMissingFormation(t *testing.T) {
	store, _ := employeePostgresStore(t)
	value := postgresEmployee()
	wrong := value
	wrong.EmployeeID, wrong.OwnerUserID = "bad", "bob"
	if err := store.Transaction(t.Context(), "alice", func(tx Transaction) error { return tx.Save(wrong) }); !errors.Is(err, ErrForbidden) {
		t.Fatalf("wrong owner save = %v", err)
	}
	err := store.Transaction(t.Context(), "alice", func(tx Transaction) error {
		if err := tx.Save(value); err != nil {
			return err
		}
		found, err := tx.FindFormation("fk")
		if err != nil || found.EmployeeID != value.EmployeeID || found.TemplateID != value.TemplateID {
			return errors.New("formation lookup did not return saved employee")
		}
		if _, err = tx.FindFormation("missing"); !errors.Is(err, ErrNotFound) {
			return errors.New("missing formation was not reported as not found")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Transaction(t.Context(), "alice", func(tx Transaction) error { return tx.Save(value) }); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale save = %v", err)
	}
	if _, err = store.Get(t.Context(), "bob", "e1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign get = %v", err)
	}
	if visible, err := store.GetVisible(t.Context(), "bob", []string{"ws"}, "e1"); err != nil || visible.EmployeeID != "e1" {
		t.Fatalf("workspace visibility = %#v %v", visible, err)
	}
	if _, err = store.GetVisible(t.Context(), "bob", nil, "e1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private visibility = %v", err)
	}
}

func TestPostgresStoreShareListAndRollbackGuards(t *testing.T) {
	store, _ := employeePostgresStore(t)
	value := postgresEmployee()
	if err := store.Transaction(t.Context(), "alice", func(tx Transaction) error { return tx.Save(value) }); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveShare(t.Context(), "alice", "e1", "asset", "1.0.0", 1, 2, "editor"); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale share = %v", err)
	}
	if err := store.SaveShare(t.Context(), "alice", "e1", "asset", "1.0.0", 1, 1, "editor"); err != nil {
		t.Fatal(err)
	}
	shared, err := store.Get(t.Context(), "alice", "e1")
	if err != nil || shared.Revision != 1 || shared.ShareAssetID != "asset" || shared.ShareEmployeeRevision != 1 || shared.LastEditorUserID != "editor" {
		t.Fatalf("share pointer = %#v %v", shared, err)
	}
	if items, total, err := store.List(t.Context(), "alice", ListRequest{Page: 1, Size: 20}); err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("list = %#v total=%d err=%v", items, total, err)
	}
	if _, _, err = store.List(t.Context(), "alice", ListRequest{Page: 0, Size: 20}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid list page = %v", err)
	}
	if _, _, err = store.ListVisible(t.Context(), "alice", []string{"ws"}, ListRequest{Page: 1, Size: 101}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid visible size = %v", err)
	}
	if items, total, err := store.ListVisible(t.Context(), "bob", []string{"ws"}, ListRequest{Page: 1, Size: 20}); err != nil || total != 1 || items[0].EmployeeID != "e1" {
		t.Fatalf("visible list = %#v total=%d err=%v", items, total, err)
	}
	if names, err := store.ResolveDisplayNames(t.Context(), nil); err != nil || len(names) != 0 {
		t.Fatalf("empty names = %#v %v", names, err)
	}

	rollback := errors.New("abort transaction")
	rolled := value
	rolled.EmployeeID, rolled.FormationKey = "rolled", "rolled-key"
	if err = store.Transaction(t.Context(), "alice", func(tx Transaction) error {
		if err := tx.Save(rolled); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("rollback error = %v", err)
	}
	if _, err = store.Get(t.Context(), "alice", "rolled"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rollback left row: %v", err)
	}
}

func cultivationPostgresStore(t *testing.T) (*CultivationPostgresStore, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(t.Context(), CultivationSchemaSQL); err != nil {
		t.Fatal(err)
	}
	return NewCultivationPostgresStore(pool), pool
}

func TestPostgresCultivationStoreRejectsUnavailableAndInvalidTargets(t *testing.T) {
	if _, err := NewCultivationPostgresStore(nil).Load(t.Context(), "e1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil load = %v", err)
	}
	if err := NewCultivationPostgresStore(nil).Transaction(t.Context(), "e1", func(CultivationTransaction) error { return nil }); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil transaction = %v", err)
	}
	store, _ := cultivationPostgresStore(t)
	if err := store.Transaction(t.Context(), "", func(CultivationTransaction) error { return nil }); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank employee = %v", err)
	}
	value := Cultivation{EmployeeID: "e1", AuthoringWorkspaceID: "ws", BaseEmployeeRevision: 1, Revision: 1, Materials: []CultivationMaterial{}, Changes: []CultivationChange{}}
	if err := store.Transaction(t.Context(), "e1", func(tx CultivationTransaction) error {
		if _, err := tx.Load(); !errors.Is(err, ErrNotFound) {
			return err
		}
		if _, err := tx.Receipt("cmd"); !errors.Is(err, ErrNotFound) {
			return err
		}
		if err := tx.Save(Cultivation{EmployeeID: "other"}, 0); !errors.Is(err, ErrForbidden) {
			return err
		}
		return tx.Save(value, 0)
	}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(t.Context(), "e1")
	if err != nil || loaded.Revision != 1 || loaded.AuthoringWorkspaceID != "ws" {
		t.Fatalf("loaded = %#v %v", loaded, err)
	}
}

func TestPostgresCultivationStoreCasReceiptAndCorruptionGuards(t *testing.T) {
	store, pool := cultivationPostgresStore(t)
	value := Cultivation{EmployeeID: "e1", AuthoringWorkspaceID: "ws", BaseEmployeeRevision: 1, Revision: 1, Materials: []CultivationMaterial{}, Changes: []CultivationChange{}}
	if err := store.Transaction(t.Context(), "e1", func(tx CultivationTransaction) error { return tx.Save(value, 0) }); err != nil {
		t.Fatal(err)
	}
	if err := store.Transaction(t.Context(), "e1", func(tx CultivationTransaction) error {
		if err := tx.Save(value, 0); !errors.Is(err, ErrRevisionConflict) {
			return err
		}
		return tx.SaveReceipt("cmd", CultivationReceipt{Action: "save", Fingerprint: "fp", Result: value})
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Transaction(t.Context(), "e1", func(tx CultivationTransaction) error {
		receipt, err := tx.Receipt("cmd")
		if err != nil || receipt.Action != "save" || receipt.Fingerprint != "fp" {
			return errors.New("receipt was not preserved")
		}
		return tx.Save(value, 1)
	}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := store.Load(t.Context(), "e1"); err != nil || loaded.Revision != 2 {
		t.Fatalf("advanced = %#v %v", loaded, err)
	}
	if err := store.Transaction(t.Context(), "e1", func(tx CultivationTransaction) error {
		return tx.SaveReceipt("cmd", CultivationReceipt{Action: "save", Fingerprint: "fp", Result: value})
	}); err == nil {
		t.Fatal("duplicate receipt key was accepted")
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO fusion_employee_cultivation(employee_id,materials,changes) VALUES('bad','{}','[]')`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(t.Context(), "bad"); err == nil {
		t.Fatal("corrupted cultivation row loaded successfully")
	}
}

func TestPostgresFeedbackStoreUnavailableAndMissingMappings(t *testing.T) {
	missing := NewPostgresStore(nil)
	ctx := t.Context()
	checks := []struct {
		name string
		err  error
	}{
		{"save", func() error { _, err := missing.SaveFeedback(ctx, "alice", "k", "fp", Feedback{}); return err }()},
		{"list", func() error { _, _, err := missing.ListFeedback(ctx, "e1", "", 1, 20); return err }()},
		{"shared", func() error { _, err := missing.FindSharedEmployee(ctx, "asset", "1.0.0"); return err }()},
		{"get", func() error { _, err := missing.Get(ctx, "alice", "e1"); return err }()},
		{"list employees", func() error { _, _, err := missing.List(ctx, "alice", ListRequest{Page: 1, Size: 20}); return err }()},
		{"visible", func() error { _, err := missing.GetVisible(ctx, "alice", nil, "e1"); return err }()},
		{"list visible", func() error {
			_, _, err := missing.ListVisible(ctx, "alice", nil, ListRequest{Page: 1, Size: 20})
			return err
		}()},
		{"names", func() error { _, err := missing.ResolveDisplayNames(ctx, []string{"e1"}); return err }()},
		{"share", func() error { return missing.SaveShare(ctx, "alice", "e1", "asset", "1.0.0", 1, 1, "alice") }()},
		{"transaction", func() error { return missing.Transaction(ctx, "alice", func(Transaction) error { return nil }) }()},
	}
	for _, check := range checks {
		if !errors.Is(check.err, ErrUnavailable) {
			t.Fatalf("%s without pool = %v", check.name, check.err)
		}
	}
	store, _ := employeePostgresStore(t)
	for _, lookup := range [][2]string{{"", "1.0.0"}, {"asset", ""}, {"asset", "1.0.0"}} {
		if _, err := store.FindSharedEmployee(ctx, lookup[0], lookup[1]); !errors.Is(err, ErrNotFound) {
			t.Fatalf("shared lookup %#v = %v", lookup, err)
		}
	}
}

func TestPostgresFeedbackListFiltersByAuthor(t *testing.T) {
	service, _, _ := feedbackPostgresService(t)
	employee := saveFeedbackEmployee(t, service, "create")
	alice := iamPrincipal("alice", "ws")
	carol := iam.Principal{SubjectID: "carol", Memberships: []iam.Membership{{WorkspaceID: "ws", Role: iam.WorkspaceViewer}}}
	scope := ExecutionScope{WorkspaceID: "ws"}
	for _, submit := range []struct {
		principal iam.Principal
		key       string
		content   string
	}{{alice, "owner", "负责人反馈"}, {carol, "member", "成员反馈"}} {
		if _, err := service.SubmitFeedback(t.Context(), submit.principal, submit.key, FeedbackSubmitRequest{EmployeeID: employee.EmployeeID, Content: submit.content, ExecutionScope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := service.FeedbackList(t.Context(), alice, FeedbackQuery{EmployeeID: employee.EmployeeID, ExecutionScope: scope})
	if err != nil || all.Total != 2 {
		t.Fatalf("maintainer feedback = %#v %v", all, err)
	}
	own, err := service.FeedbackList(t.Context(), carol, FeedbackQuery{EmployeeID: employee.EmployeeID, ExecutionScope: scope})
	if err != nil || own.Total != 1 || own.Items[0].AuthorUserID != "carol" {
		t.Fatalf("member feedback = %#v %v", own, err)
	}
}
