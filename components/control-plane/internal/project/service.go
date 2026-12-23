package project

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type Service interface {
	Create(context.Context, identity.Principal, CreateRequest) (Project, error)
	Get(context.Context, identity.Principal, string) (Project, error)
	List(context.Context, identity.Principal, string) ([]Project, error)
}

type service struct {
	repository Repository
	now        func() time.Time
}

func New(repository Repository) (Service, error) {
	if repository == nil {
		return nil, fmt.Errorf("project repository is required")
	}
	return &service{repository: repository, now: func() time.Time { return time.Now().UTC() }}, nil
}

func (s *service) Create(ctx context.Context, principal identity.Principal, request CreateRequest) (Project, error) {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.Name = strings.TrimSpace(request.Name)
	request.Description = strings.TrimSpace(request.Description)
	if request.WorkspaceID == "" || request.Name == "" || len(request.Name) > 120 || len(request.Description) > 2000 || principal.SubjectID == "" {
		return Project{}, ErrInvalid
	}
	if !principal.CanWriteWorkspace(request.WorkspaceID) {
		return Project{}, ErrForbidden
	}
	id, err := randomID()
	if err != nil {
		return Project{}, err
	}
	now := s.now()
	value := Project{ID: id, WorkspaceID: request.WorkspaceID, Name: request.Name, Description: request.Description, CreatedBy: principal.SubjectID, CreatedAt: now, UpdatedAt: now}
	if err = s.repository.Create(ctx, value); err != nil {
		return Project{}, err
	}
	return value, nil
}

func (s *service) Get(ctx context.Context, principal identity.Principal, id string) (Project, error) {
	value, err := s.repository.Get(ctx, strings.TrimSpace(id))
	if err != nil {
		return Project{}, err
	}
	if !principal.CanAccessWorkspace(value.WorkspaceID) {
		return Project{}, ErrForbidden
	}
	return value, nil
}

func (s *service) List(ctx context.Context, principal identity.Principal, workspaceID string) ([]Project, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" {
		return nil, ErrInvalid
	}
	if !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	return s.repository.List(ctx, workspaceID)
}

func randomID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate project id: %w", err)
	}
	return "project-" + hex.EncodeToString(buffer), nil
}
