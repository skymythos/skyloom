// Package notificationconnection 管理可复用的外发通知连接及其版本与授权。
package notificationconnection

import (
	"context"
	"errors"
	"slices"
	"time"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrInvalid       = errors.New("invalid notification connection")
	ErrForbidden     = errors.New("notification connection forbidden")
	ErrNotFound      = errors.New("notification connection not found")
	ErrConflict      = errors.New("notification connection revision conflict")
	ErrUnavailable   = errors.New("notification connection unavailable")
	ErrAuthorization = errors.New("notification OAuth authorization required")
)

// Connection 是连接管理配置；URL 只接受写入，查询与运行快照不包含地址或鉴权秘密。
type Connection struct {
	ID                     string    `json:"id"`
	Name                   string    `json:"name"`
	Scope                  string    `json:"scope"`
	WorkspaceID            string    `json:"workspaceId,omitempty"`
	AllowedWorkspaces      []string  `json:"allowedWorkspaces"`
	AllWorkspaces          bool      `json:"allWorkspaces"`
	URL                    string    `json:"url"`
	URLConfigured          bool      `json:"urlConfigured"`
	AuthType               string    `json:"authType"`
	HeaderName             string    `json:"headerName,omitempty"`
	Username               string    `json:"username,omitempty"`
	ResponseType           string    `json:"responseType"`
	OAuthConnectorID       string    `json:"oauthConnectorId,omitempty"`
	OAuthConnectorRevision uint64    `json:"oauthConnectorRevision"`
	MessageFormat          string    `json:"messageFormat"`
	MessageTemplate        string    `json:"messageTemplate,omitempty"`
	ReceiverID             string    `json:"receiverId,omitempty"`
	AllowedFields          []string  `json:"allowedFields"`
	Enabled                bool      `json:"enabled"`
	Revision               uint64    `json:"revision"`
	SecretConfigured       bool      `json:"secretConfigured"`
	CreatedBy              string    `json:"createdBy"`
	CreatedAt              time.Time `json:"createdAt"`
	UpdatedBy              string    `json:"updatedBy"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

// Option 只提供流程选择连接需要的信息，不暴露目标地址和签名密钥。
type Option struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Scope         string   `json:"scope"`
	AllowedFields []string `json:"allowedFields"`
	Revision      uint64   `json:"revision"`
}

type SaveRequest struct {
	Connection       Connection `json:"connection"`
	Secret           *string    `json:"secret,omitempty"`
	ExpectedRevision uint64     `json:"expectedRevision"`
}

// Cipher 使用平台密钥设施，并通过附加认证数据绑定连接、作用域与版本。
type Cipher interface {
	Version() string
	Wrap(context.Context, []byte, []byte) (string, error)
	Unwrap(context.Context, string, string, []byte) ([]byte, error)
}

type Record struct {
	Connection
	Ciphertext string `json:"-"`
	KeyVersion string `json:"-"`
}

// Repository 原子保存不可变版本与当前头；期望版本不符返回 ErrConflict。
type Repository interface {
	Get(context.Context, string, uint64) (Record, error)
	List(context.Context) ([]Record, error)
	Save(context.Context, Record, uint64) (Record, error)
}

type Service struct {
	Store  Repository
	Cipher Cipher
	OAuth  customconnector.Service
}

func canManage(p iam.Principal, c Connection) bool {
	if p.SubjectID == "" || p.IsService() {
		return false
	}
	if c.Scope == "platform" {
		return p.HasRole(iam.RoleSystemAdmin)
	}
	return c.Scope == "workspace" && p.CanWriteWorkspace(c.WorkspaceID)
}

func canUse(p iam.Principal, workspace string, c Connection) bool {
	if workspace == "" || p.SubjectID == "" || p.IsService() || !p.CanAccessWorkspace(workspace) || !c.Enabled {
		return false
	}
	if c.Scope == "workspace" {
		return c.WorkspaceID == workspace
	}
	if c.Scope != "platform" {
		return false
	}
	return c.AllWorkspaces || slices.Contains(c.AllowedWorkspaces, workspace)
}
