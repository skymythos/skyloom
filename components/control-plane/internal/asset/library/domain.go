// Package assetlibrary owns the stable identity and authority lifecycle
// shared by Flow, WorkNode, Skill, MCP, and Agent Marketplace assets.
package assetlibrary

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

var (
	ErrInvalid           = errors.New("invalid Marketplace asset request")
	ErrInvalidAgentCard  = errors.New("invalid A2A Agent Card")
	ErrForbidden         = errors.New("Marketplace asset operation forbidden")
	ErrNotFound          = errors.New("Marketplace asset not found")
	ErrRevisionConflict  = errors.New("Marketplace asset revision conflict")
	ErrStaleScope        = errors.New("Marketplace asset authority moved to another scope")
	ErrInvalidTransition = errors.New("invalid Marketplace asset scope transition")
	ErrVersionExists     = errors.New("Marketplace asset version already exists")
	ErrNameExists        = errors.New("Marketplace asset name already exists for this kind")
)

var (
	namePattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	semverPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
)

type Kind string

const (
	KindFlow     Kind = "flow"
	KindWorkNode Kind = "worknode"
	KindSkill    Kind = "skill"
	KindMCP      Kind = "mcp"
	KindAgent    Kind = "agent"
	// KindCLI 是命令行工具包。它和 Skill 一样是按摘要下载的 ZIP 包。
	KindCLI Kind = "cli"
)

type Scope string

const (
	ScopeWorkspace Scope = "workspace"
	ScopePublic    Scope = "public"
)

type Status string

const (
	StatusActive      Status = "active"
	StatusUnpublished Status = "unpublished"
	StatusDeleted     Status = "deleted"
)

type Draft struct {
	Content   json.RawMessage `json:"content"`
	Revision  uint64          `json:"revision"`
	UpdatedBy string          `json:"updatedBy"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

type Release struct {
	ID          string          `json:"id"`
	AssetID     string          `json:"assetId"`
	Version     string          `json:"version"`
	Scope       Scope           `json:"scope"`
	WorkspaceID string          `json:"workspaceId,omitempty"`
	Content     json.RawMessage `json:"content"`
	Digest      string          `json:"digest"`
	Notes       string          `json:"notes"`
	PublishedBy string          `json:"publishedBy"`
	PublishedAt time.Time       `json:"publishedAt"`
}

type Asset struct {
	ID                     string    `json:"id"`
	Kind                   Kind      `json:"kind"`
	Name                   string    `json:"name"`
	DisplayName            string    `json:"displayName"`
	Scope                  Scope     `json:"scope"`
	Status                 Status    `json:"status"`
	AuthorUserID           string    `json:"authorUserId"`
	OriginWorkspaceID      string    `json:"originWorkspaceId,omitempty"`
	MaintenanceWorkspaceID string    `json:"maintenanceWorkspaceId,omitempty"`
	MaintainerUserIDs      []string  `json:"maintainerUserIds"`
	Draft                  *Draft    `json:"draft,omitempty"`
	Releases               []Release `json:"releases"`
	LatestVersion          string    `json:"latestVersion,omitempty"`
	TagRevision            uint64    `json:"tagRevision"`
	Revision               uint64    `json:"revision"`
	HasDraftChanges        bool      `json:"hasDraftChanges"`
	CreatedAt              time.Time `json:"createdAt"`
	UpdatedAt              time.Time `json:"updatedAt"`
	UpdatedBy              string    `json:"updatedBy"`
	// RegistryCapabilityID 指向此只读投影的能力注册表记录。
	RegistryCapabilityID string `json:"registryCapabilityId,omitempty"`
	// Builtin 表示由启动时的可信目录提供，不接受用户维护操作。
	Builtin bool `json:"builtin,omitempty"`
}

func (a *Asset) refreshDraftProjection() {
	if a.Draft != nil {
		a.UpdatedBy = a.Draft.UpdatedBy
	}
	a.HasDraftChanges = false
	if a.Draft == nil || a.LatestVersion == "" {
		return
	}
	for _, release := range a.Releases {
		if release.Version == a.LatestVersion {
			a.HasDraftChanges = !currentContentEqual(a.Kind, a.Draft.Content, release.Content)
			return
		}
	}
}

func jsonBytesEqual(left, right []byte) bool {
	var leftValue, rightValue any
	if json.Unmarshal(left, &leftValue) != nil || json.Unmarshal(right, &rightValue) != nil {
		return false
	}
	leftNormalized, _ := json.Marshal(leftValue)
	rightNormalized, _ := json.Marshal(rightValue)
	return slices.Equal(leftNormalized, rightNormalized)
}

func (a Asset) clone() Asset {
	a.MaintainerUserIDs = append([]string(nil), a.MaintainerUserIDs...)
	a.Releases = append([]Release(nil), a.Releases...)
	for index := range a.Releases {
		a.Releases[index].Content = append(json.RawMessage(nil), a.Releases[index].Content...)
	}
	if a.Draft != nil {
		draft := *a.Draft
		draft.Content = append(json.RawMessage(nil), draft.Content...)
		a.Draft = &draft
		a.UpdatedBy = draft.UpdatedBy
	}
	return a
}

func validKind(value Kind) bool {
	return value == KindFlow || value == KindWorkNode || value == KindSkill || value == KindMCP || value == KindAgent || value == KindCLI
}

// contentValidators 按类型检查归一化后的内容。没有列出的类型只要求是 JSON。
// MCP 地址按平台规则检查，所以校验函数都接收规则；其他类型忽略它。
var contentValidators = map[Kind]func(json.RawMessage, mcpendpoint.Policy) error{
	KindAgent: func(raw json.RawMessage, _ mcpendpoint.Policy) error { _, err := ParseAgentContent(raw); return err },
	KindMCP:   validateMCPContent,
	KindSkill: ignorePolicy(validatePackageContent),
	KindCLI:   ignorePolicy(validatePackageContent),
}

func ignorePolicy(validate func(json.RawMessage) error) func(json.RawMessage, mcpendpoint.Policy) error {
	return func(raw json.RawMessage, _ mcpendpoint.Policy) error { return validate(raw) }
}

// Valid 判断资产范围是否属于当前 Marketplace 合同。
func (value Scope) Valid() bool {
	return value == ScopeWorkspace || value == ScopePublic
}

func nextScope(current, target Scope) bool {
	return current == ScopeWorkspace && target == ScopePublic
}

func normalizeContent(kind Kind, content []byte, policy mcpendpoint.Policy) (json.RawMessage, string, error) {
	if len(content) == 0 || len(content) > 2<<20 || !json.Valid(content) {
		return nil, "", ErrInvalid
	}
	var value any
	if err := json.Unmarshal(content, &value); err != nil {
		return nil, "", ErrInvalid
	}
	normalized, err := json.Marshal(value)
	if err != nil {
		return nil, "", ErrInvalid
	}
	if validate := contentValidators[kind]; validate != nil {
		if err = validate(normalized, policy); err != nil {
			return nil, "", err
		}
	}
	return normalized, contentDigest(kind, normalized), nil
}

// contentDigest 返回发布摘要。Skill 和 CLI 的摘要是包 ZIP 的 SHA-256，其他类型是归一化内容的 SHA-256。
func contentDigest(kind Kind, normalized json.RawMessage) string {
	if packageKinds[kind] {
		return packageDigest(normalized)
	}
	digest := sha256.Sum256(normalized)
	return hex.EncodeToString(digest[:])
}

func (a Asset) hasVersion(version string) bool {
	return slices.ContainsFunc(a.Releases, func(release Release) bool { return release.Version == version })
}

func trimCreate(request CreateRequest) CreateRequest {
	request.Name = strings.TrimSpace(strings.ToLower(request.Name))
	request.DisplayName = strings.TrimSpace(request.DisplayName)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	return request
}
