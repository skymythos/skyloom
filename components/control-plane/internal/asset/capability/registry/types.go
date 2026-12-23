package capabilityregistry

import (
	"context"
	"errors"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrNotFound         = errors.New("capability not found")
	ErrForbidden        = errors.New("capability access forbidden")
	ErrInvalid          = errors.New("invalid capability")
	ErrNameExists       = errors.New("capability name already exists")
	ErrRevisionConflict = errors.New("capability revision conflict")
	ErrVersionExists    = errors.New("capability release already exists")
	ErrResolution       = errors.New("capability resolution failed")
	ErrYanked           = errors.New("capability release is yanked")
	ErrCorruptedBundle  = errors.New("skill bundle archive is invalid or corrupted")
)

type Scope string

const (
	ScopePublic    Scope = "public"
	ScopeWorkspace Scope = "workspace_private"
)

type Kind string

const (
	KindSkill Kind = "skill"
	KindMCP   Kind = "mcp"
)

type Manifest struct {
	APIVersion string `json:"apiVersion"`
	Kind       Kind   `json:"kind"`
	Name       string `json:"name"`
	Owner      string `json:"owner"`
	Version    string `json:"version"`
	Raw        string `json:"raw"`
}

type Draft struct {
	DisplayName string    `json:"displayName"`
	Manifest    Manifest  `json:"manifest"`
	Blob        *Blob     `json:"blob,omitempty"`
	Revision    uint64    `json:"revision"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type Release struct {
	Version      string     `json:"version"`
	SHA256       string     `json:"sha256"`
	Manifest     Manifest   `json:"manifest"`
	ManifestSHA  string     `json:"manifestSha256"`
	Size         int64      `json:"size"`
	PublishedAt  time.Time  `json:"publishedAt"`
	DeprecatedAt *time.Time `json:"deprecatedAt,omitempty"`
	YankedAt     *time.Time `json:"yankedAt,omitempty"`
}

type Capability struct {
	ID             string            `json:"id"`
	Scope          Scope             `json:"scope"`
	WorkspaceID    string            `json:"workspaceId,omitempty"`
	OwnerUserID    string            `json:"ownerUserId,omitempty"`
	CreatedAt      time.Time         `json:"createdAt"`
	UpdatedBy      string            `json:"updatedBy"`
	UpdatedAt      time.Time         `json:"updatedAt"`
	Kind           Kind              `json:"kind"`
	Name           string            `json:"name"`
	DisplayName    string            `json:"displayName"`
	Owner          string            `json:"owner"`
	Draft          *Draft            `json:"draft,omitempty"`
	Releases       []Release         `json:"releases"`
	Tags           map[string]string `json:"tags"`
	TagRevision    uint64            `json:"tagRevision"`
	SourceRevision uint64            `json:"-"`
	Deleted        bool              `json:"-"`
}

type CapabilityReference struct {
	Kind                 Kind   `json:"kind"`
	Name                 string `json:"name"`
	Version              string `json:"version"`
	Required             bool   `json:"required"`
	RefreshSkillOnRework bool   `json:"refreshSkillOnRework,omitempty"`
}

type CapabilityLock struct {
	Kind                 Kind                `json:"kind"`
	Name                 string              `json:"name"`
	Scope                Scope               `json:"scope"`
	WorkspaceID          string              `json:"workspaceId,omitempty"`
	OwnerUserID          string              `json:"ownerUserId,omitempty"`
	Version              string              `json:"version"`
	SHA256               string              `json:"sha256"`
	ManifestSHA256       string              `json:"manifestSha256"`
	Reference            CapabilityReference `json:"reference"`
	RefreshSkillOnRework bool                `json:"refreshSkillOnRework,omitempty"`
}

type ListRequest struct {
	WorkspaceID       string `json:"workspaceId"`
	Kind              Kind   `json:"kind,omitempty"`
	IncludeDeprecated bool   `json:"includeDeprecated,omitempty"`
	IncludeInternal   bool   `json:"includeInternal,omitempty"`
}

type SaveDraftRequest struct {
	Scope            Scope  `json:"scope"`
	WorkspaceID      string `json:"workspaceId,omitempty"`
	Kind             Kind   `json:"kind"`
	Name             string `json:"name"`
	DisplayName      string `json:"displayName"`
	Manifest         string `json:"manifest"`
	BlobBase64       string `json:"blobBase64,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type PublishRequest struct {
	Scope               Scope  `json:"scope"`
	WorkspaceID         string `json:"workspaceId,omitempty"`
	Kind                Kind   `json:"kind"`
	Name                string `json:"name"`
	Version             string `json:"version"`
	ExpectedRevision    uint64 `json:"expectedRevision"`
	ExpectedTagRevision uint64 `json:"expectedTagRevision"`
	UpdateLatest        bool   `json:"updateLatest"`
}

type MutationRequest struct {
	Scope               Scope  `json:"scope"`
	WorkspaceID         string `json:"workspaceId,omitempty"`
	Kind                Kind   `json:"kind"`
	Name                string `json:"name"`
	Version             string `json:"version"`
	ExpectedTagRevision uint64 `json:"expectedTagRevision"`
}

type DeleteRequest struct {
	SourceRevision        uint64 `json:"-"`
	Scope                 Scope  `json:"scope"`
	WorkspaceID           string `json:"workspaceId,omitempty"`
	Kind                  Kind   `json:"kind"`
	Name                  string `json:"name"`
	ExpectedDraftRevision uint64 `json:"expectedDraftRevision"`
	ExpectedTagRevision   uint64 `json:"expectedTagRevision"`
}

type ResolveRequest struct {
	WorkspaceID string                `json:"workspaceId"`
	References  []CapabilityReference `json:"references"`
}

type ResolveResult struct {
	Locks    []CapabilityLock `json:"locks"`
	Warnings []string         `json:"warnings"`
}

type Service interface {
	List(context.Context, identity.Principal, ListRequest) ([]Capability, error)
	GetManaged(context.Context, identity.Principal, Scope, string, Kind, string) (Capability, error)
	GetReleaseBundle(context.Context, identity.Principal, ReleaseBundleRequest) (ReleaseBundle, error)
	GetInstallableSkillBundle(context.Context, identity.Principal, ReleaseBundleRequest) (InstallableSkillBundle, error)
	SaveDraft(context.Context, identity.Principal, SaveDraftRequest) (Capability, error)
	Publish(context.Context, identity.Principal, PublishRequest) (Capability, error)
	Delete(context.Context, identity.Principal, DeleteRequest) error
	Yank(context.Context, identity.Principal, MutationRequest) (Capability, error)
	Deprecate(context.Context, identity.Principal, MutationRequest) (Capability, error)
	Resolve(context.Context, identity.Principal, ResolveRequest) (ResolveResult, error)
}
