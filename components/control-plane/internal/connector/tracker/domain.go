// Package trackerconnector 实现 tracker Connector 的部署级站点定义、每用户
// 加密凭据/授权与只读 Issue 查询。支持的 provider：Linear（个人 API key）与
// Jira Cloud（部署级 OAuth 2.0 3LO app + 每用户授权，不收集个人 API token）。
// 它不负责 HTTP 传输、启动装配、事件入口或 Console 集成；这些能力由 P4b/P5b
// 在各自分层中接入。
//
// 安全边界：token 只在进程内解密并直接发往已配置的 provider API，接口从不
// 回传明文；持久化的是 AES-256-GCM 密文，DEK 由 llmgateway.KeyProvider 包裹，
// Linear 凭据的 AAD 绑定 (userID, connectorID, revision) 与 connector 定义指纹，
// Jira OAuth 配置/授权分别绑定 connectorID 与 (userID, connectorID, revision)。
package trackerconnector

import (
	"errors"
	"time"
)

var (
	// ErrInvalid 表示调用方提交的 connector 定义、Issue URL 或凭据格式不合法；
	// HTTP 层通常映射为 400，且不会产生副作用。
	ErrInvalid = errors.New("invalid tracker connector")
	// ErrForbidden 表示当前请求身份无权执行该操作（例如非 system admin 修改
	// 部署级定义），HTTP 层通常映射为 403。
	ErrForbidden = errors.New("tracker connector operation is forbidden")
	// ErrNotFound 表示部署级 connector 不存在或已被禁用，HTTP 层映射为 404。
	ErrNotFound = errors.New("tracker connector not found")
	// ErrRevisionConflict 表示 CAS 的期望 revision 已过期（并发修改或删除已
	// 发生），调用方应重新读取最新状态后重试。
	ErrRevisionConflict = errors.New("tracker connector revision conflict")
	// ErrSecretUnavailable 表示当前用户没有已配置的凭据，或密文无法在当前
	// connector 定义、用户与 revision 下解密；调用方应提示重新配置或重新授权。
	ErrSecretUnavailable = errors.New("tracker credential is unavailable")
	// ErrRemoteUnauthorized 表示 tracker provider 以 HTTP 401/403 拒绝了凭据；
	// 调用方应提示重新授权而不是重试。
	ErrRemoteUnauthorized = errors.New("tracker credential was rejected by the remote service")
	// ErrRemoteUnavailable 表示远端不可达、返回非预期状态/响应体或 GraphQL 错误；
	// 这是可重试的基础设施或协议故障。
	ErrRemoteUnavailable = errors.New("tracker remote service is unavailable")
	// ErrRemoteIssueNotFound 表示 provider 正常处理了请求但目标 Issue 不存在，
	// 与连接失败区分开，HTTP 层可映射为 404 或让用户检查 Issue URL。
	ErrRemoteIssueNotFound = errors.New("tracker remote issue was not found")
	// ErrUnavailable 表示部署级依赖尚未配置或不可用：Jira OAuth app 配置、
	// OAuth redirect URI、KeyProvider 或 provider 适配器缺失。它与用户凭据无关，
	// HTTP 层通常映射为 503。
	ErrUnavailable = errors.New("tracker connector is unavailable")
)

// Provider 标识 tracker provider。每个 provider 实现 ProviderAdapter 并注册到
// providerFactories；业务层只依赖接口与 provider 标识。
type Provider string

const (
	// ProviderLinear 是 Linear（GraphQL，个人 API key）的 provider 标识。
	ProviderLinear Provider = "linear"
	// ProviderJira 是 Jira Cloud（REST v3，部署级 OAuth 2.0 3LO app +
	// 每用户授权）的 provider 标识。个人 API token 不进入本系统。
	ProviderJira Provider = "jira"
)

// Connector 是部署级 tracker 站点定义，由 system admin 维护，不含任何用户
// 秘密。Revision 每次保存递增，用于管理员并发覆盖保护与凭据绑定判断。
type Connector struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Provider   Provider `json:"provider"`
	BaseURL    string   `json:"baseUrl"`
	APIBaseURL string   `json:"apiBaseUrl"`
	Enabled    bool     `json:"enabled"`
	Revision   uint64   `json:"revision"`
}

// AvailableConnector 是登录用户可见的 connector 投影，只包含 enabled 的站点。
type AvailableConnector struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Provider   Provider `json:"provider"`
	BaseURL    string   `json:"baseUrl"`
	APIBaseURL string   `json:"apiBaseUrl"`
	Enabled    bool     `json:"enabled"`
	Revision   uint64   `json:"revision"`
}

// SaveRequest 是管理员保存部署级定义的输入；ExpectedRevision=0 表示新建，
// 否则必须等于当前 revision。
type SaveRequest struct {
	Connector        Connector `json:"connector"`
	ExpectedRevision uint64    `json:"expectedRevision"`
}

// CredentialStatus 是个人凭据的状态投影，绝不包含密文或明文。当 connector
// 的 provider/BaseURL/APIBaseURL 在凭据写入后发生变化时，
// NeedsReauthorization=true 且 Configured=false，用户必须重新提交 token。
type CredentialStatus struct {
	NeedsReauthorization bool       `json:"needsReauthorization,omitempty"`
	ConnectorID          string     `json:"connectorId"`
	Configured           bool       `json:"configured"`
	Revision             uint64     `json:"revision"`
	UpdatedAt            *time.Time `json:"updatedAt,omitempty"`
}

// SetCredentialRequest 写入或轮换当前用户的 tracker token；ExpectedRevision
// 必须等于该用户在该 connector 上的当前 revision（0 表示首次配置）。
type SetCredentialRequest struct {
	ConnectorID      string `json:"connectorId"`
	Token            string `json:"token"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// DeleteCredentialRequest 删除当前用户的 tracker token（CAS）。
type DeleteCredentialRequest struct {
	ConnectorID      string `json:"connectorId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// Selection 是可持久化到 Task 的非秘密选择快照：记录 connector、凭据与
// 站点地址的 revision，使后续解析能判断定义是否已变化并拒绝静默降级。
type Selection struct {
	ConnectorID        string   `json:"connectorId"`
	ConnectorRevision  uint64   `json:"connectorRevision"`
	CredentialRevision uint64   `json:"credentialRevision"`
	Provider           Provider `json:"provider"`
	BaseURL            string   `json:"baseUrl"`
	APIBaseURL         string   `json:"apiBaseUrl"`
	// CloudID 是 Jira 3LO 授权发现的 Atlassian cloud id；Linear 为空且不参与
	// JSON 输出前的行为（omitempty 保证旧快照字节不变）。
	CloudID string `json:"cloudId,omitempty"`
}

// ResolvedCredential 是 provider 适配器可用的已解密凭据；Secret 永远不参与
// JSON 序列化，也不会被日志或 API 投影写出。
type ResolvedCredential struct {
	Selection
	Secret string `json:"-"`
}

// RemoteIssue 是从 provider 拉取的只读 Issue 元数据；Description 保留原样
// 供后续需求快照使用。WebURL 优先使用 provider 返回值，返回值不是合法
// HTTPS URL 时回退到调用方传入的 canonical URL。
type RemoteIssue struct {
	ConnectorID string   `json:"connectorId"`
	Provider    Provider `json:"provider"`
	Repository  string   `json:"repository"`
	Key         string   `json:"key"`
	Title       string   `json:"title"`
	WebURL      string   `json:"webUrl"`
	State       string   `json:"state"`
	Description string   `json:"description,omitempty"`
}
