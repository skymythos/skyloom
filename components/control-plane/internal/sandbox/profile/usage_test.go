package environmentconfig_test

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
)

type stubUsage struct {
	users map[string][]ec.EnvironmentUser
	err   error
	calls int
}

func (s *stubUsage) EnvironmentUsers(_ context.Context, workspaceID, environmentID string) ([]ec.EnvironmentUser, error) {
	s.calls++
	return s.users[workspaceID+"/"+environmentID], s.err
}

func (s *stubUsage) WorkspaceEnvironmentUsers(_ context.Context, workspaceID string, environmentIDs []string) (map[string][]ec.EnvironmentUser, error) {
	s.calls++
	out := map[string][]ec.EnvironmentUser{}
	for _, environmentID := range environmentIDs {
		if users, ok := s.users[workspaceID+"/"+environmentID]; ok {
			out[environmentID] = users
		}
	}
	return out, s.err
}

func usageService(t *testing.T, usage *stubUsage) (*ec.Service, ec.Environment) {
	t.Helper()
	service := scopeService(t)
	ec.SetUsage(service, usage)
	env, err := service.SaveEnvironment(t.Context(), workspaceAdmin("alice", "workspace-a"), ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace-a", Name: "Prod"}})
	if err != nil {
		t.Fatal(err)
	}
	return service, env
}

func TestDeleteRefusesAnEnvironmentInUse(t *testing.T) {
	usage := &stubUsage{users: map[string][]ec.EnvironmentUser{}}
	service, env := usageService(t, usage)
	users := []ec.EnvironmentUser{{Kind: ec.UserKindFlow, ID: "flow-1", Name: "Daily", StepIDs: []string{"a"}}, {Kind: ec.UserKindFlow, ID: "flow-2", Name: "Weekly", StepIDs: []string{"b"}}}
	usage.users["workspace-a/"+env.ID] = users
	owner := workspaceAdmin("alice", "workspace-a")
	err := service.DeleteEnvironment(t.Context(), owner, ec.DeleteEnvironmentRequest{EnvironmentID: env.ID, ExpectedRevision: env.Revision})
	inUse, ok := errors.AsType[*ec.InUseError](err)
	if !ok || !errors.Is(err, ec.ErrInUse) || len(inUse.Users) != 2 || inUse.Error() == "" {
		t.Fatalf("delete of a used environment = %v", err)
	}
	if _, err = service.GetEnvironment(t.Context(), owner, env.ID); err != nil {
		t.Fatalf("a refused delete must keep the environment: %v", err)
	}
	got, err := service.EnvironmentUsedBy(t.Context(), workspaceMember("bob", "workspace-a"), env.ID)
	if err != nil || len(got) != 2 || got[0].ID != "flow-1" {
		t.Fatalf("used-by = %#v, %v", got, err)
	}
	delete(usage.users, "workspace-a/"+env.ID)
	if err = service.DeleteEnvironment(t.Context(), owner, ec.DeleteEnvironmentRequest{EnvironmentID: env.ID, ExpectedRevision: env.Revision}); err != nil {
		t.Fatalf("an unused environment must be deleted: %v", err)
	}
}

func TestUsedByChecksReadAccessAndPropagatesErrors(t *testing.T) {
	usage := &stubUsage{err: errors.New("down")}
	service, env := usageService(t, usage)
	if _, err := service.EnvironmentUsedBy(t.Context(), workspaceAdmin("carol", "workspace-b"), env.ID); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("an outsider must not list users: %v", err)
	}
	if err := service.DeleteEnvironment(t.Context(), workspaceAdmin("alice", "workspace-a"), ec.DeleteEnvironmentRequest{EnvironmentID: env.ID, ExpectedRevision: env.Revision}); err == nil || errors.Is(err, ec.ErrInUse) {
		t.Fatalf("a usage failure must stop the delete: %v", err)
	}
	if err := service.DeleteEnvironment(t.Context(), admin(), ec.DeleteEnvironmentRequest{}); !errors.Is(err, ec.ErrInvalid) {
		t.Fatalf("empty id = %v", err)
	}
}

func TestPlatformEnvironmentAndMissingPortSkipUsage(t *testing.T) {
	usage := &stubUsage{}
	service := scopeService(t)
	users, err := service.EnvironmentUsedBy(t.Context(), admin(), "default")
	if err != nil || users == nil || len(users) != 0 {
		t.Fatalf("no port must return an empty list: %#v %v", users, err)
	}
	ec.SetUsage(service, usage)
	if _, err = service.EnvironmentUsedBy(t.Context(), admin(), "default"); err != nil || usage.calls != 0 {
		t.Fatalf("a platform environment must not query usage: calls=%d err=%v", usage.calls, err)
	}
	if err = service.DeleteEnvironment(t.Context(), admin(), ec.DeleteEnvironmentRequest{EnvironmentID: "default", ExpectedRevision: 1}); err != nil || usage.calls != 0 {
		t.Fatalf("platform delete must keep the old behavior: calls=%d err=%v", usage.calls, err)
	}
}

func TestListEnvironmentDetailsReturnsValuesAndUsersInOneCall(t *testing.T) {
	usage := &stubUsage{users: map[string][]ec.EnvironmentUser{}}
	service, env := usageService(t, usage)
	owner := workspaceAdmin("alice", "workspace-a")
	usage.users["workspace-a/"+env.ID] = []ec.EnvironmentUser{{Kind: ec.UserKindFlow, ID: "flow-1", Name: "Daily"}}
	if _, err := service.SavePlatformValue(t.Context(), owner, ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: "secret"}); err != nil {
		t.Fatal(err)
	}
	byID := func(p iam.Principal) map[string]ec.EnvironmentDetails {
		t.Helper()
		got, err := service.ListEnvironmentDetails(t.Context(), p, "workspace-a")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]ec.EnvironmentDetails{}
		for _, d := range got {
			out[d.EnvironmentID] = d
		}
		return out
	}
	other, err := service.SaveEnvironment(t.Context(), owner, ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace-a", Name: "Dev"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SavePlatformValue(t.Context(), owner, ec.SaveValueRequest{EnvironmentID: other.ID, Key: "URL", Value: "https://dev"}); err != nil {
		t.Fatal(err)
	}
	usage.calls = 0
	if idle := byID(owner)[other.ID]; len(idle.Values) != 1 || idle.Users == nil || len(idle.Users) != 0 {
		t.Fatalf("an unused environment must have its values and an empty user list: %#v", idle)
	}
	if usage.calls != 1 {
		t.Fatalf("users must be read once per workspace, got %d calls", usage.calls)
	}
	mine := byID(owner)[env.ID]
	if len(mine.Values) != 1 || mine.Values[0].Key != "TOKEN" || !mine.Values[0].Configured || len(mine.Users) != 1 {
		t.Fatalf("owner details = %#v", mine)
	}
	member := byID(workspaceMember("bob", "workspace-a"))[env.ID]
	if len(member.Values) != 1 || member.Values[0].Key != "TOKEN" || len(member.Users) != 1 {
		t.Fatalf("member details = %#v", member)
	}
	viewer := workspaceMember("viewer", "workspace-a")
	viewer.Memberships[0].Role = iam.WorkspaceViewer
	readonly := byID(viewer)[env.ID]
	if readonly.Values == nil || len(readonly.Values) != 0 || len(readonly.Users) != 1 {
		t.Fatalf("viewer must see users but no values: %#v", readonly)
	}
}

// batchValues 是能批量读取环境变量的仓库，记录批量读取的次数。
type batchValues struct {
	*sandboxprofiletest.MemoryRepository
	calls int
}

func (b *batchValues) ListPlatformValuesIn(ctx context.Context, ids []string) ([]ec.SecretValue, error) {
	b.calls++
	out := []ec.SecretValue{}
	for _, id := range ids {
		values, _ := b.ListValues(ctx, id, "", "", "")
		out = append(out, values...)
	}
	return out, nil
}

func TestListEnvironmentDetailsReadsValuesInOneBatch(t *testing.T) {
	repo := &batchValues{MemoryRepository: sandboxprofiletest.NewMemoryRepository()}
	service, err := ec.New(repo, testCipher{}, &allowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	owner := workspaceAdmin("alice", "workspace-a")
	for _, name := range []string{"Prod", "Dev"} {
		env, err := service.SaveEnvironment(t.Context(), owner, ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace-a", Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = service.SavePlatformValue(t.Context(), owner, ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: name}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := service.ListEnvironmentDetails(t.Context(), owner, "workspace-a")
	configured := 0
	for _, d := range got {
		configured += len(d.Values)
	}
	if err != nil || len(got) != 3 || configured != 2 || repo.calls != 1 {
		t.Fatalf("details = %#v, %v, batch calls = %d", got, err, repo.calls)
	}
}

func TestListEnvironmentDetailsChecksAccessAndPropagatesErrors(t *testing.T) {
	usage := &stubUsage{err: errors.New("down")}
	service, _ := usageService(t, usage)
	if _, err := service.ListEnvironmentDetails(t.Context(), workspaceAdmin("carol", "workspace-b"), "workspace-a"); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("an outsider must not list details: %v", err)
	}
	if _, err := service.ListEnvironmentDetails(t.Context(), workspaceAdmin("alice", "workspace-a"), "workspace-a"); err == nil {
		t.Fatal("a usage failure must fail the call")
	}
}
