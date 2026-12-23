// Package documentsync owns provider-neutral synchronization of external
// document trees into Knowledge. Provider credentials and Knowledge internals
// stay behind narrow ports so this package only models synchronization.
package documentsync

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

var (
	ErrInvalid       = errors.New("invalid document synchronization state")
	ErrNotFound      = errors.New("document synchronization record not found")
	ErrRevision      = errors.New("document synchronization revision conflict")
	ErrLeaseHeld     = errors.New("document synchronization lease is held")
	ErrLeaseLost     = errors.New("document synchronization lease was lost")
	ErrAuthorization = errors.New("document provider authorization failed")
	ErrStopped       = errors.New("document synchronization stopped")
)

type RootStatus string

const (
	RootActive              RootStatus = "active"
	RootAuthorizationFailed RootStatus = "authorization_failed"
)

type SourceRoot struct {
	Task           *TaskConfig   `json:"task,omitempty"`
	ID             string        `json:"id"`
	ConnectionID   string        `json:"connectionId"`
	Provider       string        `json:"provider"`
	WorkspaceID    string        `json:"workspaceId"`
	ProjectID      string        `json:"projectId"`
	ExternalRootID string        `json:"externalRootId"`
	PollInterval   time.Duration `json:"pollInterval"`
	Paused         bool          `json:"paused"`
	Status         RootStatus    `json:"status"`
	Cursor         string        `json:"cursor,omitempty"`
	Checkpoint     string        `json:"checkpoint,omitempty"`
	ScanRunID      string        `json:"scanRunId,omitempty"`
	Revision       uint64        `json:"revision"`
	LastSyncAt     *time.Time    `json:"lastSyncAt,omitempty"`
	LastSuccessAt  *time.Time    `json:"lastSuccessAt,omitempty"`
	LastError      string        `json:"lastError,omitempty"`
}

func (r SourceRoot) Validate() error {
	if blank(r.ID) || blank(r.ConnectionID) || blank(r.Provider) || blank(r.WorkspaceID) || blank(r.ExternalRootID) || r.PollInterval <= 0 {
		return ErrInvalid
	}
	if r.Task != nil {
		if err := r.Task.Validate(); err != nil {
			return err
		}
	} else if blank(r.ProjectID) {
		return ErrInvalid
	}
	if r.Status != "" && r.Status != RootActive && r.Status != RootAuthorizationFailed {
		return ErrInvalid
	}
	return nil
}

type DocumentState string

const (
	DocumentActive      DocumentState = "active"
	DocumentQuarantined DocumentState = "quarantined"
	DocumentArchived    DocumentState = "archived"
)

// SourceDocument has one stable identity per connection and provider object.
// Root coverage is represented separately by SourceMembership so overlapping
// roots cannot duplicate imports or prematurely archive the target document.
type SourceDocument struct {
	TargetScope        string        `json:"targetScope,omitempty"`
	ID                 string        `json:"id"`
	ConnectionID       string        `json:"connectionId"`
	ProjectID          string        `json:"projectId"`
	Provider           string        `json:"provider"`
	ExternalDocumentID string        `json:"externalDocumentId"`
	Name               string        `json:"name"`
	CanonicalURL       string        `json:"canonicalUrl,omitempty"`
	ExternalRevision   string        `json:"externalRevision,omitempty"`
	ContentSHA256      string        `json:"contentSha256,omitempty"`
	ContentType        string        `json:"contentType,omitempty"`
	TargetDocumentID   string        `json:"targetDocumentId,omitempty"`
	TargetRevision     uint64        `json:"targetRevision,omitempty"`
	State              DocumentState `json:"state"`
	UpdatedAt          time.Time     `json:"updatedAt"`
}

type MembershipState string

const (
	MembershipActive      MembershipState = "active"
	MembershipQuarantined MembershipState = "quarantined"
	MembershipArchived    MembershipState = "archived"
)

type SourceMembership struct {
	RootID           string          `json:"rootId"`
	DocumentID       string          `json:"documentId"`
	Path             string          `json:"path"`
	ParentExternalID string          `json:"parentExternalId,omitempty"`
	State            MembershipState `json:"state"`
	MissingFullScans uint32          `json:"missingFullScans"`
	LastSeenRunID    string          `json:"lastSeenRunId,omitempty"`
	UpdatedAt        time.Time       `json:"updatedAt"`
}

type RunStatus string

const (
	RunRunning             RunStatus = "running"
	RunSucceeded           RunStatus = "succeeded"
	RunPartial             RunStatus = "partial"
	RunFailed              RunStatus = "failed"
	RunAuthorizationFailed RunStatus = "authorization_failed"
	RunStopped             RunStatus = "stopped"
)

type ItemStatus string

const (
	ItemImported    ItemStatus = "imported"
	ItemUpdated     ItemStatus = "updated"
	ItemUnchanged   ItemStatus = "unchanged"
	ItemMoved       ItemStatus = "moved"
	ItemQuarantined ItemStatus = "quarantined"
	ItemArchived    ItemStatus = "archived"
	ItemFailed      ItemStatus = "failed"
)

type SyncItem struct {
	ExternalDocumentID string     `json:"externalDocumentId"`
	DocumentID         string     `json:"documentId,omitempty"`
	Path               string     `json:"path,omitempty"`
	PreviousPath       string     `json:"previousPath,omitempty"`
	Status             ItemStatus `json:"status"`
	Reason             string     `json:"reason,omitempty"`
	Error              string     `json:"error,omitempty"`
	Err                error      `json:"-"`
}

type SyncRun struct {
	ID               string     `json:"id"`
	RootID           string     `json:"rootId"`
	Status           RunStatus  `json:"status"`
	CursorBefore     string     `json:"cursorBefore,omitempty"`
	CursorAfter      string     `json:"cursorAfter,omitempty"`
	CheckpointBefore string     `json:"checkpointBefore,omitempty"`
	CheckpointAfter  string     `json:"checkpointAfter,omitempty"`
	FullScan         bool       `json:"fullScan"`
	Failure          string     `json:"failure,omitempty"`
	StartedAt        time.Time  `json:"startedAt"`
	FinishedAt       time.Time  `json:"finishedAt,omitempty"`
	Items            []SyncItem `json:"items"`
}

func (r SyncRun) HasFailures() bool {
	if r.Status == RunFailed || r.Status == RunAuthorizationFailed || r.Status == RunPartial {
		return true
	}
	for _, item := range r.Items {
		if item.Status == ItemFailed {
			return true
		}
	}
	return false
}

func (r SyncRun) Counts() map[ItemStatus]int {
	result := map[ItemStatus]int{}
	for _, item := range r.Items {
		result[item.Status]++
	}
	return result
}

type ProviderDocument struct {
	ExternalID       string `json:"externalId"`
	ParentExternalID string `json:"parentExternalId,omitempty"`
	Name             string `json:"name"`
	Path             string `json:"path"`
	CanonicalURL     string `json:"canonicalUrl,omitempty"`
	Revision         string `json:"revision,omitempty"`
}

func (d ProviderDocument) validate() error {
	if blank(d.ExternalID) || blank(d.Name) {
		return ErrInvalid
	}
	clean, err := cleanPath(d.Path)
	if err != nil {
		return err
	}
	if clean != d.Path {
		return fmt.Errorf("%w: provider path is not canonical", ErrInvalid)
	}
	return nil
}

type ProviderPage struct {
	Incremental bool               `json:"incremental,omitempty"`
	Documents   []ProviderDocument `json:"documents"`
	NextCursor  string             `json:"nextCursor,omitempty"`
	Checkpoint  string             `json:"checkpoint,omitempty"`
	Complete    bool               `json:"complete"`
}

type ProviderContent struct {
	Body      []byte `json:"body"`
	MediaType string `json:"mediaType"`
}

type ListRequest struct {
	Root       SourceRoot
	Cursor     string
	Checkpoint string
}

type FetchRequest struct {
	Root     SourceRoot
	Document ProviderDocument
}

type ImportRequest struct {
	RootID             string
	KnowledgeBaseID    string
	FolderPath         string
	Path               string
	IdempotencyKey     string
	WorkspaceID        string
	ProjectID          string
	Provider           string
	ConnectionID       string
	ExternalDocumentID string
	Name               string
	CanonicalURL       string
	ExternalRevision   string
	MediaType          string
	Content            []byte
}

type ImportResult struct {
	TargetDocumentID string
	TargetRevision   uint64
}

type ArchiveRequest struct {
	IdempotencyKey     string
	WorkspaceID        string
	ProjectID          string
	ConnectionID       string
	ExternalDocumentID string
	TargetDocumentID   string
}

type Lease struct {
	RootID, Owner, Token string
	ExpiresAt            time.Time
}

type CommitRequest struct {
	Root        SourceRoot
	Documents   []SourceDocument
	Memberships []SourceMembership
	Run         SyncRun
	Expected    uint64
	Lease       Lease
}

func blank(value string) bool { return strings.TrimSpace(value) == "" }

func cleanPath(value string) (string, error) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if value == "" || strings.HasPrefix(value, "/") {
		return "", ErrInvalid
	}
	clean := path.Clean(value)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", ErrInvalid
	}
	return clean, nil
}
