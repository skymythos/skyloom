package employee

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type candidateReadiness struct{ checked []string }

func (r *candidateReadiness) CheckReadiness(_ context.Context, p iam.Principal, value Instance, _ ExecutionScope) (Readiness, error) {
	r.checked = append(r.checked, value.EmployeeID)
	if value.OwnerUserID != p.SubjectID {
		return Readiness{}, ErrForbidden
	}
	return Readiness{State: Ready}, nil
}

type candidateFailureStore struct {
	Store
	rootErr, listErr error
}

func (s candidateFailureStore) Transaction(_ context.Context, _ string, run func(Transaction) error) error {
	if s.rootErr != nil {
		return s.rootErr
	}
	return run(existingRoot{})
}

func (s candidateFailureStore) List(context.Context, string, ListRequest) ([]Instance, int, error) {
	return nil, 0, s.listErr
}

func TestCandidatesPreserveOwnedDirectoryFailures(t *testing.T) {
	cause := errors.New("employee directory unavailable")
	for _, test := range []struct {
		name  string
		store candidateFailureStore
	}{{"root", candidateFailureStore{rootErr: cause}}, {"list", candidateFailureStore{listErr: cause}}} {
		t.Run(test.name, func(t *testing.T) {
			items, err := New(Config{Store: test.store}).Candidates(t.Context(), iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"})
			if items != nil || !errors.Is(err, cause) {
				t.Fatalf("candidates = %#v, %v", items, err)
			}
		})
	}
}

// 共享定义可在目录中发现，但候选查询不能为其他 owner 检查或准备个人执行配置。
func TestCandidatesExcludeSharedDefinitionsBeforeReadiness(t *testing.T) {
	for _, test := range []struct {
		name string
		own  bool
		want int
	}{{"shared only", false, 0}, {"owned and shared", true, 1}} {
		t.Run(test.name, func(t *testing.T) {
			shared := testEmployee("bob", "ws")
			shared.EmployeeID = "shared"
			store := newMemoryEmployeeStore(shared)
			if test.own {
				store.rows["emp"] = testEmployee("alice", "ws")
			}
			p, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
			directory, err := New(Config{Store: store}).List(t.Context(), p, ListRequest{ExecutionScope: scope, Kind: Professional})
			if err != nil || len(directory.Items) != 1+test.want {
				t.Fatalf("visible directory = %#v, %v", directory, err)
			}
			readiness := &candidateReadiness{}
			candidates, err := New(Config{Store: store, Readiness: readiness}).Candidates(t.Context(), p, scope)
			if err != nil || candidates == nil || len(candidates) != test.want {
				t.Fatalf("candidates = %#v, %v", candidates, err)
			}
			if len(readiness.checked) != test.want || test.own && candidates[0].EmployeeID != "emp" {
				t.Fatalf("checked = %v, candidates = %#v", readiness.checked, candidates)
			}
		})
	}
}

// 使用真实 SQL 跨过一页边界，保证共享定义、Root 和退休员工不影响候选分页。
func TestPostgresCandidatesPaginatesOwnedActiveProfessionals(t *testing.T) {
	store, pool := employeePostgresStore(t)
	for _, group := range []struct {
		prefix, owner, kind, lifecycle string
		count                          int
	}{
		{"own", "alice", "professional", "active", 101},
		{"shared", "bob", "professional", "active", 150},
		{"retired", "alice", "professional", "retired", 1},
	} {
		_, err := pool.Exec(t.Context(), `INSERT INTO fusion_employee(employee_id,owner_user_id,kind,display_name,lifecycle,revision,authoring_workspace_id,created_at,updated_at)
			SELECT $1 || '-' || n,$2,$3,$1,$4,1,'ws',now(),now() FROM generate_series(1,$5::int) n`, group.prefix, group.owner, group.kind, group.lifecycle, group.count)
		if err != nil {
			t.Fatal(err)
		}
	}
	service := New(Config{Store: store, Readiness: &candidateReadiness{}})
	items, err := service.Candidates(t.Context(), iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"})
	if err != nil || len(items) != 101 {
		t.Fatalf("candidates count = %d, err = %v", len(items), err)
	}
	seen := map[string]bool{}
	for _, item := range items {
		if seen[item.EmployeeID] || item.OwnerUserID != "alice" || item.Kind != Professional || item.Lifecycle != Active || item.Readiness.State != Ready {
			t.Fatalf("invalid candidate = %#v", item)
		}
		seen[item.EmployeeID] = true
	}
}
