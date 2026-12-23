package identity

import "time"

const (
	DefaultOrganizationID = "00000000-0000-4000-8000-000000000001"
	// DefaultWorkspaceName 是组织唯一默认工作区在初始化与存量迁移时使用的系统默认名称。
	DefaultWorkspaceName = "Default"
)

type OrganizationStatus string
type PlatformRole string

// OrganizationRole is retained as a source-compatible alias. Fusion has one
// Organization, so this persisted value is the installation-wide platform
// role rather than a second Organization-scoped authorization system.
type OrganizationRole = PlatformRole

const (
	OrganizationActive     OrganizationStatus = "active"
	OrganizationArchived   OrganizationStatus = "archived"
	PlatformRoleAdmin      PlatformRole       = "admin"
	PlatformRoleOperations PlatformRole       = "operations"
	PlatformRoleMember     PlatformRole       = "member"

	OrganizationAdmin  = PlatformRoleAdmin
	OrganizationMember = PlatformRoleMember
)

type Organization struct {
	ID         string             `json:"id"`
	Slug       string             `json:"slug"`
	Name       string             `json:"name"`
	Status     OrganizationStatus `json:"status"`
	Revision   uint64             `json:"revision"`
	CreatedBy  string             `json:"createdBy,omitempty"`
	CreatedAt  time.Time          `json:"createdAt"`
	UpdatedAt  time.Time          `json:"updatedAt"`
	ArchivedAt *time.Time         `json:"archivedAt,omitempty"`
}

type OrganizationMembership struct {
	OrganizationID string           `json:"organizationId"`
	UserID         string           `json:"userId"`
	Role           OrganizationRole `json:"role"`
	CreatedAt      time.Time        `json:"createdAt"`
}

type UserStatus string

const (
	UserActive      UserStatus = "active"
	UserSuspended   UserStatus = "suspended"
	UserDeactivated UserStatus = "deactivated"
	UserDeleted     UserStatus = "deleted"
)

// UserKind separates human members from service users. A service user was the
// machine identity of the retired Agent Cowork assistant: existing rows still
// own Conversations, Turns and Runs through the same users(id) foreign keys as
// a member, but it can never log in, hold a browser session, or be linked to an
// external identity.
type UserKind string

const (
	UserKindHuman   UserKind = "human"
	UserKindService UserKind = "service"
)

type User struct {
	ID           string     `json:"id"`
	Email        string     `json:"email"`
	DisplayName  string     `json:"displayName"`
	Status       UserStatus `json:"status"`
	Kind         UserKind   `json:"kind"`
	Revision     uint64     `json:"revision"`
	PasswordHash string     `json:"-"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	DeletedAt    *time.Time `json:"-"`
	DeletedBy    string     `json:"-"`
}

// IsService reports whether the user is a non-login service user.
func (u User) IsService() bool { return u.Kind == UserKindService }

// KindOrHuman normalises the empty Kind carried by rows created before the
// column existed and by static test fixtures.
func (u User) KindOrHuman() UserKind {
	if u.Kind == "" {
		return UserKindHuman
	}
	return u.Kind
}

const (
	ChatDetailModeDefault = "default"
	ChatDetailModeVerbose = "verbose"
)

// NormalizeChatDetailMode returns "verbose" when mode is empty and preserves
// explicit values so callers can validate unknown modes separately.
func NormalizeChatDetailMode(mode string) string {
	if mode == "" {
		return ChatDetailModeVerbose
	}
	return mode
}

func validChatDetailMode(mode string) bool {
	return mode == ChatDetailModeDefault || mode == ChatDetailModeVerbose
}

type AccountProfile struct {
	UserID                 string    `json:"userId"`
	DisplayName            string    `json:"displayName"`
	Title                  string    `json:"title,omitempty"`
	Department             string    `json:"department,omitempty"`
	EmployeeID             string    `json:"employeeId,omitempty"`
	Manager                string    `json:"manager,omitempty"`
	Timezone               string    `json:"timezone"`
	Language               string    `json:"language"`
	Theme                  string    `json:"theme"`
	ChatDetailMode         string    `json:"chatDetailMode"`
	GitCloneTimeoutMinutes int       `json:"gitCloneTimeoutMinutes"`
	TaskNotifications      bool      `json:"taskNotifications"`
	ApprovalNotifications  bool      `json:"approvalNotifications"`
	Revision               uint64    `json:"revision"`
	UserRevision           uint64    `json:"userRevision"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

type WorkspaceRole string

const (
	WorkspaceAdmin  WorkspaceRole = "workspace_admin"
	WorkspaceMember WorkspaceRole = "workspace_member"
	WorkspaceViewer WorkspaceRole = "workspace_viewer"
)

type Workspace struct {
	ID             string     `json:"id"`
	OrganizationID string     `json:"organizationId"`
	Name           string     `json:"name"`
	Description    string     `json:"description,omitempty"`
	Region         string     `json:"region"`
	Status         string     `json:"status"`
	Revision       uint64     `json:"revision"`
	Public         bool       `json:"public"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	ArchivedAt     *time.Time `json:"archivedAt,omitempty"`
}

type Membership struct {
	UserID          string        `json:"userId"`
	WorkspaceID     string        `json:"workspaceId"`
	WorkspaceName   string        `json:"workspaceName,omitempty"`
	WorkspacePublic bool          `json:"workspacePublic,omitempty"`
	OrganizationID  string        `json:"organizationId,omitempty"`
	Role            WorkspaceRole `json:"role"`
	CreatedAt       time.Time     `json:"createdAt"`
}

type AssignedRoleSummary struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	DisplayName string `json:"displayName"`
	IsSystem    bool   `json:"isSystem"`
}

type WorkspaceMemberView struct {
	UserID      string                `json:"userId"`
	Email       string                `json:"email"`
	DisplayName string                `json:"displayName"`
	Status      UserStatus            `json:"status"`
	Kind        UserKind              `json:"kind"`
	Role        WorkspaceRole         `json:"role"`
	RoleIDs     []string              `json:"roleIds,omitempty"`
	Roles       []AssignedRoleSummary `json:"roles,omitempty"`
	JoinedAt    time.Time             `json:"joinedAt"`
}

type WorkspaceInvitation struct {
	ID          string                `json:"id"`
	WorkspaceID string                `json:"workspaceId"`
	Email       string                `json:"email"`
	Role        WorkspaceRole         `json:"role"`
	RoleIDs     []string              `json:"roleIds,omitempty"`
	Roles       []AssignedRoleSummary `json:"roles,omitempty"`
	InvitedBy   string                `json:"invitedBy"`
	TokenHash   []byte                `json:"-"`
	CreatedAt   time.Time             `json:"createdAt"`
	ExpiresAt   time.Time             `json:"expiresAt"`
	AcceptedAt  *time.Time            `json:"acceptedAt,omitempty"`
	RevokedAt   *time.Time            `json:"revokedAt,omitempty"`
}

type Session struct {
	ID           string
	UserID       string
	TokenHash    []byte
	CreatedAt    time.Time
	LastSeenAt   time.Time
	IdleExpires  time.Time
	AbsoluteEnds time.Time
	RevokedAt    *time.Time
}

type ExternalIdentity struct {
	OrganizationID   string
	ConnectionID     string
	Provider         string
	ExternalTenantID string
	Issuer           string
	Subject          string
	ExternalUnionID  string
	Email            string
	DisplayName      string
}

// IdentityLink binds one provider-issued subject to one stable Fusion User.
// Content authorization is deliberately not represented here: content grants
// have a separate owner, credential lifecycle and permission model.
type IdentityLink struct {
	OrganizationID   string     `json:"organizationId"`
	ConnectionID     string     `json:"connectionId"`
	Provider         string     `json:"provider"`
	ExternalTenantID string     `json:"externalTenantId"`
	Issuer           string     `json:"issuer"`
	Subject          string     `json:"subject"`
	ExternalUnionID  string     `json:"externalUnionId,omitempty"`
	UserID           string     `json:"userId"`
	Status           string     `json:"status"`
	CreatedAt        time.Time  `json:"createdAt"`
	DeactivatedAt    *time.Time `json:"deactivatedAt,omitempty"`
}

type ExternalLoginConfig struct {
	OrganizationID   string
	ExternalTenantID string
	AutoProvision    bool
	ExternalGroups   []string
}

// ExternalIdentityReference is the full, non-secret key of an already linked
// enterprise identity. Background transports such as an IM long connection
// must resolve this key instead of trusting an email or a bare provider user
// identifier, both of which can collide across tenants.
type ExternalIdentityReference = ExternalIdentity
