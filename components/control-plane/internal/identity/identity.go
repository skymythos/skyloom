// Package identity provides the trusted request identity boundary used by the
// control plane. Resource authorization belongs to the services consuming the
// Principal; this package only establishes who made the request.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type Role string

const (
	RoleSystemAdmin        Role = "system_admin"
	RolePlatformAdmin      Role = "platform_admin"
	RolePlatformOperations Role = "platform_operations"
	RolePlatformMember     Role = "platform_member"
	// RoleWorkspaceAdmin grants administration only when the principal is also
	// assigned to the target Workspace. Services must still call
	// CanAccessWorkspace for resource-scoped authorization.
	RoleWorkspaceAdmin  Role = "workspace_admin"
	RoleWorkspaceMember Role = "workspace_member"
)

type Principal struct {
	SubjectID               string
	Email                   string
	DisplayName             string
	Status                  UserStatus
	Kind                    UserKind
	PlatformRole            PlatformRole
	PlatformRoleIDs         []string
	WorkspaceRoleIDs        map[string][]string
	Roles                   []Role
	WorkspaceIDs            []string
	Memberships             []Membership
	Organizations           []Organization
	OrganizationMemberships []OrganizationMembership
}

// CanOperatePlatform grants the shared operational surface to Admin and
// Operations. system_admin remains an internal bootstrap/compatibility marker
// and is intentionally not a persisted product role.
func (principal Principal) CanOperatePlatform() bool {
	if principal.PlatformRole != "" {
		return principal.PlatformRole == PlatformRoleAdmin || principal.PlatformRole == PlatformRoleOperations
	}
	return principal.HasRole(RolePlatformAdmin) || principal.HasRole(RolePlatformOperations) || principal.HasRole(RoleSystemAdmin)
}

// CanGovernTeam is deliberately narrower than CanOperatePlatform: only Admin
// can manage members, platform roles, and Workspace assignments.
func (principal Principal) CanGovernTeam() bool {
	if principal.PlatformRole != "" {
		return principal.PlatformRole == PlatformRoleAdmin
	}
	return principal.HasRole(RolePlatformAdmin) || principal.HasRole(RoleSystemAdmin)
}

// IsService reports whether the principal is a non-login service user. An
// empty Kind is a human: static bootstrap principals and older callers never
// set it.
func (principal Principal) IsService() bool {
	return principal.Kind == UserKindService
}

// CanManageWorkspace is the single authorization rule for managing Workspace
// members and Workspace-owned service identities: platform Admin or an
// administrator membership in that specific Workspace.
func (principal Principal) CanManageWorkspace(workspaceID string) bool {
	if principal.SubjectID == "" || workspaceID == "" {
		return false
	}
	if principal.CanGovernTeam() {
		return true
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID && membership.Role == WorkspaceAdmin {
			return true
		}
	}
	return false
}

// IsPlatformAdmin 是产品层的平台 Admin 判断。旧的 system_admin 标记不参与
// 工作区旁路，只有显式 PlatformRole=admin（或静态配置的 platform_admin）可跨工作区。
func (principal Principal) IsPlatformAdmin() bool {
	if principal.PlatformRole != "" {
		return principal.PlatformRole == PlatformRoleAdmin
	}
	return slices.Contains(principal.Roles, RolePlatformAdmin)
}

// CanWriteWorkspace 授予目标工作区 Member 和 Admin 普通资源写权限；治理操作仍使用 CanManageWorkspace。
// 平台 Admin 可写入任意工作区；显式成员角色优先于旧 WorkspaceIDs；无成员投影的静态身份保留其工作区授权。
func (principal Principal) CanWriteWorkspace(workspaceID string) bool {
	if principal.SubjectID == "" || workspaceID == "" {
		return false
	}
	if principal.IsPlatformAdmin() {
		return true
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID {
			if membership.Role == WorkspaceViewer {
				return false
			}
			return membership.Role == WorkspaceMember || membership.Role == WorkspaceAdmin
		}
	}
	return len(principal.Memberships) == 0 && principal.CanAccessWorkspace(workspaceID)
}

// CanMaintainResource 是普通资源删除权限规则：平台 Admin 可删除任意普通资源，
// 目标工作区的 Workspace Admin 可删除全部资源，Workspace Member 只能删除自己创建的资源。
// 编辑权限使用 CanWriteWorkspace；没有作者信息的存量资源只允许管理员删除。
func (principal Principal) CanMaintainResource(workspaceID, authorUserID string) bool {
	if principal.SubjectID == "" {
		return false
	}
	if principal.IsPlatformAdmin() {
		return true
	}
	if workspaceID == "" {
		return false
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID {
			return membershipRoleAllowsMaintenance(membership.Role, principal.SubjectID, authorUserID)
		}
	}
	if len(principal.Memberships) > 0 || !principal.CanAccessWorkspace(workspaceID) {
		return false
	}
	// 无成员投影的静态身份：显式 workspace_admin 角色仍是管理员，其余身份只维护本人资源。
	return principal.HasRole(RoleWorkspaceAdmin) || isSelfAuthored(authorUserID, principal.SubjectID)
}

func membershipRoleAllowsMaintenance(role WorkspaceRole, subjectID, authorUserID string) bool {
	if role == WorkspaceAdmin {
		return true
	}
	return role == WorkspaceMember && isSelfAuthored(authorUserID, subjectID)
}

func isSelfAuthored(authorUserID, subjectID string) bool {
	return authorUserID != "" && authorUserID == subjectID
}

func (principal Principal) CanAccessWorkspace(workspaceID string) bool {
	if workspaceID == "" {
		return false
	}
	for _, assigned := range principal.WorkspaceIDs {
		if assigned == workspaceID {
			return true
		}
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID {
			return true
		}
	}
	return false
}

func (principal Principal) HasRole(role Role) bool {
	for _, assigned := range principal.Roles {
		if assigned == role || role == RolePlatformAdmin && assigned == RoleSystemAdmin || role == RoleSystemAdmin && (assigned == RolePlatformAdmin || assigned == RolePlatformOperations) {
			return true
		}
	}
	return false
}

type principalContextKey struct{}

func cloneWorkspaceRoleIDs(src map[string][]string) map[string][]string {
	if src == nil {
		return nil
	}
	out := make(map[string][]string, len(src))
	for k, v := range src {
		out[k] = slices.Clone(v)
	}
	return out
}

func WithPrincipal(ctx context.Context, principal Principal) context.Context {
	principal.PlatformRoleIDs = slices.Clone(principal.PlatformRoleIDs)
	principal.WorkspaceRoleIDs = cloneWorkspaceRoleIDs(principal.WorkspaceRoleIDs)
	principal.Roles = append([]Role(nil), principal.Roles...)
	principal.WorkspaceIDs = append([]string(nil), principal.WorkspaceIDs...)
	principal.Memberships = append([]Membership(nil), principal.Memberships...)
	principal.Organizations = append([]Organization(nil), principal.Organizations...)
	principal.OrganizationMemberships = append([]OrganizationMembership(nil), principal.OrganizationMemberships...)
	return context.WithValue(ctx, principalContextKey{}, principal)
}

func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalContextKey{}).(Principal)
	if !ok {
		return Principal{}, false
	}
	principal.PlatformRoleIDs = slices.Clone(principal.PlatformRoleIDs)
	principal.WorkspaceRoleIDs = cloneWorkspaceRoleIDs(principal.WorkspaceRoleIDs)
	principal.Roles = append([]Role(nil), principal.Roles...)
	principal.WorkspaceIDs = append([]string(nil), principal.WorkspaceIDs...)
	principal.Memberships = append([]Membership(nil), principal.Memberships...)
	principal.Organizations = append([]Organization(nil), principal.Organizations...)
	principal.OrganizationMemberships = append([]OrganizationMembership(nil), principal.OrganizationMemberships...)
	return principal, true
}

type Mode string

const (
	ModeStaticBearer  Mode = "static_bearer"
	ModeLocalDevAdmin Mode = "local_dev_admin"
)

type StaticBearerConfig struct {
	AdminToken         string
	AdminWorkspaceIDs  []string
	MemberToken        string
	MemberWorkspaceIDs []string
}

// StaticBearerAuthenticator is intentionally a local/bootstrap authentication
// mechanism. When no token is configured it enters an explicit local-only
// development mode, which can be inspected through Mode().
type StaticBearerAuthenticator struct {
	mode Mode

	adminConfigured    bool
	memberConfigured   bool
	adminDigest        [sha256.Size]byte
	memberDigest       [sha256.Size]byte
	memberWorkspaceIDs []string
	adminWorkspaceIDs  []string
	sessionsMu         sync.Mutex
	sessions           map[string]browserSession
}

type browserSession struct {
	principal Principal
	expiresAt time.Time
}

const (
	browserSessionCookie = "fusion_session"
	maxBrowserSessions   = 256
)

func NewStaticBearerAuthenticator(config StaticBearerConfig) (*StaticBearerAuthenticator, error) {
	if config.AdminToken != "" && config.AdminToken == config.MemberToken {
		return nil, errors.New("admin and member tokens must differ")
	}
	for _, workspaceID := range append(append([]string(nil), config.MemberWorkspaceIDs...), config.AdminWorkspaceIDs...) {
		if workspaceID == "" || strings.TrimSpace(workspaceID) != workspaceID {
			return nil, errors.New("member workspace IDs must be non-empty and trimmed")
		}
	}
	authenticator := &StaticBearerAuthenticator{
		adminConfigured:    config.AdminToken != "",
		memberConfigured:   config.MemberToken != "",
		sessions:           make(map[string]browserSession),
		memberWorkspaceIDs: append([]string(nil), config.MemberWorkspaceIDs...),
		adminWorkspaceIDs:  append([]string(nil), config.AdminWorkspaceIDs...),
	}
	if !authenticator.adminConfigured && !authenticator.memberConfigured {
		authenticator.mode = ModeLocalDevAdmin
		return authenticator, nil
	}
	authenticator.mode = ModeStaticBearer
	if authenticator.adminConfigured {
		authenticator.adminDigest = sha256.Sum256([]byte(config.AdminToken))
	}
	if authenticator.memberConfigured {
		authenticator.memberDigest = sha256.Sum256([]byte(config.MemberToken))
	}
	return authenticator, nil
}

func (authenticator *StaticBearerAuthenticator) Mode() Mode {
	if authenticator == nil {
		return ""
	}
	return authenticator.mode
}

func (authenticator *StaticBearerAuthenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		principal, authenticated := authenticator.authenticate(request)
		if !authenticated {
			writer.Header().Set("WWW-Authenticate", `Bearer realm="fusion"`)
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(writer, request.WithContext(WithPrincipal(request.Context(), principal)))
	})
}

func (authenticator *StaticBearerAuthenticator) authenticate(request *http.Request) (Principal, bool) {
	if authenticator == nil {
		return Principal{}, false
	}
	if authenticator.mode == ModeLocalDevAdmin {
		return Principal{SubjectID: "local-dev-admin", Status: UserActive, PlatformRole: PlatformRoleAdmin, Roles: []Role{RolePlatformAdmin, RoleSystemAdmin, RoleWorkspaceAdmin}, WorkspaceIDs: append([]string(nil), authenticator.adminWorkspaceIDs...)}, true
	}
	if token, valid := bearerToken(request.Header.Get("Authorization")); valid {
		return authenticator.authenticateToken(token)
	}
	cookie, err := request.Cookie(browserSessionCookie)
	if err != nil || cookie.Value == "" {
		return Principal{}, false
	}
	authenticator.sessionsMu.Lock()
	session, exists := authenticator.sessions[cookie.Value]
	if exists && time.Now().After(session.expiresAt) {
		delete(authenticator.sessions, cookie.Value)
		exists = false
	}
	authenticator.sessionsMu.Unlock()
	if !exists {
		return Principal{}, false
	}
	return session.principal, true
}

func (authenticator *StaticBearerAuthenticator) authenticateToken(token string) (Principal, bool) {
	candidate := sha256.Sum256([]byte(token))
	adminMatches := subtle.ConstantTimeCompare(candidate[:], authenticator.adminDigest[:])
	memberMatches := subtle.ConstantTimeCompare(candidate[:], authenticator.memberDigest[:])
	if authenticator.adminConfigured && adminMatches == 1 {
		return Principal{SubjectID: "static-admin", Status: UserActive, PlatformRole: PlatformRoleAdmin, Roles: []Role{RolePlatformAdmin, RoleSystemAdmin, RoleWorkspaceAdmin}, WorkspaceIDs: append([]string(nil), authenticator.adminWorkspaceIDs...)}, true
	}
	if authenticator.memberConfigured && memberMatches == 1 {
		return Principal{SubjectID: "static-member", Status: UserActive, Roles: []Role{RoleWorkspaceMember}, WorkspaceIDs: append([]string(nil), authenticator.memberWorkspaceIDs...)}, true
	}
	return Principal{}, false
}

// LoginHandler exchanges a configured Bootstrap Bearer token for an opaque,
// HttpOnly browser session cookie. This keeps the token out of WebSocket URLs
// while allowing the browser to authenticate HTTP and WebSocket requests.
func (authenticator *StaticBearerAuthenticator) LoginHandler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || authenticator == nil || authenticator.mode != ModeStaticBearer {
			http.NotFound(writer, request)
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 8<<10))
		decoder.DisallowUnknownFields()
		var input struct {
			Token string `json:"token"`
		}
		if err := decoder.Decode(&input); err != nil || strings.TrimSpace(input.Token) != input.Token {
			http.Error(writer, "invalid login", http.StatusBadRequest)
			return
		}
		principal, authenticated := authenticator.authenticateToken(input.Token)
		if !authenticated {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		value := make([]byte, 32)
		if _, err := rand.Read(value); err != nil {
			http.Error(writer, "failed to create session", http.StatusInternalServerError)
			return
		}
		sessionID := base64.RawURLEncoding.EncodeToString(value)
		expiresAt := time.Now().Add(12 * time.Hour)
		authenticator.sessionsMu.Lock()
		authenticator.pruneBrowserSessionsLocked(time.Now())
		authenticator.sessions[sessionID] = browserSession{principal: principal, expiresAt: expiresAt}
		authenticator.sessionsMu.Unlock()
		http.SetCookie(writer, &http.Cookie{
			Name: browserSessionCookie, Value: sessionID, Path: "/", Expires: expiresAt, MaxAge: int((12 * time.Hour).Seconds()),
			HttpOnly: true, Secure: ShouldUseSecureCookie(request), SameSite: http.SameSiteStrictMode,
		})
		writer.WriteHeader(http.StatusNoContent)
	})
}

func (authenticator *StaticBearerAuthenticator) LogoutHandler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || authenticator == nil {
			http.NotFound(writer, request)
			return
		}
		if cookie, err := request.Cookie(browserSessionCookie); err == nil {
			authenticator.sessionsMu.Lock()
			delete(authenticator.sessions, cookie.Value)
			authenticator.sessionsMu.Unlock()
		}
		clearBrowserSessionCookie(writer, ShouldUseSecureCookie(request))
		writer.WriteHeader(http.StatusNoContent)
	})
}

func ShouldUseSecureCookie(r *http.Request) bool {
	if r != nil && (r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")) {
		return true
	}
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("FUSION_ALLOW_INSECURE_COOKIE")), "true")
}

func clearBrowserSessionCookie(writer http.ResponseWriter, secure bool) {
	http.SetCookie(writer, &http.Cookie{
		Name: browserSessionCookie, Value: "", Path: "/", Expires: time.Unix(1, 0), MaxAge: -1,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode,
	})
}

func (authenticator *StaticBearerAuthenticator) pruneBrowserSessionsLocked(now time.Time) {
	for sessionID, session := range authenticator.sessions {
		if !now.Before(session.expiresAt) {
			delete(authenticator.sessions, sessionID)
		}
	}
	for len(authenticator.sessions) >= maxBrowserSessions {
		var oldestID string
		var oldestExpiry time.Time
		for sessionID, session := range authenticator.sessions {
			if oldestID == "" || session.expiresAt.Before(oldestExpiry) {
				oldestID = sessionID
				oldestExpiry = session.expiresAt
			}
		}
		delete(authenticator.sessions, oldestID)
	}
}

func bearerToken(authorization string) (string, bool) {
	scheme, token, found := strings.Cut(authorization, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}
