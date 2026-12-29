// Package environmentconfig owns logical environments and immutable, environment-bound
// configuration snapshots for executable Marketplace artifacts.
package environmentconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrInvalid            = errors.New("invalid environment configuration request")
	ErrCapabilityNotFound = fmt.Errorf("%w: environment capability was not found", ErrInvalid)
	ErrForbidden          = errors.New("environment configuration operation forbidden")
	ErrNotFound           = errors.New("environment configuration not found")
	ErrRevisionConflict   = errors.New("environment configuration revision conflict")
	ErrVersionExists      = errors.New("environment configuration release version exists")
	ErrMissingKeys        = errors.New("environment configuration keys are missing")
	ErrUnavailable        = errors.New("environment configuration capability resolver unavailable")
)

const (
	CapabilityKindSkill = "skill"
	CapabilityKindMCP   = "mcp"
	CapabilityKindCLI   = "cli"
	MaxCapabilities     = 32
	MaxInstructions     = 4000
	// ScopeWorkspace marks an Environment owned by one Workspace and created in
	// its Marketplace. ScopePlatform marks a legacy platform-level Environment
	// (workspace_id empty) that every Workspace can read and only platform
	// operations can edit.
	ScopePersonal  = "personal"
	ScopeWorkspace = "workspace"
	ScopePlatform  = "platform"
)

type ArtifactKind string

const (
	ArtifactAgent ArtifactKind = "agent"
	ArtifactMCP   ArtifactKind = "mcp"
	ArtifactSkill ArtifactKind = "skill"
)

type Action string

const (
	ActionRead      Action = "read"
	ActionManage    Action = "manage"
	ActionConfigure Action = "configure"
	ActionUse       Action = "use"
)

type ArtifactRef struct {
	Kind        ArtifactKind `json:"kind"`
	ID          string       `json:"id"`
	Version     string       `json:"version"`
	WorkspaceID string       `json:"workspaceId,omitempty"`
}

// Capability 把一个 Marketplace 能力版本锁定到环境。Ref 是客户端给出的引用
// <kind>/<资产 ID>@<版本>；Name、Digest 和 Platform 总是由服务按解析结果写入，
// 客户端不能声明任意摘要。
type Capability struct {
	Kind        string `json:"kind"`                  // "skill" | "cli" | "mcp"
	Name        string `json:"name"`                  // Marketplace 资产名称
	Ref         string `json:"ref"`                   // "<kind>/<资产 ID>@<版本>"
	Digest      string `json:"digest"`                // 发布摘要；Skill 和 CLI 是包 ZIP 的 SHA-256
	Platform    string `json:"platform,omitempty"`    // 只用于 CLI：any 或 GOOS/GOARCH
	WorkspaceID string `json:"workspaceId,omitempty"` // 解析所在的工作区
}

// Environment belongs to a Workspace. WorkspaceID empty means a legacy
// platform-level Environment: readable everywhere, editable by platform
// operations only. Scope is derived on read and never persisted.
type Environment struct {
	CapabilitiesConfigured bool         `json:"capabilitiesConfigured,omitempty"`
	OwnerUserID            string       `json:"ownerUserId,omitempty"`
	ID                     string       `json:"id"`
	WorkspaceID            string       `json:"workspaceId,omitempty"`
	Scope                  string       `json:"scope,omitempty"`
	Name                   string       `json:"name"`
	Description            string       `json:"description"`
	Instructions           string       `json:"instructions,omitempty"`
	RuntimeImageID         string       `json:"runtimeImageId,omitempty"`
	Capabilities           []Capability `json:"capabilities,omitempty"`
	Revision               uint64       `json:"revision"`
	CreatedBy              string       `json:"createdBy"`
	UpdatedBy              string       `json:"updatedBy"`
	CreatedAt              time.Time    `json:"createdAt"`
	UpdatedAt              time.Time    `json:"updatedAt"`
}
type SecretValue struct {
	EnvironmentID string
	UserID        string
	ArtifactKind  ArtifactKind
	ArtifactID    string
	Key           string
	Ciphertext    string
	KeyVersion    string
	Revision      uint64
	UpdatedBy     string
	UpdatedAt     time.Time
}
type ValueStatus struct {
	Key        string    `json:"key"`
	Configured bool      `json:"configured"`
	Revision   uint64    `json:"revision"`
	UpdatedAt  time.Time `json:"updatedAt,omitempty"`
}
type Template struct {
	Artifact     ArtifactRef     `json:"artifact"`
	Content      json.RawMessage `json:"content"`
	PlatformKeys []string        `json:"platformKeys"`
	OwnKeys      []string        `json:"ownKeys"`
	Revision     uint64          `json:"revision"`
	UpdatedBy    string          `json:"updatedBy"`
	UpdatedAt    time.Time       `json:"updatedAt"`
}
type Release struct {
	Artifact     ArtifactRef     `json:"artifact"`
	Version      string          `json:"version"`
	Content      json.RawMessage `json:"content"`
	PlatformKeys []string        `json:"platformKeys"`
	OwnKeys      []string        `json:"ownKeys"`
	Digest       string          `json:"digest"`
	PublishedBy  string          `json:"publishedBy"`
	PublishedAt  time.Time       `json:"publishedAt"`
}
type UseSnapshot struct {
	ID                    string            `json:"id"`
	UseID                 string            `json:"useId"`
	Artifact              ArtifactRef       `json:"artifact"`
	TemplateVersion       string            `json:"templateVersion"`
	EnvironmentID         string            `json:"environmentId"`
	RenderedContent       json.RawMessage   `json:"renderedContent"`
	MaskedRenderedContent json.RawMessage   `json:"-"`
	Values                map[string]string `json:"-"`
	FrozenValues          []SecretValue     `json:"-"`
	Digest                string            `json:"digest"`
	CreatedBy             string            `json:"createdBy"`
	CreatedAt             time.Time         `json:"createdAt"`
}

type SaveEnvironmentRequest struct {
	Environment      Environment `json:"environment"`
	ExpectedRevision uint64      `json:"expectedRevision"`
}
type DeleteEnvironmentRequest struct {
	EnvironmentID    string `json:"environmentId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}
type SaveValueRequest struct {
	EnvironmentID    string       `json:"environmentId"`
	ArtifactKind     ArtifactKind `json:"artifactKind,omitempty"`
	ArtifactID       string       `json:"artifactId,omitempty"`
	ArtifactVersion  string       `json:"artifactVersion,omitempty"`
	WorkspaceID      string       `json:"workspaceId,omitempty"`
	Key              string       `json:"key"`
	Value            string       `json:"value"`
	ExpectedRevision uint64       `json:"expectedRevision"`
}
type SaveTemplateRequest struct {
	ArtifactKind     ArtifactKind    `json:"artifactKind"`
	ArtifactID       string          `json:"artifactId"`
	ArtifactVersion  string          `json:"artifactVersion"`
	WorkspaceID      string          `json:"workspaceId,omitempty"`
	Content          json.RawMessage `json:"content"`
	PlatformKeys     []string        `json:"platformKeys"`
	OwnKeys          []string        `json:"ownKeys"`
	ExpectedRevision uint64          `json:"expectedRevision"`
}
type PublishRequest struct {
	ArtifactKind     ArtifactKind `json:"artifactKind"`
	ArtifactID       string       `json:"artifactId"`
	ArtifactVersion  string       `json:"artifactVersion"`
	WorkspaceID      string       `json:"workspaceId,omitempty"`
	Version          string       `json:"version"`
	ExpectedRevision uint64       `json:"expectedRevision"`
}
type ResolveRequest struct {
	LegacyEnvironmentID string       `json:"-"`
	ArtifactKind        ArtifactKind `json:"artifactKind"`
	ArtifactID          string       `json:"artifactId"`
	ArtifactVersion     string       `json:"artifactVersion"`
	WorkspaceID         string       `json:"workspaceId,omitempty"`
	TemplateVersion     string       `json:"templateVersion"`
	EnvironmentID       string       `json:"environmentId"`
	UseID               string       `json:"useId,omitempty"`
}
type Preview struct {
	RenderedContent json.RawMessage `json:"renderedContent"`
	MissingKeys     []string        `json:"missingKeys"`
	Ready           bool            `json:"ready"`
}

type Authorizer interface {
	AuthorizeArtifact(context.Context, iam.Principal, ArtifactRef, Action) error
}

type MCPTemplateSource interface {
	GetMCPTemplate(context.Context, iam.Principal, ArtifactRef) (Template, error)
	GetMCPRelease(context.Context, iam.Principal, ArtifactRef, string) (Release, error)
	ListMCPReleases(context.Context, iam.Principal, ArtifactRef) ([]Release, error)
}

// MissingKeysError 只公开变量名称，不包含配置值。
type MissingKeysError struct {
	Keys []string `json:"missingKeys"`
}

func (e *MissingKeysError) Error() string {
	return ErrMissingKeys.Error() + ": " + strings.Join(e.Keys, ", ")
}
func (e *MissingKeysError) Unwrap() error { return ErrMissingKeys }

type EmployeeUnauthorizedKeysError struct {
	EmployeeID string   `json:"employeeId"`
	Keys       []string `json:"unauthorizedKeys"`
}

func (e *EmployeeUnauthorizedKeysError) Error() string {
	return ErrMissingKeys.Error() + " (employee_unauthorized:" + e.EmployeeID + "): " + strings.Join(e.Keys, ", ")
}
func (e *EmployeeUnauthorizedKeysError) Unwrap() error { return ErrMissingKeys }
