package interaction

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrVersionConflict = errors.New("interaction request version conflict")
	ErrAlreadyResolved = errors.New("interaction request already resolved")
)

// Item 是来源请求的持久投影。RequestVersion 约束业务输入；ViewRevision 仅标识投影更新。
type Item struct {
	RecipientUserID string          `json:"-"`
	ItemID          string          `json:"itemId"`
	WorkspaceID     string          `json:"workspaceId"`
	SourceKind      string          `json:"sourceKind"`
	SourceRef       SourceRef       `json:"sourceRef"`
	RequestVersion  string          `json:"requestVersion"`
	ViewRevision    string          `json:"viewRevision"`
	Title           string          `json:"title"`
	State           string          `json:"state"`
	RequestedAt     time.Time       `json:"requestedAt"`
	ExpiresAt       *time.Time      `json:"expiresAt,omitempty"`
	ObservedAt      time.Time       `json:"observedAt"`
	Freshness       string          `json:"freshness"`
	Actions         []Action        `json:"actions"`
	Evidence        Evidence        `json:"evidence"`
	DomainOutcome   json.RawMessage `json:"domainOutcome,omitempty"`
}
type SourceRef struct {
	ResourceID          string `json:"resourceId"`
	RequestID           string `json:"requestId"`
	WorkNodeID          string `json:"workNodeId"`
	ExecutionGeneration uint64 `json:"executionGeneration"`
	ArtifactDigest      string `json:"artifactDigest"`
}
type Action struct {
	ActionID       string `json:"actionId"`
	Label          string `json:"label"`
	RequiresReason bool   `json:"requiresReason"`
}
type Evidence struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Digest string `json:"digest"`
}
type ListOptions struct {
	Cursor  string
	Limit   int
	TaskID  string
	Summary bool
	Window  SummaryWindow
}

// KnownCount 只包括本页通过实时资格校验的事项，不计入未授权或未读取对象。
// 来源跨存储扫描不能证明授权全集快照，故 Count=null、Coverage=partial。
type ItemPage struct {
	Items           []Item    `json:"items"`
	NextCursor      string    `json:"nextCursor,omitempty"`
	Count           *int      `json:"count"`
	KnownCount      int       `json:"knownCount"`
	Coverage        string    `json:"coverage"`
	AsOf            time.Time `json:"asOf"`
	SnapshotVersion string    `json:"-"`
	WindowDigests   []string  `json:"-"`
}

// ItemStore 不承担业务授权；公开查询必须经过 ItemSource.AuthorizeItem。
type ItemStore interface {
	UpsertItem(context.Context, Item) error
	GetStoredItem(context.Context, string, string) (Item, error)
	ListStoredItems(context.Context, string, ListOptions) ([]Item, string, error)
}

// ItemSource 授权只查询当前资格；刷新失败必须保留旧投影且禁用动作。
type ItemSource interface {
	AuthorizeItem(context.Context, Scope, Item) error
	RefreshItem(context.Context, Item) (Item, error)
}
type ItemService struct {
	store      ItemStore
	operations *Service
	sources    map[string]ItemSource
	authorize  ReceiptAuthorizer
}

func NewItemService(store ItemStore, operations *Service, sources map[string]ItemSource, authorize ReceiptAuthorizer) (*ItemService, error) {
	if store == nil || operations == nil || len(sources) == 0 || authorize == nil {
		return nil, ErrInvalid
	}
	copied := make(map[string]ItemSource, len(sources))
	for kind, source := range sources {
		if source == nil || !validText(kind, 100) {
			return nil, ErrInvalid
		}
		copied[kind] = source
	}
	return &ItemService{store: store, operations: operations, sources: copied, authorize: authorize}, nil
}
