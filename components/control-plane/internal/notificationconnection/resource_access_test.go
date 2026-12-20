package notificationconnection

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func workspaceActor(subject, workspace string, role iam.WorkspaceRole) iam.Principal {
	return iam.Principal{SubjectID: subject, WorkspaceIDs: []string{workspace}, Memberships: []iam.Membership{{WorkspaceID: workspace, Role: role}}}
}

func forgedConnectionAudit(c Connection) Connection {
	c.CreatedBy, c.UpdatedBy = "forged-creator", "forged-editor"
	c.CreatedAt = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	c.UpdatedAt = c.CreatedAt
	return c
}

func assertConnectionAudit(t *testing.T, got, created Connection, editor string, started time.Time) {
	t.Helper()
	if got.CreatedBy != created.CreatedBy || !got.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("creation audit changed: got=%+v original=%+v", got, created)
	}
	if got.UpdatedBy != editor || got.UpdatedAt.Before(started) || got.UpdatedAt.After(time.Now().UTC()) {
		t.Fatalf("untrusted update audit: %+v", got)
	}
}

func TestConnectionCreationOverridesClientAudit(t *testing.T) {
	for _, scope := range []string{"workspace", "platform"} {
		t.Run(scope, func(t *testing.T) {
			s, admin, member := fixture(t)
			actor, workspace := member, "a"
			if scope == "platform" {
				actor, workspace = admin, ""
			}
			secret := strings.Repeat("s", 32)
			input := forgedConnectionAudit(Connection{Name: "notify", Scope: scope, WorkspaceID: workspace, URL: "https://hooks.example", AllowedFields: []string{"status"}, Enabled: true})
			started := time.Now().UTC()
			got, err := s.Save(t.Context(), actor, SaveRequest{Connection: input, Secret: &secret})
			if err != nil {
				t.Fatal(err)
			}
			if got.CreatedBy != actor.SubjectID || !got.CreatedAt.Equal(got.UpdatedAt) || got.Revision != 1 {
				t.Fatalf("untrusted creation audit: %+v", got)
			}
			assertConnectionAudit(t, got, got, actor.SubjectID, started)
			record, err := s.Store.Get(t.Context(), got.ID, 0)
			if err != nil || !reflect.DeepEqual(record.Connection, got) {
				t.Fatalf("persisted=%+v error=%v", record, err)
			}
		})
	}
}

func TestWorkspaceMembersListAndEditAcrossAuthors(t *testing.T) {
	s, admin, member := fixture(t)
	other := workspaceActor("other-member", "a", iam.WorkspaceMember)
	own := create(t, s, member, "workspace", "a")
	foreign := create(t, s, admin, "workspace", "a")
	create(t, s, admin, "workspace", "b")
	create(t, s, admin, "platform", "")
	listed, err := s.List(t.Context(), other, "workspace", "a")
	if err != nil || len(listed) != 2 {
		t.Fatalf("workspace connections=%+v error=%v", listed, err)
	}
	ids := map[string]bool{}
	for _, c := range listed {
		ids[c.ID] = true
	}
	if !ids[own.ID] || !ids[foreign.ID] {
		t.Fatalf("member cannot list all workspace authors: %+v", listed)
	}
	for _, original := range []Connection{own, foreign} {
		input := forgedConnectionAudit(original)
		input.Name, input.Enabled = "edited by another member", false
		started := time.Now().UTC()
		saved, err := s.Save(t.Context(), other, SaveRequest{Connection: input, ExpectedRevision: original.Revision})
		if err != nil {
			t.Fatal(err)
		}
		if saved.Name != input.Name || saved.Enabled || saved.Revision != 2 {
			t.Fatalf("edit not applied: %+v", saved)
		}
		assertConnectionAudit(t, saved, original, other.SubjectID, started)
		prior, err := s.Store.Get(t.Context(), original.ID, 1)
		if err != nil || !reflect.DeepEqual(prior.Connection, original) {
			t.Fatalf("historical audit changed: %+v error=%v", prior, err)
		}
	}
}

func TestConnectionManagementRejectsUnauthorizedIdentities(t *testing.T) {
	service := workspaceActor("service", "a", iam.WorkspaceAdmin)
	service.Kind, service.Roles = iam.UserKindService, []iam.Role{iam.RoleSystemAdmin}
	cases := []struct {
		name  string
		actor iam.Principal
		scope string
	}{
		{"viewer", workspaceActor("viewer", "a", iam.WorkspaceViewer), "workspace"},
		{"outside workspace", workspaceActor("outside", "b", iam.WorkspaceAdmin), "workspace"},
		{"service workspace", service, "workspace"},
		{"anonymous", iam.Principal{}, "workspace"},
		{"platform member", workspaceActor("member", "a", iam.WorkspaceMember), "platform"},
		{"platform workspace admin", workspaceActor("workspace-admin", "a", iam.WorkspaceAdmin), "platform"},
		{"platform operations", iam.Principal{SubjectID: "operations", PlatformRole: iam.PlatformRoleOperations}, "platform"},
		{"service platform", service, "platform"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, admin, _ := fixture(t)
			workspace := "a"
			if tc.scope == "platform" {
				workspace = ""
			}
			original := create(t, s, admin, tc.scope, workspace)
			if _, err := s.List(t.Context(), tc.actor, tc.scope, workspace); !errors.Is(err, ErrForbidden) {
				t.Fatalf("list error=%v", err)
			}
			secret := strings.Repeat("s", 32)
			input := forgedConnectionAudit(original)
			input.ID, input.Revision, input.URL = "", 0, "https://hooks.example/new"
			if _, err := s.Save(t.Context(), tc.actor, SaveRequest{Connection: input, Secret: &secret}); !errors.Is(err, ErrForbidden) {
				t.Fatalf("create error=%v", err)
			}
			input = forgedConnectionAudit(original)
			if _, err := s.Save(t.Context(), tc.actor, SaveRequest{Connection: input, ExpectedRevision: 1}); !errors.Is(err, ErrForbidden) {
				t.Fatalf("edit error=%v", err)
			}
			records, err := s.Store.List(t.Context())
			if err != nil || len(records) != 1 || !reflect.DeepEqual(records[0].Connection, original) {
				t.Fatalf("rejected operation changed storage: %+v error=%v", records, err)
			}
		})
	}
}

func TestMemberCannotReassignForeignConnectionIntoOwnWorkspace(t *testing.T) {
	for _, scope := range []string{"workspace", "platform"} {
		t.Run(scope, func(t *testing.T) {
			s, admin, member := fixture(t)
			workspace := "b"
			if scope == "platform" {
				workspace = ""
			}
			original := create(t, s, admin, scope, workspace)
			input := forgedConnectionAudit(original)
			input.Scope, input.WorkspaceID = "workspace", "a"
			if _, err := s.Save(t.Context(), member, SaveRequest{Connection: input, ExpectedRevision: 1}); !errors.Is(err, ErrForbidden) {
				t.Fatalf("foreign connection reassignment error=%v", err)
			}
			record, err := s.Store.Get(t.Context(), original.ID, 0)
			if err != nil || !reflect.DeepEqual(record.Connection, original) {
				t.Fatalf("reassignment changed persisted audit: %+v error=%v", record, err)
			}
		})
	}
}

func TestLegacyConnectionEditDoesNotInventCreator(t *testing.T) {
	for _, createdAt := range []time.Time{{}, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)} {
		t.Run(createdAt.String(), func(t *testing.T) {
			s, admin, member := fixture(t)
			original := create(t, s, admin, "workspace", "a")
			record, err := s.Store.Get(t.Context(), original.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			record.CreatedBy, record.CreatedAt = "", createdAt
			original = record.Connection
			s.Store = &memoryStore{values: map[string][]Record{record.ID: {record}}}
			started := time.Now().UTC()
			got, err := s.Save(t.Context(), member, SaveRequest{Connection: forgedConnectionAudit(original), ExpectedRevision: 1})
			if err != nil {
				t.Fatal(err)
			}
			assertConnectionAudit(t, got, original, member.SubjectID, started)
			persisted, err := s.Store.Get(t.Context(), original.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			assertConnectionAudit(t, persisted.Connection, original, member.SubjectID, started)
		})
	}
}

func TestConflictingConnectionSavePreservesPersistedAudit(t *testing.T) {
	s, admin, member := fixture(t)
	original := create(t, s, admin, "workspace", "a")
	winner, err := s.Save(t.Context(), member, SaveRequest{Connection: original, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	stale := forgedConnectionAudit(original)
	stale.Name = "stale edit"
	if _, err = s.Save(t.Context(), admin, SaveRequest{Connection: stale, ExpectedRevision: 1}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save error=%v", err)
	}
	current, err := s.Store.Get(t.Context(), original.ID, 0)
	if err != nil || !reflect.DeepEqual(current.Connection, winner) {
		t.Fatalf("conflict changed persisted audit: %+v error=%v", current, err)
	}
}
