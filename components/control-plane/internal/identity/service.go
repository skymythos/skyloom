package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

var (
	ErrAuthenticationFailed = errors.New("authentication failed")

	// ErrExternalProfileIncomplete 表示未绑定的外部身份缺少自动开户所需资料。
	ErrExternalProfileIncomplete = fmt.Errorf("%w: external profile is incomplete", ErrAuthenticationFailed)
	// ErrExternalIdentityLinkRequired 表示外部资料命中既有账号，必须显式绑定。
	ErrExternalIdentityLinkRequired = fmt.Errorf("%w: external identity link is required", ErrAuthenticationFailed)
	// ErrExternalIdentityNotBound 表示当前策略仅允许已绑定身份登录，且该外部身份尚未绑定平台账号。
	ErrExternalIdentityNotBound = fmt.Errorf("%w: external identity is not bound", ErrAuthenticationFailed)
	// ErrExternalIdentityAlreadyLinked 表示目标外部身份已绑定到另一个活跃平台账号。
	ErrExternalIdentityAlreadyLinked = errors.New("external identity is already linked to another user")
	// ErrPasswordRequiredBeforeUnbind 表示未设置本地密码时不能解除外部身份绑定。
	ErrPasswordRequiredBeforeUnbind = errors.New("password is required before unbinding external identity")
)

type Service struct {
	repository               Repository
	roleBindingLoader        RoleBindingLoader
	invitationAcceptedBinder InvitationAcceptedBinder
	externalLoginBinder      ExternalLoginBinder
	memberRemovedCleaner     WorkspaceMemberRemovedCleaner
	userDeletedCleaner       UserDeletedCleaner
	now                      func() time.Time
}

type BootstrapInput struct {
	Email, DisplayName, Password       string
	OrganizationName, OrganizationSlug string
}
type LoginResult struct {
	Token     string
	ExpiresAt time.Time
}

func NewService(repository Repository) *Service {
	return &Service{repository: repository, now: time.Now}
}

func (s *Service) SetupAvailable(ctx context.Context) (bool, error) {
	count, err := s.repository.CountUsers(ctx)
	return count == 0, err
}

func (s *Service) Bootstrap(ctx context.Context, input BootstrapInput) (User, error) {
	email := strings.ToLower(strings.TrimSpace(input.Email))
	name := strings.TrimSpace(input.DisplayName)
	organizationName := strings.TrimSpace(input.OrganizationName)
	organizationSlug := strings.ToLower(strings.TrimSpace(input.OrganizationSlug))
	if !validEmail(email) || name == "" || len(name) > 128 || organizationName == "" || len(organizationName) > 128 || !organizationSlugPattern.MatchString(organizationSlug) {
		return User{}, ErrAuthenticationFailed
	}
	hash, err := hashPassword(input.Password)
	if err != nil {
		return User{}, err
	}
	now := s.now().UTC()
	id, err := newUUID()
	if err != nil {
		return User{}, err
	}
	generatedPublicWorkspaceID, err := newUUID()
	if err != nil {
		return User{}, err
	}
	user := User{ID: id, Email: email, DisplayName: name, Status: UserActive, PasswordHash: hash, CreatedAt: now, UpdatedAt: now}
	err = s.repository.WithTx(ctx, func(repo Repository) error {
		count, e := repo.CountUsers(ctx)
		if e != nil {
			return e
		}
		if count != 0 {
			return ErrConflict
		}
		if e = repo.CreateUser(ctx, user); e != nil {
			return e
		}
		if e = repo.SetSystemAdmin(ctx, id, true); e != nil {
			return e
		}
		organization, findErr := repo.FindOrganization(ctx, DefaultOrganizationID)
		if errors.Is(findErr, ErrNotFound) {
			if e = repo.CreateOrganization(ctx, Organization{ID: DefaultOrganizationID, Slug: organizationSlug, Name: organizationName, Status: OrganizationActive, Revision: 1, CreatedBy: id, CreatedAt: now, UpdatedAt: now}); e != nil {
				return e
			}
		} else if findErr != nil {
			return findErr
		} else {
			organization.Slug = organizationSlug
			organization.Name = organizationName
			organization.Status = OrganizationActive
			organization.ArchivedAt = nil
			organization.UpdatedAt = now
			if organization.CreatedBy == "" {
				organization.CreatedBy = id
			}
			if _, e = repo.SaveOrganization(ctx, organization, organization.Revision); e != nil {
				return e
			}
		}
		if e = repo.UpsertOrganizationMembership(ctx, OrganizationMembership{OrganizationID: DefaultOrganizationID, UserID: id, Role: OrganizationAdmin, CreatedAt: now}); e != nil {
			return e
		}
		publicWorkspace, findErr := findPublicWorkspace(ctx, repo, DefaultOrganizationID)
		if errors.Is(findErr, ErrNotFound) {
			publicWorkspace = Workspace{ID: generatedPublicWorkspaceID, OrganizationID: DefaultOrganizationID, Name: DefaultWorkspaceName, Public: true, CreatedAt: now}
			if e = repo.CreateWorkspace(ctx, publicWorkspace); e != nil {
				return e
			}
		} else if findErr != nil {
			return findErr
		}
		return repo.UpsertMembership(ctx, Membership{UserID: id, WorkspaceID: publicWorkspace.ID, OrganizationID: DefaultOrganizationID, Role: WorkspaceAdmin, CreatedAt: now})
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error) {
	user, err := s.repository.FindUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil || user.Status != UserActive || user.IsService() || !verifyPassword(user.PasswordHash, password) {
		return LoginResult{}, ErrAuthenticationFailed
	}
	return s.issueSession(ctx, s.repository, user.ID)
}

// ExternalLogin resolves a provider subject through an explicit IdentityLink.
// When AutoProvision is enabled, it may create a new external-only User and
// link it atomically. It never binds an existing User by matching email.
func (s *Service) ExternalLogin(ctx context.Context, external ExternalIdentity, config ExternalLoginConfig) (LoginResult, error) {
	external, ok := normalizeExternalIdentity(external, config)
	if !ok {
		return LoginResult{}, ErrAuthenticationFailed
	}

	var result LoginResult
	var loggedInUserID string
	err := s.repository.WithTx(ctx, func(repo Repository) error {
		organization, organizationErr := repo.FindOrganization(ctx, external.OrganizationID)
		if organizationErr != nil || activeOrganization(organization) != nil {
			return ErrAuthenticationFailed
		}
		link, findErr := repo.FindIdentityLink(ctx, external.OrganizationID, external.ConnectionID, external.Provider, external.ExternalTenantID, external.Issuer, external.Subject)
		if findErr == nil {
			user, userErr := repo.FindUserByID(ctx, link.UserID)
			if userErr != nil || user.Status != UserActive || user.IsService() {
				return ErrAuthenticationFailed
			}
			if upErr := backfillIdentityLinkUnionID(ctx, repo, link, external.ExternalUnionID); upErr != nil {
				return upErr
			}
			loggedInUserID = user.ID
			result, userErr = s.issueSession(ctx, repo, user.ID)
			return userErr
		}
		if !errors.Is(findErr, ErrNotFound) {
			return findErr
		}
		if unionUser, matched, unionErr := resolveUserByExternalUnionID(ctx, repo, external); unionErr != nil {
			return unionErr
		} else if matched {
			loggedInUserID = unionUser.ID
			result, unionErr = s.issueSession(ctx, repo, unionUser.ID)
			return unionErr
		}
		if !config.AutoProvision {
			return ErrExternalIdentityNotBound
		}
		if !validEmail(external.Email) || external.DisplayName == "" || len(external.DisplayName) > 128 {
			slog.WarnContext(ctx, "enterprise OAuth profile rejected", "provider", external.Provider, "stage", "account_provision",
				"email_present", external.Email != "", "email_valid", validEmail(external.Email),
				"name_present", external.DisplayName != "", "name_within_limit", len(external.DisplayName) <= 128)
			return ErrExternalProfileIncomplete
		}

		// Email is profile data, not an account-linking key. An existing local or
		// externally provisioned account must be linked through an explicit flow.
		if _, emailErr := repo.FindUserByEmail(ctx, external.Email); emailErr == nil {
			return ErrExternalIdentityLinkRequired
		} else if !errors.Is(emailErr, ErrNotFound) {
			return emailErr
		}
		now := s.now().UTC()
		userID, idErr := newUUID()
		if idErr != nil {
			return idErr
		}
		user := User{ID: userID, Email: external.Email, DisplayName: external.DisplayName, Status: UserActive, CreatedAt: now, UpdatedAt: now}
		if createErr := repo.CreateUser(ctx, user); createErr != nil {
			if errors.Is(createErr, ErrConflict) {
				return ErrAuthenticationFailed
			}
			return createErr
		}
		link = IdentityLink{OrganizationID: organization.ID, ConnectionID: external.ConnectionID, Provider: external.Provider, ExternalTenantID: external.ExternalTenantID, Issuer: external.Issuer, Subject: external.Subject, ExternalUnionID: external.ExternalUnionID, UserID: user.ID, Status: "active", CreatedAt: now}
		if createErr := repo.CreateIdentityLink(ctx, link); createErr != nil {
			return createErr
		}
		if membershipErr := repo.UpsertOrganizationMembership(ctx, OrganizationMembership{OrganizationID: organization.ID, UserID: user.ID, Role: OrganizationMember, CreatedAt: now}); membershipErr != nil {
			return membershipErr
		}
		publicWorkspace, workspaceErr := findPublicWorkspace(ctx, repo, organization.ID)
		if workspaceErr != nil {
			return workspaceErr
		}
		if membershipErr := repo.UpsertMembership(ctx, Membership{UserID: user.ID, WorkspaceID: publicWorkspace.ID, OrganizationID: organization.ID, Role: WorkspaceMember, CreatedAt: now}); membershipErr != nil {
			return membershipErr
		}
		loggedInUserID = user.ID
		result, idErr = s.issueSession(ctx, repo, user.ID)
		return idErr
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) {
			return LoginResult{}, ErrAuthenticationFailed
		}
		return LoginResult{}, err
	}
	if s.externalLoginBinder != nil && loggedInUserID != "" && len(config.ExternalGroups) > 0 {
		if bindErr := s.externalLoginBinder(ctx, loggedInUserID, external.Provider, config.ExternalGroups); bindErr != nil {
			slog.WarnContext(ctx, "sync external identity groups failed", "provider", external.Provider, "user_id", loggedInUserID, "error", bindErr)
		}
	}
	return result, nil
}

func (s *Service) issueSession(ctx context.Context, repository Repository, userID string) (LoginResult, error) {
	// Defence in depth: whichever login flow reached this point, a service user
	// never receives a browser session.
	user, err := repository.FindUserByID(ctx, userID)
	if err != nil || user.IsService() {
		return LoginResult{}, ErrAuthenticationFailed
	}
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return LoginResult{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	hash := sha256.Sum256([]byte(token))
	now := s.now().UTC()
	id, err := newUUID()
	if err != nil {
		return LoginResult{}, err
	}
	session := Session{ID: id, UserID: userID, TokenHash: hash[:], CreatedAt: now, LastSeenAt: now, IdleExpires: now.Add(12 * time.Hour), AbsoluteEnds: now.Add(7 * 24 * time.Hour)}
	if err = repository.CreateSession(ctx, session); err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Token: token, ExpiresAt: session.IdleExpires}, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	hash := sha256.Sum256([]byte(token))
	session, err := s.repository.FindSessionByTokenHash(ctx, hash[:])
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = s.repository.RevokeSession(ctx, session.ID, hash[:]); errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (s *Service) Authenticate(ctx context.Context, token string) (Principal, bool) {
	hash := sha256.Sum256([]byte(token))
	session, err := s.repository.FindSessionByTokenHash(ctx, hash[:])
	if err != nil {
		return Principal{}, false
	}
	now := s.now().UTC()
	if session.RevokedAt != nil || !now.Before(session.IdleExpires) || !now.Before(session.AbsoluteEnds) {
		return Principal{}, false
	}
	principal, err := s.ResolveActivePrincipal(ctx, session.UserID)
	if err != nil || principal.IsService() {
		return Principal{}, false
	}
	if now.Sub(session.LastSeenAt) >= 5*time.Minute {
		session.LastSeenAt = now
		session.IdleExpires = now.Add(12 * time.Hour)
		if session.IdleExpires.After(session.AbsoluteEnds) {
			session.IdleExpires = session.AbsoluteEnds
		}
		_ = s.repository.TouchSession(ctx, session.ID, hash[:], session)
	}
	return principal, true
}

// ResolveActivePrincipal reconstructs the current authorization view for
// durable background work. Unlike Authenticate it does not require or extend a
// browser session; callers must already hold a trusted, persisted user ID.
func (s *Service) ResolveActivePrincipal(ctx context.Context, userID string) (Principal, error) {
	user, err := s.repository.FindUserByID(ctx, strings.TrimSpace(userID))
	if err != nil || user.Status != UserActive {
		return Principal{}, ErrAuthenticationFailed
	}
	memberships, err := s.repository.ListMemberships(ctx, user.ID)
	if err != nil {
		return Principal{}, err
	}
	admin, err := s.repository.IsSystemAdmin(ctx, user.ID)
	if err != nil {
		return Principal{}, err
	}
	organizationMemberships, err := s.repository.ListOrganizationMemberships(ctx, user.ID)
	if err != nil {
		return Principal{}, err
	}
	platformRole := PlatformRoleMember
	for _, membership := range organizationMemberships {
		if membership.OrganizationID == DefaultOrganizationID {
			platformRole = membership.Role
			break
		}
	}
	roles := []Role{RoleWorkspaceMember, RolePlatformMember}
	switch platformRole {
	case PlatformRoleAdmin:
		roles = append(roles, RolePlatformAdmin, RoleSystemAdmin)
	case PlatformRoleOperations:
		roles = append(roles, RolePlatformOperations, RoleSystemAdmin)
	case PlatformRoleMember:
	default:
		return Principal{}, ErrAuthenticationFailed
	}
	// The legacy table is only a bootstrap/upgrade marker. It may recover an
	// installation whose first Admin membership predates the platform-role
	// migration, but it never overrides an explicit Operations/Member role.
	if admin && len(organizationMemberships) == 0 {
		platformRole = PlatformRoleAdmin
		roles = append(roles, RolePlatformAdmin, RoleSystemAdmin)
	}
	organizations, err := s.repository.ListOrganizations(ctx, user.ID, admin)
	if err != nil {
		return Principal{}, err
	}
	activeOrganizations := make(map[string]bool, len(organizations))
	activeOrganizationValues := make([]Organization, 0, len(organizations))
	for _, organization := range organizations {
		if organization.Status == OrganizationActive {
			activeOrganizations[organization.ID] = true
			activeOrganizationValues = append(activeOrganizationValues, organization)
		}
	}
	var platformRoleIDs []string
	var workspaceRoleIDs map[string][]string
	if s.roleBindingLoader != nil {
		platformRoleIDs, workspaceRoleIDs, err = s.roleBindingLoader.LoadUserRoleIDs(ctx, user.ID)
		if err != nil {
			return Principal{}, err
		}
	}
	activeMemberships := make([]Membership, 0, len(memberships))
	workspaceIDs := make([]string, 0, len(memberships))
	for _, membership := range memberships {
		if !activeOrganizations[membership.OrganizationID] {
			continue
		}
		workspace, workspaceErr := s.repository.FindWorkspace(ctx, membership.WorkspaceID)
		if workspaceErr != nil || workspace.Status == "archived" {
			continue
		}
		membership.WorkspaceName = workspace.Name
		membership.WorkspacePublic = workspace.Public
		activeMemberships = append(activeMemberships, membership)
		workspaceIDs = append(workspaceIDs, membership.WorkspaceID)
	}
	return Principal{SubjectID: user.ID, Email: user.Email, DisplayName: user.DisplayName, Status: user.Status, Kind: user.Kind, PlatformRole: platformRole, PlatformRoleIDs: platformRoleIDs, WorkspaceRoleIDs: workspaceRoleIDs, Roles: roles, WorkspaceIDs: workspaceIDs, Memberships: activeMemberships, Organizations: activeOrganizationValues, OrganizationMemberships: organizationMemberships}, nil
}

type SessionAuthenticator struct{ service *Service }

func NewSessionAuthenticator(service *Service) *SessionAuthenticator {
	return &SessionAuthenticator{service: service}
}

// SetBrowserSession writes the same opaque, HttpOnly session cookie used by
// password login. Enterprise login callbacks call this helper so cookie
// policy remains owned by the identity boundary.
func SetBrowserSession(w http.ResponseWriter, r *http.Request, result LoginResult) {
	http.SetCookie(w, &http.Cookie{Name: browserSessionCookie, Value: result.Token, Path: "/", Expires: result.ExpiresAt, MaxAge: int(time.Until(result.ExpiresAt).Seconds()), HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
}
func (a *SessionAuthenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := a.AuthenticateRequest(r.Context(), r)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

// AuthenticateRequest 重验原请求的浏览器会话，供中间件和长连接定期复验共用。
// 有效 cookie 返回当前 Principal；注销或过期后原请求也返回 false，不复用握手时的身份快照。
func (a *SessionAuthenticator) AuthenticateRequest(ctx context.Context, r *http.Request) (Principal, bool) {
	credential := BrowserSessionCredential(r)
	if credential == "" {
		return Principal{}, false
	}
	return a.service.Authenticate(ctx, credential)
}
func (a *SessionAuthenticator) LoginHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var input struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := jsonDecodeLimited(w, r, &input); err != nil {
			http.Error(w, "invalid login", http.StatusBadRequest)
			return
		}
		result, err := a.service.Login(r.Context(), input.Email, input.Password)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		SetBrowserSession(w, r, result)
		w.WriteHeader(http.StatusNoContent)
	})
}

func (a *SessionAuthenticator) LogoutHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		cookie, err := r.Cookie(browserSessionCookie)
		if err == nil {
			if err = a.service.Logout(r.Context(), cookie.Value); err != nil {
				http.Error(w, "failed to revoke session", http.StatusInternalServerError)
				return
			}
		}
		clearBrowserSessionCookie(w, r.TLS != nil)
		w.WriteHeader(http.StatusNoContent)
	})
}

// SetupHandler creates the first user, system_admin grant and Public Workspace.
// It remains closed after the first user exists even if the deployment token is
// accidentally retained.
func (a *SessionAuthenticator) SetupHandler(setupToken string) http.Handler {
	want := sha256.Sum256([]byte(setupToken))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			available, err := a.service.SetupAvailable(r.Context())
			if err != nil {
				http.Error(w, "failed to inspect setup state", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]bool{"available": setupToken != "" && available})
			return
		}
		if r.Method != http.MethodPost || setupToken == "" {
			http.NotFound(w, r)
			return
		}
		var input struct {
			Token            string `json:"token"`
			Email            string `json:"email"`
			DisplayName      string `json:"displayName"`
			Password         string `json:"password"`
			OrganizationName string `json:"organizationName"`
			OrganizationSlug string `json:"organizationSlug"`
		}
		if err := jsonDecodeLimited(w, r, &input); err != nil {
			http.Error(w, "invalid setup", http.StatusBadRequest)
			return
		}
		got := sha256.Sum256([]byte(input.Token))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		user, err := a.service.Bootstrap(r.Context(), BootstrapInput{Email: input.Email, DisplayName: input.DisplayName, Password: input.Password, OrganizationName: input.OrganizationName, OrganizationSlug: input.OrganizationSlug})
		if errors.Is(err, ErrConflict) {
			http.Error(w, "setup is closed", http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, "invalid setup", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"userId": user.ID})
	})
}

func jsonDecodeLimited(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}
func validEmail(v string) bool {
	at := strings.LastIndexByte(v, '@')
	return at > 0 && at < len(v)-1 && len(v) <= 254 && !strings.ContainsAny(v, " \t\r\n")
}
func hashPassword(password string) (string, error) {
	if len(password) < 12 || len(password) > 128 {
		return "", ErrAuthenticationFailed
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=19456,t=2,p=1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash)), nil
}
func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	salt, e1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, e2 := base64.RawStdEncoding.DecodeString(parts[5])
	if e1 != nil || e2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}
func newUUID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}

// BrowserSessionCredential 是浏览器会话的唯一 cookie 读取入口；不得记录或返回其值。
func BrowserSessionCredential(r *http.Request) string {
	if r == nil {
		return ""
	}
	cookie, err := r.Cookie(browserSessionCookie)
	if err != nil {
		return ""
	}
	return cookie.Value
}
