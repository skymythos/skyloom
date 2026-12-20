package observability

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
)

// KnowledgeQualityBackend is deliberately separate from Task telemetry: its
// events can belong to a Turn without a Task and callers must apply current
// RBAC before issuing the workspace-scoped query.
type KnowledgeQualityBackend interface {
	Query(context.Context, knowledgequality.Query) ([]knowledgequality.Event, error)
}

func NewKnowledgeQualityBackend(config BackendConfig) (KnowledgeQualityBackend, error) {
	return knowledgequality.NewGreptimeDB(knowledgequality.GreptimeConfig{
		Endpoint:   config.Endpoint,
		Database:   config.Database,
		Username:   config.Username,
		Password:   config.Password,
		HTTPClient: config.HTTPClient,
	})
}
