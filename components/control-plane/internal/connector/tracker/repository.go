package trackerconnector

import (
	"context"
	"time"
)

// encryptedCredential 是凭据在持久化层的形态：Ciphertext 为 AES-256-GCM
// 密文（带 bound-v1 定义指纹前缀），WrappedDEK 为 KeyProvider 包裹的 DEK。
// 它只在 repository 与 registry 之间传递，绝不序列化到 API 响应。
type (
	EncryptedCredential    = encryptedCredential
	OAuthConfigRecord      = oauthConfigRecord
	OAuthTransactionRecord = oauthTransactionRecord
	OAuthGrantRecord       = oauthGrantRecord
)

type encryptedCredential struct {
	UserID      string
	ConnectorID string
	Ciphertext  string
	WrappedDEK  string
	KeyVersion  string
	Configured  bool
	Revision    uint64
	UpdatedAt   time.Time
}

// oauthConfigRecord 是 Jira OAuth app 部署级配置的持久化形态：client secret 与
// 其他用户秘密一样以 AES-256-GCM 加密，WrappedDEK 由 KeyProvider 包裹；
// AAD 绑定 connectorID。它只在 repository 与 registry 之间传递。
type oauthConfigRecord struct {
	ConnectorID            string
	ClientID               string
	ClientSecretCiphertext string
	WrappedDEK             string
	KeyVersion             string
	Revision               uint64
	UpdatedAt              time.Time
}

// oauthTransactionRecord 是一次 OAuth 授权事务：state 只保存 SHA-256 哈希，
// PKCE verifier 加密保存，10 分钟 TTL，一次性消费。
type oauthTransactionRecord struct {
	StateHash          string
	ConnectorID        string
	UserID             string
	WorkspaceID        string
	VerifierCiphertext string
	VerifierWrappedDEK string
	VerifierKeyVersion string
	ReturnTo           string
	RedirectURI        string
	ExpiresAt          time.Time
	CreatedAt          time.Time
}

// oauthGrantRecord 是一个用户在一个工作区对 Jira connector 的授权：token 集合
// （access/refresh token 等）JSON 后加密，AAD 绑定 (userID, connectorID, revision)。
type oauthGrantRecord struct {
	ConnectorID string
	UserID      string
	WorkspaceID string
	Ciphertext  string
	WrappedDEK  string
	KeyVersion  string
	CloudID     string
	AccountID   string
	Scopes      string
	ExpiresAt   time.Time
	UpdatedAt   time.Time
	Revision    uint64
}

// Repository 持久化部署级 connector 定义、按 (userID, connectorID) 归档的
// 加密凭据历史，以及 Jira OAuth app 配置、授权事务与每用户授权。实现必须保证：
//   - SaveConnector/SaveCredential/DeleteCredential/SaveOAuthConfig/SaveOAuthGrant/
//     DeleteOAuthGrant 的 expected revision CAS 语义，冲突返回 ErrRevisionConflict；
//   - GetCredential 在 revision=0 时返回当前凭据，在指定 revision 时只返回
//     该历史版本且删除之后的版本不可读取；
//   - 已删除凭据以 Configured=false 的墓碑保留，供审计与继续 CAS；
//   - TakeOAuthTransaction 原子删除并返回一次性事务，不存在返回 ErrNotFound；
//   - 查询不到 OAuth 配置/授权时返回 ErrNotFound，不返回空记录。
type Repository interface {
	ListConnectors(context.Context) ([]Connector, error)
	GetConnector(context.Context, string) (Connector, error)
	SaveConnector(context.Context, Connector, uint64) (Connector, error)
	ListCredentials(context.Context, string) ([]encryptedCredential, error)
	GetCredential(context.Context, string, string, uint64) (encryptedCredential, error)
	SaveCredential(context.Context, encryptedCredential, uint64) (encryptedCredential, error)
	DeleteCredential(context.Context, string, string, uint64, time.Time) (encryptedCredential, error)
	SaveOAuthConfig(context.Context, oauthConfigRecord, uint64) (oauthConfigRecord, error)
	GetOAuthConfig(context.Context, string) (oauthConfigRecord, error)
	SaveOAuthTransaction(context.Context, oauthTransactionRecord) error
	TakeOAuthTransaction(context.Context, string) (oauthTransactionRecord, error)
	ListOAuthGrants(context.Context, string) ([]oauthGrantRecord, error)
	GetOAuthGrant(context.Context, string, string, string) (oauthGrantRecord, error)
	SaveOAuthGrant(context.Context, oauthGrantRecord, uint64) (oauthGrantRecord, error)
	DeleteOAuthGrant(context.Context, string, string, string, uint64) error
}
