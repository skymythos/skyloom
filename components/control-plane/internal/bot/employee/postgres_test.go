package employee

import (
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresResolveDisplayNamesIncludesRetiredAndOnlyRequestedEmployees(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(t.Context(), SchemaSQL); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ id, owner, kind, name, lifecycle string }{
		{"root-id", "alice", "root", "根员工", "active"},
		{"retired-id", "alice", "professional", "旧顾问", "retired"},
		{"private-id", "bob", "professional", "私有顾问", "active"},
	} {
		if _, err = pool.Exec(t.Context(), `INSERT INTO fusion_employee(employee_id,owner_user_id,kind,display_name,lifecycle,revision,created_at,updated_at) VALUES($1,$2,$3,$4,$5,1,now(),now())`, item.id, item.owner, item.kind, item.name, item.lifecycle); err != nil {
			t.Fatal(err)
		}
	}
	names, err := NewPostgresStore(pool).ResolveDisplayNames(t.Context(), []string{"root-id", "retired-id", "missing-id"})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names["root-id"].Name != "根员工" || names["root-id"].Kind != Root || names["retired-id"].Name != "旧顾问" || names["retired-id"].Kind != Professional {
		t.Fatalf("requested employee names = %#v", names)
	}
	if _, ok := names["private-id"]; ok {
		t.Fatal("unrequested employee exposed")
	}
}

func TestPostgresListKindFiltersBeforeCountAndPagination(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(t.Context(), SchemaSQL); err != nil {
		t.Fatal(err)
	}
	seedKindDirectory(t, pool)
	service := New(Config{Store: NewPostgresStore(pool)})
	for _, test := range []struct {
		name, owner string
		kind        Kind
		lifecycle   Lifecycle
		page, total int
		ids         []string
	}{
		{"compatibility", "alice", "", "", 1, 4, []string{"a-root"}},
		{"root", "alice", Root, "", 1, 1, []string{"a-root"}},
		{"first professional", "alice", Professional, "", 1, 3, []string{"b-professional"}},
		{"second professional", "alice", Professional, "", 2, 3, []string{"c-retired"}},
		{"active professional", "alice", Professional, Active, 2, 2, []string{"d-professional"}},
		{"retired professional", "alice", Professional, Retired, 1, 1, []string{"c-retired"}},
		{"past end", "alice", Professional, Active, 3, 2, nil},
		{"other owner", "bob", Professional, Active, 1, 1, []string{"z-bob"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			page, listErr := service.List(t.Context(), iam.Principal{SubjectID: test.owner}, ListRequest{Kind: test.kind, Lifecycle: test.lifecycle, Page: test.page, Size: 1})
			if listErr != nil || page.Total != test.total || len(page.Items) != len(test.ids) {
				t.Fatalf("page = %#v, err=%v", page, listErr)
			}
			for i, id := range test.ids {
				if page.Items[i].EmployeeID != id || page.Items[i].OwnerUserID != test.owner {
					t.Fatalf("item = %#v, want %s owned by %s", page.Items[i], id, test.owner)
				}
			}
		})
	}
}

func seedKindDirectory(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, item := range []struct{ id, owner, kind, lifecycle string }{
		{"a-root", "alice", "root", "active"},
		{"b-professional", "alice", "professional", "active"},
		{"c-retired", "alice", "professional", "retired"},
		{"d-professional", "alice", "professional", "active"},
		{"z-bob", "bob", "professional", "active"},
	} {
		_, err := pool.Exec(t.Context(), `INSERT INTO fusion_employee(employee_id,owner_user_id,kind,display_name,lifecycle,revision,created_at,updated_at) VALUES($1,$2,$3,$1,$4,1,'2026-10-15T00:00:00Z','2026-10-15T00:00:00Z')`, item.id, item.owner, item.kind, item.lifecycle)
		if err != nil {
			t.Fatal(err)
		}
	}
}
