package connectordefinition

import (
	"context"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestConnectorDefinitionsRequireSystemAdminAndRespectVisibility(t *testing.T) {
	repository := newMemoryRepository()
	service, _ := New(repository)
	member := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}, Roles: []identity.Role{identity.RoleWorkspaceMember}}
	system := identity.Principal{SubjectID: "user-system", WorkspaceIDs: []string{"workspace-a"}, Roles: []identity.Role{identity.RoleSystemAdmin}}
	connector, err := service.SaveConnectorDefinition(t.Context(), system, SaveConnectorDefinitionRequest{Connector: ConnectorDefinition{ID: "internal-sso", WorkspaceID: "workspace-a", Name: "Internal SSO", Category: "identity", EnvironmentName: "SKY_SSO_TOKEN", AuthorizationURL: "https://auth.example/connect", Custom: true, Exposed: true}})
	if err != nil || connector.Revision != 1 {
		t.Fatalf("created connector = %#v, %v", connector, err)
	}
	visible, err := service.ListConnectorDefinitions(t.Context(), member, "workspace-a")
	if err != nil || len(visible) != 1 || visible[0].ID != connector.ID {
		t.Fatalf("visible connectors = %#v, %v", visible, err)
	}
}

type memoryRepository struct {
	connectors map[string]ConnectorDefinition
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{connectors: map[string]ConnectorDefinition{}}
}
func (r *memoryRepository) ListConnectorDefinitions(_ context.Context, workspaceID string, includeHidden bool) ([]ConnectorDefinition, error) {
	values := []ConnectorDefinition{}
	for _, value := range r.connectors {
		if value.WorkspaceID == workspaceID && (includeHidden || value.Exposed) {
			values = append(values, value)
		}
	}
	return values, nil
}

func (r *memoryRepository) SaveConnectorDefinition(_ context.Context, value ConnectorDefinition, expected uint64) (ConnectorDefinition, error) {
	key := value.WorkspaceID + "\x00" + value.ID
	current, exists := r.connectors[key]
	if expected == 0 {
		if exists {
			return ConnectorDefinition{}, ErrConflict
		}
		value.Revision = 1
	} else {
		if !exists || current.Revision != expected {
			return ConnectorDefinition{}, ErrConflict
		}
		value.Revision = expected + 1
	}
	r.connectors[key] = value
	return value, nil
}

func (r *memoryRepository) DeleteConnectorDefinition(_ context.Context, workspaceID, connectorID string, expected uint64, _ string, _ time.Time) error {
	key := workspaceID + "\x00" + connectorID
	value, exists := r.connectors[key]
	if !exists || value.Revision != expected || !value.Custom {
		return ErrConflict
	}
	delete(r.connectors, key)
	return nil
}
