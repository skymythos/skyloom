// Package connectordefinition 拥有工作区连接器目录定义、可见性与治理审计。
package connectordefinition

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrInvalid   = errors.New("invalid workspace experience value")
	ErrForbidden = errors.New("workspace experience operation forbidden")
	ErrConflict  = errors.New("workspace experience revision conflict")
	ErrNotFound  = errors.New("workspace experience state not found")
)
var resourceKindPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type ConnectorDefinition struct {
	ID               string    `json:"id"`
	WorkspaceID      string    `json:"workspaceId"`
	Name             string    `json:"name"`
	Category         string    `json:"category"`
	Description      string    `json:"description"`
	EnvironmentName  string    `json:"environmentName,omitempty"`
	AuthorizationURL string    `json:"authorizationUrl,omitempty"`
	Custom           bool      `json:"custom"`
	Exposed          bool      `json:"exposed"`
	Revision         uint64    `json:"revision"`
	UpdatedBy        string    `json:"updatedBy"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

type SaveConnectorDefinitionRequest struct {
	Connector        ConnectorDefinition `json:"connector"`
	ExpectedRevision uint64              `json:"expectedRevision"`
}

type Repository interface {
	ListConnectorDefinitions(context.Context, string, bool) ([]ConnectorDefinition, error)
	SaveConnectorDefinition(context.Context, ConnectorDefinition, uint64) (ConnectorDefinition, error)
	DeleteConnectorDefinition(context.Context, string, string, uint64, string, time.Time) error
}
type Service struct {
	repository Repository
	now        func() time.Time
}

func New(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository, now: time.Now}, nil
}
func allowed(principal identity.Principal, workspaceID string) bool {
	return principal.SubjectID != "" && (principal.HasRole(identity.RoleSystemAdmin) || principal.CanAccessWorkspace(workspaceID))
}
func (s *Service) ListConnectorDefinitions(ctx context.Context, principal identity.Principal, workspaceID string) ([]ConnectorDefinition, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if !allowed(principal, workspaceID) {
		return nil, ErrForbidden
	}
	return s.repository.ListConnectorDefinitions(ctx, workspaceID, principal.HasRole(identity.RoleSystemAdmin))
}
func (s *Service) SaveConnectorDefinition(ctx context.Context, principal identity.Principal, request SaveConnectorDefinitionRequest) (ConnectorDefinition, error) {
	value := request.Connector
	value.ID, value.WorkspaceID, value.Name = strings.TrimSpace(value.ID), strings.TrimSpace(value.WorkspaceID), strings.TrimSpace(value.Name)
	value.Category, value.Description = strings.TrimSpace(value.Category), strings.TrimSpace(value.Description)
	value.EnvironmentName, value.AuthorizationURL = strings.TrimSpace(value.EnvironmentName), strings.TrimSpace(value.AuthorizationURL)
	if !principal.HasRole(identity.RoleSystemAdmin) || !principal.CanAccessWorkspace(value.WorkspaceID) {
		return ConnectorDefinition{}, ErrForbidden
	}
	if !resourceKindPattern.MatchString(value.ID) || value.Name == "" || !resourceKindPattern.MatchString(value.Category) || value.Custom && (value.EnvironmentName == "" || value.AuthorizationURL == "") {
		return ConnectorDefinition{}, ErrInvalid
	}
	value.UpdatedBy, value.UpdatedAt = principal.SubjectID, s.now().UTC()
	return s.repository.SaveConnectorDefinition(ctx, value, request.ExpectedRevision)
}
func (s *Service) DeleteConnectorDefinition(ctx context.Context, principal identity.Principal, workspaceID, connectorID string, expectedRevision uint64) error {
	workspaceID, connectorID = strings.TrimSpace(workspaceID), strings.TrimSpace(connectorID)
	if !principal.HasRole(identity.RoleSystemAdmin) || !principal.CanAccessWorkspace(workspaceID) {
		return ErrForbidden
	}
	return s.repository.DeleteConnectorDefinition(ctx, workspaceID, connectorID, expectedRevision, principal.SubjectID, s.now().UTC())
}
