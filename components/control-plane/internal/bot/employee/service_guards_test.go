package employee

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type readinessFixture struct {
	states map[string]ReadinessState
	err    error
	calls  int
}

func (f *readinessFixture) CheckReadiness(_ context.Context, _ iam.Principal, value Instance, _ ExecutionScope) (Readiness, error) {
	f.calls++
	if f.err != nil {
		return Readiness{}, f.err
	}
	state := f.states[value.EmployeeID]
	if state == "" {
		state = Ready
	}
	return Readiness{State: state}, nil
}

type failingTemplate struct{ err error }

func (f failingTemplate) ResolveTemplate(context.Context, iam.Principal, string, ExecutionScope) (TemplateDescriptor, error) {
	return TemplateDescriptor{}, f.err
}

type failingPreparer struct{ err error }

func (f failingPreparer) PrepareExecution(context.Context, iam.Principal, Instance, ExecutionScope) (Readiness, error) {
	return Readiness{}, f.err
}

func TestServiceRejectsAnonymousAndInvisibleOperations(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	private := testEmployee("alice", "")
	private.EmployeeID = "private"
	store.rows["private"] = private
	service := New(Config{Store: store})
	anonymous, bob := iam.Principal{}, iamPrincipal("bob", "ws")
	scope := ExecutionScope{WorkspaceID: "ws"}
	checks := []struct {
		name string
		err  error
		want error
	}{
		{"ensure root", func() error { _, err := service.EnsureRoot(t.Context(), anonymous); return err }(), ErrForbidden},
		{"list", func() error { _, err := service.List(t.Context(), anonymous, ListRequest{}); return err }(), ErrForbidden},
		{"candidates", func() error { _, err := service.Candidates(t.Context(), anonymous, scope); return err }(), ErrForbidden},
		{"retire", func() error {
			_, err := service.Retire(t.Context(), anonymous, "k", LifecycleRequest{EmployeeID: "emp", ExpectedRevision: 1})
			return err
		}(), ErrForbidden},
		{"definition", func() error { _, err := service.Definition(t.Context(), anonymous, "emp", scope); return err }(), ErrForbidden},
		{"invisible get", func() error { _, err := service.Get(t.Context(), bob, "private", scope); return err }(), ErrNotFound},
		{"invisible prepare", func() error { _, err := service.PrepareExecution(t.Context(), bob, "private", scope); return err }(), ErrNotFound},
		{"invisible retire", func() error {
			_, err := service.Retire(t.Context(), bob, "retire-private", LifecycleRequest{EmployeeID: "private", ExpectedRevision: 1})
			return err
		}(), ErrNotFound},
		{"invisible restore", func() error {
			_, err := service.Restore(t.Context(), bob, "restore-private", LifecycleRequest{EmployeeID: "private", ExpectedRevision: 1})
			return err
		}(), ErrNotFound},
	}
	for _, check := range checks {
		if !errors.Is(check.err, check.want) {
			t.Fatalf("%s = %v, want %v", check.name, check.err, check.want)
		}
	}
}

func TestSaveAndDefinitionRejectUnauthorizedWorkspaceAndMaintenance(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service := New(Config{Store: store})
	viewer := iam.Principal{SubjectID: "carol", Memberships: []iam.Membership{{WorkspaceID: "ws", Role: iam.WorkspaceViewer}}}
	scope := ExecutionScope{WorkspaceID: "ws"}
	configuration := Configuration{Instructions: "work", Capabilities: []CapabilityRef{}}
	if _, err := service.Save(t.Context(), iam.Principal{}, "save", SaveRequest{DisplayName: "员工", Configuration: configuration}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("anonymous save = %v", err)
	}
	if _, err := service.Save(t.Context(), viewer, "create", SaveRequest{DisplayName: "员工", Configuration: configuration, ExecutionScope: scope}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer create = %v", err)
	}
	if _, err := service.Save(t.Context(), viewer, "edit", SaveRequest{EmployeeID: "emp", ExpectedRevision: 1, DisplayName: "员工", Configuration: configuration, ExecutionScope: scope}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer edit = %v", err)
	}
	if _, err := service.Save(t.Context(), iamPrincipal("alice", "ws"), " ", SaveRequest{EmployeeID: "emp", ExpectedRevision: 1, DisplayName: "员工", Configuration: configuration, ExecutionScope: scope}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank key save = %v", err)
	}
	if _, err := service.Definition(t.Context(), iam.Principal{}, "emp", scope); !errors.Is(err, ErrForbidden) {
		t.Fatalf("anonymous definition = %v", err)
	}
	if store.rows["emp"].Revision != 1 {
		t.Fatal("rejected save changed employee")
	}
}

func TestCandidatesReportsPreparationFailure(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	boom := errors.New("execution preparation failed")
	service := New(Config{Store: store, Preparer: failingPreparer{err: boom}})
	if _, err := service.Candidates(t.Context(), iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}); !errors.Is(err, boom) {
		t.Fatalf("preparation failure = %v", err)
	}
}

func TestServiceAccessRejectsInvalidScopesAndIdentity(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", ""))
	service := New(Config{Store: store})
	alice := iamPrincipal("alice", "ws")
	cases := []struct {
		name    string
		service *Service
		p       iam.Principal
		scope   ExecutionScope
		want    error
	}{
		{"anonymous", service, iam.Principal{}, ExecutionScope{}, ErrForbidden},
		{"service user", service, iam.Principal{SubjectID: "bot", Kind: iam.UserKindService}, ExecutionScope{}, ErrForbidden},
		{"missing store", New(Config{}), alice, ExecutionScope{}, ErrUnavailable},
		{"foreign workspace", service, iamPrincipal("alice", ""), ExecutionScope{WorkspaceID: "ws"}, ErrForbidden},
		{"project without workspace", service, alice, ExecutionScope{ProjectID: "p"}, ErrInvalid},
		{"unknown audience", service, alice, ExecutionScope{AudienceKind: "team"}, ErrInvalid},
		{"group without id", service, alice, ExecutionScope{AudienceKind: "group"}, ErrInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := c.service.Get(t.Context(), c.p, "emp", c.scope); !errors.Is(err, c.want) {
				t.Fatalf("get error = %v, want %v", err, c.want)
			}
		})
	}
}

func TestLifecycleRejectsRootForeignAndStaleChanges(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	root := testEmployee("alice", "ws")
	root.EmployeeID, root.Kind = "root", Root
	store.rows["root"] = root
	service := New(Config{Store: store})
	alice := iamPrincipal("alice", "ws")
	if _, err := service.Retire(t.Context(), alice, "no-revision", LifecycleRequest{EmployeeID: "emp"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing revision = %v", err)
	}
	if _, err := service.Retire(t.Context(), alice, "root", LifecycleRequest{EmployeeID: "root", ExpectedRevision: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("root retire = %v", err)
	}
	if _, err := service.Retire(t.Context(), memberPrincipal("bob"), "foreign", LifecycleRequest{EmployeeID: "emp", ExpectedRevision: 1}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("workspace member retire = %v", err)
	}
	if _, err := service.Retire(t.Context(), alice, "stale", LifecycleRequest{EmployeeID: "emp", ExpectedRevision: 9}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale retire = %v", err)
	}
	retired, err := service.Retire(t.Context(), alice, "retire", LifecycleRequest{EmployeeID: "emp", ExpectedRevision: 1})
	if err != nil || retired.Revision != 2 || retired.Lifecycle != Retired {
		t.Fatalf("retire = %#v %v", retired, err)
	}
	restored, err := service.Restore(t.Context(), alice, "restore", LifecycleRequest{EmployeeID: "emp", ExpectedRevision: 2})
	if err != nil || restored.Revision != 3 || restored.Lifecycle != Active || store.rows["emp"].Revision != 3 {
		t.Fatalf("restore = %#v %v", restored, err)
	}
}

func TestHireValidatesDependenciesAndFormedEmployeeIsMaintainable(t *testing.T) {
	store := newMemoryEmployeeStore()
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	request := HireRequest{TemplateID: "template", ExecutionScope: scope}
	if _, err := New(Config{Store: store}).Hire(t.Context(), alice, "hire", request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing resolver = %v", err)
	}
	if _, err := New(Config{Store: store, Roles: &currentTemplate{}}).Hire(t.Context(), alice, "hire", HireRequest{ExecutionScope: scope}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing template = %v", err)
	}
	boom := errors.New("template resolution failed")
	if _, err := New(Config{Store: store, Roles: failingTemplate{err: boom}}).Hire(t.Context(), alice, "hire", request); !errors.Is(err, boom) {
		t.Fatalf("template failure = %v", err)
	}
	invalid := &currentTemplate{configuration: Configuration{Capabilities: []CapabilityRef{}}}
	if _, err := New(Config{Store: store, Roles: invalid}).Hire(t.Context(), alice, "hire", request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid template configuration = %v", err)
	}
	if _, err := New(Config{Store: store, Roles: &currentTemplate{configuration: Configuration{Instructions: "work"}}}).Hire(t.Context(), iam.Principal{}, "hire", request); !errors.Is(err, ErrForbidden) {
		t.Fatalf("anonymous hire = %v", err)
	}

	service := New(Config{Store: store, Roles: &currentTemplate{configuration: Configuration{Instructions: "work", Capabilities: []CapabilityRef{}}}})
	if _, err := service.HireFormed(t.Context(), alice, "formed", request, "", "ref"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing formation key = %v", err)
	}
	formed, err := service.HireFormed(t.Context(), alice, "formed", request, "formation", "ref")
	if err != nil || formed.ReadOnly || formed.AuthoringWorkspaceID != "ws" || formed.FormationRef != "ref" || formed.TemplateID != "template" {
		t.Fatalf("formed hire = %#v %v", formed, err)
	}
	replay, err := service.HireFormed(t.Context(), alice, "formed", request, "formation", "ref")
	if err != nil || replay.EmployeeID != formed.EmployeeID {
		t.Fatalf("formed replay = %#v %v", replay, err)
	}
	if _, err = service.HireFormed(t.Context(), alice, "formed", request, "formation", "other"); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed formation = %v", err)
	}
}

func TestCandidatesFiltersByReadinessAndReportsResolverFailure(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	second := testEmployee("alice", "ws")
	second.EmployeeID = "emp-b"
	store.rows["emp-b"] = second
	readiness := &readinessFixture{states: map[string]ReadinessState{"emp": Ready, "emp-b": Preparing}}
	service := New(Config{Store: store, Readiness: readiness})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	candidates, err := service.Candidates(t.Context(), alice, scope)
	if err != nil || len(candidates) != 1 || candidates[0].EmployeeID != "emp" {
		t.Fatalf("candidates = %#v %v", candidates, err)
	}
	readiness.states["emp"] = Preparing
	if candidates, err = service.Candidates(t.Context(), alice, scope); err != nil || len(candidates) != 0 {
		t.Fatalf("preparing candidates = %#v %v", candidates, err)
	}
	readiness.states["emp"] = "unknown"
	if _, err = service.Candidates(t.Context(), alice, scope); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unknown readiness = %v", err)
	}
	readiness.err = errors.New("readiness check failed")
	if _, err = service.Candidates(t.Context(), alice, scope); !errors.Is(err, readiness.err) {
		t.Fatalf("readiness failure = %v", err)
	}
}

func TestExecutionIdentityContextRoundTrip(t *testing.T) {
	if _, ok := ExecutionIdentityFromContext(t.Context()); ok {
		t.Fatal("empty context reported an execution identity")
	}
	want := ExecutionIdentity{OwnerUserID: "alice", EmployeeID: "emp", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}
	ctx := context.WithValue(t.Context(), executionIdentityKey{}, want)
	got, ok := ExecutionIdentityFromContext(ctx)
	if !ok || got != want {
		t.Fatalf("identity = %#v %v", got, ok)
	}
	if _, ok = ExecutionIdentityFromContext(context.WithValue(t.Context(), executionIdentityKey{}, "unexpected")); ok {
		t.Fatal("wrong value type reported an execution identity")
	}
}
