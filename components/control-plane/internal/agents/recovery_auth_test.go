package agentsservice

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// failingStore 让 Run 或 Revision 读取失败。
type failingStore struct {
	*memoryStore
	runErr, revisionErr error
}

func (s failingStore) GetRun(ctx context.Context, workspace, id string) (automation.Run, error) {
	if s.runErr != nil {
		return automation.Run{}, s.runErr
	}
	return s.memoryStore.GetRun(ctx, workspace, id)
}
func (s failingStore) GetRevision(ctx context.Context, workspace, id string, version uint64) (automation.Revision, error) {
	if s.revisionErr != nil {
		return automation.Revision{}, s.revisionErr
	}
	return s.memoryStore.GetRevision(ctx, workspace, id, version)
}

func TestAuthorizeRecoveryRechecksIdentityAndFrozenPlan(t *testing.T) {
	dbDown := errors.New("database down")
	roles := func(roles map[string]iam.WorkspaceRole, err error) func(context.Context, string) (iam.Principal, error) {
		return func(_ context.Context, id string) (iam.Principal, error) {
			role, ok := roles[id]
			if !ok {
				return iam.Principal{}, err
			}
			p := principal(role)
			p.SubjectID = id
			return p, nil
		}
	}
	cases := []struct {
		name     string
		actor    string
		expected uint64
		setup    func(*Service, *memoryStore)
		want     error
	}{
		{name: "creator", actor: "member", expected: 1},
		{name: "already advanced by this command", actor: "member", expected: 0},
		{name: "admin recovers another member's run", actor: "admin", expected: 1},
		{name: "no identity resolver", actor: "member", expected: 1, setup: func(s *Service, _ *memoryStore) { s.Principals = nil }, want: ErrUnavailable},
		{name: "actor revoked", actor: "ghost", expected: 1, want: iam.ErrAuthenticationFailed},
		{name: "actor read only", actor: "viewer", expected: 1, want: ErrForbidden},
		{name: "another member", actor: "another", expected: 1, want: ErrForbidden},
		{name: "stale generation", actor: "member", expected: 5, want: ErrConflict},
		{name: "run read fails", actor: "member", expected: 1, setup: func(s *Service, m *memoryStore) { s.Store = failingStore{memoryStore: m, runErr: dbDown} }, want: dbDown},
		{name: "revision read fails", actor: "member", expected: 1, setup: func(s *Service, m *memoryStore) { s.Store = failingStore{memoryStore: m, revisionErr: dbDown} }, want: dbDown},
		{name: "creator revoked", actor: "admin", expected: 1, setup: func(_ *Service, m *memoryStore) { m.run.RunAs = "ghost" }, want: ErrForbidden},
		{name: "creator read only", actor: "admin", expected: 1, setup: func(_ *Service, m *memoryStore) { m.run.RunAs = "viewer" }, want: ErrForbidden},
		{name: "capability resolution fails", actor: "member", expected: 1, setup: func(s *Service, _ *memoryStore) {
			s.Resolve = func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
				return nil, dbDown
			}
		}, want: dbDown},
		{name: "frozen digest changed", actor: "member", expected: 1, setup: func(_ *Service, m *memoryStore) { m.run.Digest = "other" }, want: ErrConflict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service, store, _ := recoveryFixture(t)
			service.Principals = roles(map[string]iam.WorkspaceRole{"member": iam.WorkspaceMember, "another": iam.WorkspaceMember, "admin": iam.WorkspaceAdmin, "viewer": iam.WorkspaceViewer}, iam.ErrAuthenticationFailed)
			if tc.setup != nil {
				tc.setup(service, store)
			}
			c := recovery.Command{Key: recovery.Key{WorkspaceID: "w", Kind: agentsRecoveryKind, RunID: store.run.ID, CommandID: "cmd"}, ActorID: tc.actor, ExpectedGeneration: tc.expected}
			run, revision, err := service.authorizeRecovery(t.Context(), c)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if tc.want == nil && (run.ID != store.run.ID || revision.Digest != store.revision.Digest) {
				t.Fatalf("authorized = %#v %#v", run, revision)
			}
		})
	}
}
