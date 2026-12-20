// Package platformcli 提供控制面统一平台 CLI（skymythos）的短期令牌签发与内部 HTTP 网关入口。
package platformcli

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

const (
	// BasePath 是控制面内部平台 CLI 路由的挂载前缀。
	BasePath = "/internal/v1/platform-cli"
	// ScopeTask 表示令牌绑定到经典 Workflow Task 执行上下文。
	ScopeTask = "task"
	// ScopeManagedRun 表示令牌绑定到托管 E2B（Employee / Autopilot / Managed Task）执行上下文。
	ScopeManagedRun = "managed_run"
)

var (
	// ErrInvalidConfig 表示 Signer 或 Handler 的装配配置缺失或不合法。
	ErrInvalidConfig = errors.New("invalid platform CLI configuration")
	// ErrInvalidToken 表示平台 CLI Bearer 令牌缺失、格式错误、签名不匹配或已过期。
	ErrInvalidToken = errors.New("invalid platform CLI token")
)

// Claims 描述绑定到单次平台执行的短期 CLI 授权声明，不在沙箱内保存任何长期凭据。
type Claims struct {
	SubjectID           string                   `json:"subjectId"`
	OrganizationID      string                   `json:"organizationId,omitempty"`
	WorkspaceID         string                   `json:"workspaceId"`
	ScopeKind           string                   `json:"scopeKind"`
	ExecutionID         string                   `json:"executionId"`
	AgentID             string                   `json:"agentId,omitempty"`
	AudienceKind        string                   `json:"audienceKind,omitempty"`
	AudienceID          string                   `json:"audienceId,omitempty"`
	MemoryScopeKind     string                   `json:"memoryScopeKind,omitempty"`
	MemorySharedOwner   string                   `json:"memorySharedOwner,omitempty"`
	IsExternalIM        bool                     `json:"isExternalIm,omitempty"`
	IsMultiUserSession  bool                     `json:"isMultiUserSession,omitempty"`
	DisablePersonalMem  bool                     `json:"disablePersonalMem,omitempty"`
	RuntimeGeneration   int                      `json:"runtimeGeneration,omitempty"`
	ExecutionGeneration uint64                   `json:"executionGeneration,omitempty"`
	ProjectID           string                   `json:"projectId,omitempty"`
	KnowledgePolicyID   string                   `json:"knowledgePolicyId,omitempty"`
	KnowledgeBaseIDs    []string                 `json:"knowledgeBaseIds,omitempty"`
	QualityPolicy       *knowledge.QualityPolicy `json:"qualityPolicy,omitempty"`
	ExpiresAt           int64                    `json:"expiresAt"`
}

// Signer 使用平台密钥签发并校验绑定到单次执行的短期 HMAC-SHA256 令牌。
type Signer struct {
	key []byte
	now func() time.Time
}

// NewSigner 构造平台 CLI 短期令牌签名器；密钥长度至少需要 32 字节。
func NewSigner(key []byte) (*Signer, error) {
	if len(key) < 32 {
		return nil, ErrInvalidConfig
	}
	return &Signer{key: append([]byte(nil), key...), now: time.Now}, nil
}

// Sign 按给定有效期签发平台 CLI 访问令牌。
func (s *Signer) Sign(claims Claims, ttl time.Duration) (string, error) {
	if s == nil || len(s.key) < 32 || ttl <= 0 || !validClaimsShape(claims) {
		return "", ErrInvalidConfig
	}
	claims.ExpiresAt = s.now().UTC().Add(ttl).Unix()
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Verify 校验令牌签名、结构完整性与过期时间。
func (s *Signer) Verify(token string) (Claims, error) {
	if s == nil || len(s.key) < 32 {
		return Claims{}, ErrInvalidToken
	}
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 2 {
		return Claims{}, ErrInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write(payload)
	if subtle.ConstantTimeCompare(sig, mac.Sum(nil)) != 1 {
		return Claims{}, ErrInvalidToken
	}
	var claims Claims
	if json.Unmarshal(payload, &claims) != nil || !validClaimsShape(claims) || claims.ExpiresAt < s.now().UTC().Unix() {
		return Claims{}, ErrInvalidToken
	}
	return claims, nil
}

func validClaimsShape(c Claims) bool {
	if strings.TrimSpace(c.SubjectID) == "" || strings.TrimSpace(c.WorkspaceID) == "" || strings.TrimSpace(c.ExecutionID) == "" {
		return false
	}
	return c.ScopeKind == ScopeTask || c.ScopeKind == ScopeManagedRun
}
