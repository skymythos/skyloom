package distillationconfig

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type PostgresRepository struct{ records *records.Store }

func NewPostgresRepository(store *records.Store) (*PostgresRepository, error) {
	if store == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{records: store}, nil
}
func configScope() projectmemory.Scope {
	return projectmemory.Scope{UserID: "platform", WorkspaceID: "settings", ProjectID: "memory-processing"}
}
func (r *PostgresRepository) Load(ctx context.Context) (Configuration, error) {
	row, err := r.records.Get(ctx, configScope(), "configuration")
	if errors.Is(err, projectmemory.ErrNotFound) {
		return Configuration{}, nil
	}
	if err != nil {
		return Configuration{}, err
	}
	var value Configuration
	err = json.Unmarshal([]byte(row.Content), &value)
	value.Revision = row.Revision
	return value, err
}
func (r *PostgresRepository) Save(ctx context.Context, value Configuration, expected uint64) (Configuration, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return Configuration{}, err
	}
	row, err := r.records.ApplyProjectMemory(ctx, projectmemory.Command{Operation: "project.memory.upsert", Scope: configScope(), Memory: api.ProjectMemory{ID: "configuration", Content: string(raw)}, ExpectedRevision: expected, IdempotencyKey: string(raw)})
	if errors.Is(err, projectmemory.ErrConflict) {
		err = ErrRevisionConflict
	}
	value.Revision = row.Revision
	return value, err
}
