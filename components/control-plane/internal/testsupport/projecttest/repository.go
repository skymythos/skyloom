package projecttest

import (
	"context"
	"sort"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
)

type MemoryRepository struct {
	mu       sync.RWMutex
	projects map[string]project.Project
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{projects: map[string]project.Project{}}
}

func (r *MemoryRepository) Create(ctx context.Context, value project.Project) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, current := range r.projects {
		if current.WorkspaceID == value.WorkspaceID && current.Name == value.Name {
			return project.ErrConflict
		}
	}
	if _, exists := r.projects[value.ID]; exists {
		return project.ErrConflict
	}
	r.projects[value.ID] = value
	return nil
}

func (r *MemoryRepository) Get(ctx context.Context, id string) (project.Project, error) {
	if err := ctx.Err(); err != nil {
		return project.Project{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, exists := r.projects[id]
	if !exists {
		return project.Project{}, project.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) List(ctx context.Context, workspaceID string) ([]project.Project, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]project.Project, 0)
	for _, value := range r.projects {
		if value.WorkspaceID == workspaceID {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Name < values[j].Name })
	return values, nil
}
