package employee

import (
	"context"
	"errors"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
)

type currentTemplate struct {
	configuration Configuration
	avatarPreset  string
}

func (f *currentTemplate) ResolveTemplate(context.Context, iam.Principal, string, ExecutionScope) (TemplateDescriptor, error) {
	return TemplateDescriptor{TemplateID: "template", DisplayName: "Reviewer", AvatarPreset: f.avatarPreset, Configuration: f.configuration}, nil
}

type currentPreparer struct {
	prepare func(Instance) (Readiness, error)
}

func (f currentPreparer) PrepareExecution(_ context.Context, _ iam.Principal, v Instance, _ ExecutionScope) (Readiness, error) {
	return f.prepare(v)
}

func TestCurrentConfigurationCopiesTemplateAndKeepsIdentityThroughExecution(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(t.Context(), SchemaSQL); err != nil {
		t.Fatal(err)
	}
	template := &currentTemplate{configuration: Configuration{Instructions: "original", Capabilities: []CapabilityRef{}}, avatarPreset: "diamond-blue"}
	preparations := 0
	service := New(Config{Store: NewPostgresStore(pool), Roles: template, Preparer: currentPreparer{prepare: func(value Instance) (Readiness, error) {
		preparations++
		if value.Configuration.Instructions != "original" {
			t.Fatal("template update leaked")
		}
		return Readiness{State: Ready}, nil
	}}})
	p := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	request := HireRequest{TemplateID: "template", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}
	hired, err := service.Hire(t.Context(), p, "hire", request)
	if err != nil {
		t.Fatal(err)
	}
	if hired.AvatarPreset != "diamond-blue" {
		t.Fatalf("hire lost avatar: %+v", hired)
	}
	template.configuration.Instructions = "changed template"
	replay, err := service.Hire(t.Context(), p, "hire", request)
	if err != nil || replay.EmployeeID != hired.EmployeeID || replay.Configuration.Instructions != "original" {
		t.Fatalf("hire replay changed configuration: %+v %v", replay, err)
	}
	prepared, err := service.PrepareExecution(t.Context(), p, hired.EmployeeID, request.ExecutionScope)
	if err != nil || prepared.Readiness.State != Ready || preparations != 1 {
		t.Fatalf("prepare: %+v %v", prepared, err)
	}
	snapshot, err := service.Snapshot(t.Context(), p, hired.EmployeeID, request.ExecutionScope)
	if err != nil || snapshot.Configuration.Instructions != "original" {
		t.Fatalf("snapshot: %+v %v", snapshot, err)
	}
	root, err := service.EnsureRoot(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if root.DisplayName != "SkyBot" {
		t.Fatalf("root.DisplayName = %q, want %q", root.DisplayName, "SkyBot")
	}
	if _, err = service.Snapshot(t.Context(), p, root.EmployeeID, request.ExecutionScope); !errors.Is(err, ErrNotReady) {
		t.Fatalf("root professional snapshot: %v", err)
	}
	if _, err = service.Snapshot(t.Context(), iam.Principal{SubjectID: "other", WorkspaceIDs: []string{"ws"}}, hired.EmployeeID, request.ExecutionScope); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign snapshot: %v", err)
	}
	if _, err = service.Retire(t.Context(), p, "retire", LifecycleRequest{EmployeeID: hired.EmployeeID, ExpectedRevision: hired.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Snapshot(t.Context(), p, hired.EmployeeID, request.ExecutionScope); !errors.Is(err, ErrNotReady) {
		t.Fatalf("retired snapshot: %v", err)
	}
}

func TestCurrentConfigurationPreparationRejectsConcurrentEditAndFailures(t *testing.T) {
	service, store := newAvatarService()
	p := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}
	service.preparer = currentPreparer{prepare: func(Instance) (Readiness, error) { store.value.Revision++; return Readiness{State: Ready}, nil }}
	if _, err := service.PrepareExecution(t.Context(), p, "employee", ExecutionScope{WorkspaceID: "ws"}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("concurrent prepare: %v", err)
	}
	service.preparer = currentPreparer{prepare: func(Instance) (Readiness, error) { return Readiness{}, ErrUnavailable }}
	if _, err := service.PrepareExecution(t.Context(), p, "employee", ExecutionScope{WorkspaceID: "ws"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("preparation failure: %v", err)
	}
	if _, err := service.Save(t.Context(), p, "bad-revision", SaveRequest{DisplayName: "name", ExpectedRevision: 1, Configuration: Configuration{Instructions: "work"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new employee CAS: %v", err)
	}
	store.value.Lifecycle = Retired
	if _, err := service.Save(t.Context(), p, "retired-edit", SaveRequest{EmployeeID: "employee", ExpectedRevision: store.value.Revision, DisplayName: "name", Configuration: Configuration{Instructions: "work"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("retired edit: %v", err)
	}
}
