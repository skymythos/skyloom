package gateway

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

const (
	scopedLeaseVersion     = "v2"
	restrictedLeaseVersion = "v3"
	managedLeaseVersion    = "v4"
	callerLeaseVersion     = "v5"
	maxLeaseTokenBytes     = 16 << 10
)

type scopedLeaseClaims struct {
	ID      string                      `json:"id"`
	Exp     int64                       `json:"exp"`
	Tools   []string                    `json:"tools"`
	Denied  []string                    `json:"denied,omitempty"`
	Managed *api.ManagedToolScope       `json:"managed,omitempty"`
	Caller  *api.VerifiedCallerIdentity `json:"caller,omitempty"`
}

type leaseToolScope struct {
	allowed []string
	denied  []string
	managed *api.ManagedToolScope
	caller  *api.VerifiedCallerIdentity
}

func bindingLeaseScope(request api.BindingRequest) leaseToolScope {
	return leaseToolScope{allowed: request.ScopedAllowedTools, denied: request.ScopedDeniedTools, managed: request.ManagedScope, caller: request.CallerIdentity}
}

func (s leaseToolScope) allows(tool string) bool {
	if !allows(s.allowed, tool) || slices.Contains(s.denied, tool) {
		return false
	}
	if s.managed == nil {
		return true
	}
	policy := s.managed.Policy(tool)
	return policy == "allow" || policy == "ask"
}

func (s leaseToolScope) matchesWorkspace(workspaceID string) bool {
	if s.managed != nil && s.managed.WorkspaceID != workspaceID {
		return false
	}
	if s.caller != nil && s.caller.WorkspaceID != "" && s.caller.WorkspaceID != workspaceID {
		return false
	}
	return true
}

func (s leaseToolScope) equal(other leaseToolScope) bool {
	return (s.allowed == nil) == (other.allowed == nil) && slices.Equal(s.allowed, other.allowed) &&
		slices.Equal(s.denied, other.denied) && equalManagedScopes(s.managed, other.managed) &&
		equalCallerIdentities(s.caller, other.caller)
}

func equalCallerIdentities(a, b *api.VerifiedCallerIdentity) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func equalManagedScopes(a, b *api.ManagedToolScope) bool {
	if a == nil || b == nil {
		return a == b
	}
	if (a.GroupRuntimeScope == nil) != (b.GroupRuntimeScope == nil) {
		return false
	}
	if a.GroupRuntimeScope != nil && !a.GroupRuntimeScope.Equal(*b.GroupRuntimeScope) {
		return false
	}
	if !equalCallerIdentities(a.CallerIdentity, b.CallerIdentity) {
		return false
	}
	return a.WorkspaceID == b.WorkspaceID && a.SessionID == b.SessionID && a.ServerName == b.ServerName &&
		a.DefaultPolicy == b.DefaultPolicy && maps.Equal(a.ToolPolicies, b.ToolPolicies)
}

// issue 签发仅供一个绑定使用的 24 小时访问凭据；每次请求仍读取当前策略和授权。
// token 不含上游配置或密钥，URL 中只有无敏感信息的 connectionId。
func (s *Service) issue(id string) string {
	payload := id + "." + strconv.FormatInt(s.config.Now().Add(24*time.Hour).Unix(), 10)
	mac := hmac.New(sha256.New, s.config.SigningKey)
	_, _ = mac.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// issueScoped 为附带工具范围的绑定签发短期凭据；无额外范围时沿用 v1 格式。
func (s *Service) issueScoped(id string, scope leaseToolScope) (string, error) {
	if scope.allowed == nil && len(scope.denied) == 0 && scope.managed == nil && scope.caller == nil {
		return s.issue(id), nil
	}
	version := scopedLeaseVersion
	switch {
	case scope.managed != nil:
		version = managedLeaseVersion
	case scope.caller != nil:
		version = callerLeaseVersion
	case len(scope.denied) > 0:
		version = restrictedLeaseVersion
	}
	var callerClaim *api.VerifiedCallerIdentity
	if scope.managed == nil {
		callerClaim = scope.caller
	}
	raw, err := json.Marshal(scopedLeaseClaims{
		ID:      id,
		Exp:     s.config.Now().Add(24 * time.Hour).Unix(),
		Tools:   normalizeScopedTools(scope.allowed),
		Denied:  normalizeScopedTools(scope.denied),
		Managed: scope.managed,
		Caller:  callerClaim,
	})
	if err != nil {
		return "", ErrInvalid
	}
	payload := version + "." + base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, s.config.SigningKey)
	_, _ = mac.Write([]byte(payload))
	token := payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if len(token) > maxLeaseTokenBytes {
		return "", ErrInvalid
	}
	return token, nil
}

func (s *Service) verify(id, authorization string) bool {
	_, ok := s.verifyLease(id, authorization)
	return ok
}

func (s *Service) verifyLease(id, authorization string) (leaseToolScope, bool) {
	value, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok || len(value) > maxLeaseTokenBytes {
		return leaseToolScope{}, false
	}
	version, _, _ := strings.Cut(value, ".")
	switch version {
	case scopedLeaseVersion, restrictedLeaseVersion, managedLeaseVersion, callerLeaseVersion:
		return s.verifyScopedLease(id, value)
	default:
		return leaseToolScope{}, s.verifyUnscopedLease(id, value)
	}
}

func (s *Service) verifyUnscopedLease(id, value string) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] != id {
		return false
	}
	expires, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || !s.config.Now().Before(time.Unix(expires, 0)) {
		return false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, s.config.SigningKey)
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return false
	}
	return true
}

func (s *Service) verifyScopedLease(id, value string) (leaseToolScope, bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[1] == "" || parts[2] == "" {
		return leaseToolScope{}, false
	}
	if !s.verifyScopedLeaseSignature(parts[0]+"."+parts[1], parts[2]) {
		return leaseToolScope{}, false
	}
	claims, ok := s.decodeScopedLeaseClaims(id, parts[1])
	if !ok || !validScopedLeaseClaims(parts[0], claims) {
		return leaseToolScope{}, false
	}
	return leaseToolScope{allowed: normalizeScopedTools(claims.Tools), denied: normalizeScopedTools(claims.Denied), managed: claims.Managed, caller: claims.Caller}, true
}

func validScopedLeaseClaims(version string, claims scopedLeaseClaims) bool {
	switch version {
	case scopedLeaseVersion:
		return claims.Tools != nil && len(claims.Denied) == 0 && claims.Managed == nil && claims.Caller == nil
	case restrictedLeaseVersion:
		return len(claims.Denied) != 0 && claims.Managed == nil && claims.Caller == nil
	case managedLeaseVersion:
		return claims.Managed != nil && claims.Managed.Valid() && claims.Caller == nil
	case callerLeaseVersion:
		return claims.Caller != nil && claims.Caller.Valid() && claims.Managed == nil
	default:
		return false
	}
}

func (s *Service) verifyScopedLeaseSignature(payload, sigB64 string) bool {
	signature, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, s.config.SigningKey)
	_, _ = mac.Write([]byte(payload))
	return hmac.Equal(signature, mac.Sum(nil))
}

func (s *Service) decodeScopedLeaseClaims(id, claimsB64 string) (scopedLeaseClaims, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(claimsB64)
	if err != nil {
		return scopedLeaseClaims{}, false
	}
	var claims scopedLeaseClaims
	if json.Unmarshal(raw, &claims) != nil || claims.ID != id || !s.config.Now().Before(time.Unix(claims.Exp, 0)) {
		return scopedLeaseClaims{}, false
	}
	if (claims.Tools != nil && !validPersonalTools(claims.Tools)) || (claims.Denied != nil && !validPersonalTools(claims.Denied)) {
		return scopedLeaseClaims{}, false
	}
	return claims, true
}

func normalizeScopedTools(tools []string) []string {
	if tools == nil {
		return nil
	}
	out := make([]string, len(tools))
	copy(out, tools)
	slices.Sort(out)
	return slices.Compact(out)
}
