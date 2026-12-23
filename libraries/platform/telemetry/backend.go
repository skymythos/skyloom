package observability

import (
	"context"
	"errors"
	"strings"
	"time"
)

var ErrTelemetryNotFound = errors.New("task telemetry not found")

// TaskQuery is the complete caller-facing query contract. Backend-specific SQL,
// table names and attribute encodings stay behind this seam.
type TaskQuery struct {
	WorkspaceID string
	TaskID      string
}

type BackendHealth struct {
	Name      string    `json:"name"`
	Available bool      `json:"available"`
	CheckedAt time.Time `json:"checkedAt"`
	Detail    string    `json:"detail,omitempty"`
}

// Backend is the persistent query seam used by the control plane. Implementations
// must return the canonical Fusion report and never expose vendor query models.
type Backend interface {
	QueryTask(context.Context, TaskQuery) (Report, error)
	Health(context.Context) BackendHealth
}

// ContentBackend is opt-in and intentionally separate from Backend. Generic
// run, trace and metric queries must never load Prompt/Response bodies.
type ContentBackend interface {
	QueryTaskContent(context.Context, TaskQuery) (Content, error)
}

// Purger is intentionally optional so read-only backends remain valid. Admin
// purge fails closed unless the configured backend can delete governed content.
type Purger interface {
	PurgeTask(context.Context, TaskQuery) error
}

func ValidateTaskQuery(query TaskQuery) error {
	if strings.TrimSpace(query.WorkspaceID) == "" || strings.TrimSpace(query.TaskID) == "" {
		return errors.New("workspace and task IDs are required")
	}
	if strings.ContainsAny(query.WorkspaceID+query.TaskID, "\r\n\x00") {
		return errors.New("workspace and task IDs contain invalid characters")
	}
	return nil
}
