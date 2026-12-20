package connectordefinition

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type hiddenRepository struct {
	*memoryRepository
	workspace     string
	includeHidden bool
	err           error
}

func (r *hiddenRepository) ListConnectorDefinitions(ctx context.Context, workspace string, includeHidden bool) ([]ConnectorDefinition, error) {
	r.workspace, r.includeHidden = workspace, includeHidden
	if r.err != nil {
		return nil, r.err
	}
	return r.memoryRepository.ListConnectorDefinitions(ctx, workspace, includeHidden)
}

func TestHiddenConnectorIDsMemberProjectionAndExistingList(t *testing.T) {
	repository := &hiddenRepository{memoryRepository: newMemoryRepository()}
	for _, value := range []ConnectorDefinition{
		{ID: "git-private", WorkspaceID: "a", Name: "secret Git name", Exposed: false},
		{ID: "llm-private", WorkspaceID: "a", Description: "secret LLM description", AuthorizationURL: "https://secret.example", Exposed: false},
		{ID: "git-visible", WorkspaceID: "a", Exposed: true},
		{ID: "git-custom", WorkspaceID: "a", Custom: true, Exposed: false},
		{ID: "custom-private", WorkspaceID: "a", Custom: true, Exposed: false},
		{ID: "embedding-private", WorkspaceID: "a", Exposed: false},
		{ID: "tracker-linear", WorkspaceID: "a", Exposed: false},
		{ID: "tracker-visible", WorkspaceID: "a", Exposed: true},
		{ID: "git-other-workspace", WorkspaceID: "b", Exposed: false},
	} {
		repository.connectors[value.WorkspaceID+"\x00"+value.ID] = value
	}
	service, err := New(repository)
	if err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "member", Status: identity.UserActive, Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"a"}}
	ids, err := service.HiddenConnectorIDs(t.Context(), member, " a ")
	if err != nil || !reflect.DeepEqual(ids, []string{"git-private", "llm-private", "tracker-linear"}) || repository.workspace != "a" || !repository.includeHidden {
		t.Fatalf("ids=%#v err=%v workspace=%q includeHidden=%v", ids, err, repository.workspace, repository.includeHidden)
	}
	visible, err := service.ListConnectorDefinitions(t.Context(), member, "a")
	visibleIDs := make([]string, 0, len(visible))
	for _, definition := range visible {
		visibleIDs = append(visibleIDs, definition.ID)
	}
	slices.Sort(visibleIDs)
	if err != nil || !reflect.DeepEqual(visibleIDs, []string{"git-visible", "tracker-visible"}) || repository.includeHidden {
		t.Fatalf("member list changed=%#v err=%v", visible, err)
	}
}

func TestHiddenConnectorIDsRequireActiveHumanWorkspaceAccess(t *testing.T) {
	repository := &hiddenRepository{memoryRepository: newMemoryRepository()}
	service, err := New(repository)
	if err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "member", Status: identity.UserActive, WorkspaceIDs: []string{"a"}}
	for _, test := range []struct {
		name      string
		principal identity.Principal
		workspace string
	}{
		{"anonymous", identity.Principal{}, "a"},
		{"other workspace", member, "b"},
		{"missing workspace", member, ""},
		{"blank workspace", member, " "},
		{"admin without assignment", identity.Principal{SubjectID: "admin", Status: identity.UserActive, Roles: []identity.Role{identity.RoleSystemAdmin}}, "a"},
		{"suspended", identity.Principal{SubjectID: "suspended", Status: identity.UserSuspended, WorkspaceIDs: []string{"a"}}, "a"},
		{"service", identity.Principal{SubjectID: "service", Status: identity.UserActive, Kind: identity.UserKindService, WorkspaceIDs: []string{"a"}}, "a"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := service.HiddenConnectorIDs(t.Context(), test.principal, test.workspace); !errors.Is(err, ErrForbidden) {
				t.Fatalf("err=%v", err)
			}
			if repository.workspace != "" {
				t.Fatalf("forbidden call reached repository: %q", repository.workspace)
			}
		})
	}
}

func TestHiddenConnectorIDsEmptyDefaultAndReadFailure(t *testing.T) {
	repository := &hiddenRepository{memoryRepository: newMemoryRepository()}
	service, err := New(repository)
	if err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "member", Status: identity.UserActive, WorkspaceIDs: []string{"a"}}
	ids, err := service.HiddenConnectorIDs(t.Context(), member, "a")
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("default=%#v err=%v", ids, err)
	}
	repository.err = errors.New("repository unavailable")
	if ids, err := service.HiddenConnectorIDs(t.Context(), member, "a"); !errors.Is(err, repository.err) || ids != nil {
		t.Fatalf("failure became visible default: ids=%#v err=%v", ids, err)
	}
}
