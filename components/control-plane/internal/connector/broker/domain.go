// Package connectorbroker owns task-scoped delegation and immutable external
// source snapshots. Provider credentials stay behind the Documents seam.
package connectorbroker

import (
	"context"
	"errors"
	"time"
)

var (
	ErrInvalid      = errors.New("invalid connector delegation")
	ErrUnauthorized = errors.New("connector delegation is unauthorized or expired")
	ErrForbidden    = errors.New("connector delegation is forbidden")
	ErrNotFound     = errors.New("connector source snapshot not found")
)

const (
	AudienceEnterpriseDocs = "skymythos:enterprise-docs"
	CapabilityRead         = "enterprise-docs.read"
)

type Source struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	URL      string `json:"url"`
}

type DelegateRequest struct {
	TaskID         string
	UserID         string
	OrganizationID string
	WorkspaceID    string
	Sources        []Source
}

type Delegation struct {
	Token     string
	ExpiresAt time.Time
	Sources   []Source
}

type Grant struct {
	ConnectionID   string `json:"connectionId"`
	Provider       string `json:"provider"`
	Revision       uint64 `json:"revision"`
	OrganizationID string `json:"organizationId"`
	WorkspaceID    string `json:"workspaceId"`
	OwnerUserID    string `json:"ownerUserId"`
}

type ResolveGrantRequest struct {
	OrganizationID string
	WorkspaceID    string
	UserID         string
	Provider       string
}

type FetchDocumentRequest struct {
	Grant Grant
	URL   string
}

type ExternalDocument struct {
	Provider           string
	ExternalDocumentID string
	CanonicalURL       string
	ExternalRevision   string
	Title              string
	Markdown           string
}

type SourceSnapshot struct {
	TaskID             string    `json:"taskId"`
	SourceID           string    `json:"sourceId"`
	Provider           string    `json:"provider"`
	ConnectionID       string    `json:"connectionId"`
	GrantRevision      uint64    `json:"grantRevision"`
	ExternalDocumentID string    `json:"externalDocumentId"`
	CanonicalURL       string    `json:"canonicalUrl"`
	ExternalRevision   string    `json:"externalRevision,omitempty"`
	Title              string    `json:"title"`
	Markdown           string    `json:"markdown"`
	SHA256             string    `json:"sha256"`
	ActorID            string    `json:"actorId"`
	FrozenAt           time.Time `json:"frozenAt"`
	Revision           uint64    `json:"revision"`
}

type Documents interface {
	ResolveTaskGrant(context.Context, ResolveGrantRequest) (Grant, error)
	ValidateTaskGrant(context.Context, Grant) error
	FetchTaskDocument(context.Context, FetchDocumentRequest) (ExternalDocument, error)
}

type Access interface {
	AuthorizeConnectorTask(context.Context, string, string, string) error
}

type TaskAccess interface {
	AuthorizeConnectorRead(context.Context, string, string, string) error
}

type Repository interface {
	GetSnapshot(context.Context, string, string) (SourceSnapshot, error)
	CreateSnapshot(context.Context, SourceSnapshot) (SourceSnapshot, error)
}
