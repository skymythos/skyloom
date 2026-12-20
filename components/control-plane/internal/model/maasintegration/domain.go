// Package maasintegration 对账部署方明确选择的 MaaS 身份和凭据。
package maasintegration

import (
	"context"
	"errors"
	"time"
)

var (
	ErrForbidden   = errors.New("MaaS integration operation is forbidden")
	ErrInvalid     = errors.New("invalid MaaS integration configuration or request")
	ErrConflict    = errors.New("MaaS integration revision or credential conflict")
	ErrUnavailable = errors.New("MaaS integration dependency is unavailable")
)

const GatewayID = "managed-maas"

// PlatformStatus 返回部署和持久选择状态，不含凭据。
// Ready 表示专属项目凭据已交付，模型仍需管理员配置。
type PlatformStatus struct {
	DeploymentAvailable bool   `json:"deploymentAvailable"`
	Selected            bool   `json:"selected"`
	Ready               bool   `json:"ready"`
	ConsoleURL          string `json:"consoleUrl"`
	GatewayID           string `json:"gatewayId"`
	Revision            uint64 `json:"revision"`
	Error               string `json:"error,omitempty"`
}

// AccountStatus 区分未选择、准备中、交付失败、人工冲突和停用状态。
type AccountStatus struct {
	Selected   bool       `json:"selected"`
	State      string     `json:"state"`
	ConsoleURL string     `json:"consoleUrl"`
	GatewayID  string     `json:"gatewayId"`
	Error      string     `json:"error,omitempty"`
	UpdatedAt  *time.Time `json:"updatedAt,omitempty"`
}

// SelectRequest 以 CAS 版本授权当前部署配置，初始版本为零。
type SelectRequest struct {
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type selection struct {
	Selected           bool
	Ready              bool
	Revision           uint64
	Binding            string
	CredentialRevision uint64
	Error              string
}

type account struct {
	UserID             string
	State              string
	CredentialRevision uint64
	RemoteKeyID        string
	Generation         int64
	Error              string
	UpdatedAt          time.Time
}

type store interface {
	LoadSelection(context.Context) (selection, error)
	Select(context.Context, string, uint64) (selection, error)
	SavePlatform(context.Context, bool, uint64, string) error
	LoadAccount(context.Context, string) (account, error)
	SaveAccount(context.Context, account) error
	WithLock(context.Context, string, func(context.Context) error) error
}
