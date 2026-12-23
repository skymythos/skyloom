// Package projectmemory owns the canonical, user-scoped Project Memory port.
package projectmemory

import (
	"context"
	"errors"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var (
	ErrForbidden   = errors.New("project memory forbidden")
	ErrInvalid     = errors.New("project memory invalid")
	ErrConflict    = errors.New("project memory conflict")
	ErrNotFound    = errors.New("project memory not found")
	ErrUnavailable = errors.New("project memory unavailable")
)

// Scope is derived from the authenticated Runner owner. Callers must never
// accept UserID from a Console request or a model tool argument.
type Scope struct {
	AgentID     string `json:"agentId,omitempty"`
	AudienceID  string `json:"audienceId,omitempty"`
	Kind        string `json:"kind,omitempty"`
	UserID      string `json:"userId"`
	WorkspaceID string `json:"workspaceId"`
	ProjectID   string `json:"projectId"`
}

// Command describes one idempotent mutation of an independently versioned
// Project Memory entry. The backend persists both the entry and the receipt.
type Command struct {
	Operation        string            `json:"operation"`
	Scope            Scope             `json:"scope"`
	Memory           api.ProjectMemory `json:"memory"`
	ExpectedRevision uint64            `json:"expectedRevision"`
	IdempotencyKey   string            `json:"idempotencyKey"`
}

// Backend is the canonical Project Memory boundary shared by Runner and
// Control Plane, backed by the pluggable store.Store SPI.
type Backend interface {
	ListProjectMemories(context.Context, Scope, bool) ([]api.ProjectMemory, error)
	ApplyProjectMemory(context.Context, Command) (api.ProjectMemory, error)
}

// Purger 删除指定分区的原生当前记忆；上层项目生命周期禁止已清除项目重新读写。
type Purger interface {
	PurgeProjectMemories(context.Context, Scope, string) error
}

type Recaller interface {
	Recall(context.Context, Scope, string, int) ([]api.ProjectMemory, error)
}
