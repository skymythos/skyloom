// Package project owns Control Plane project identity and workspace ownership.
// Knowledge content and indexing are exclusively owned by the LightRAG-backed
// knowledge module.
package project

import (
	"errors"
	"time"
)

var (
	ErrNotFound  = errors.New("project not found")
	ErrForbidden = errors.New("project access is forbidden")
	ErrInvalid   = errors.New("project input is invalid")
	ErrConflict  = errors.New("project already exists")
)

type Project struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type CreateRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}
