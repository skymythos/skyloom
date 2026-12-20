// Package identityhttp exposes identity and platform-governance query/command
// operations without depending on the legacy JSON-RPC transport.
package identityhttp

import (
	"context"
	"errors"
	"net/http"
	"strings"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/telemetry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// Organizations is the narrow IAM application dependency needed by this
// adapter. It intentionally mirrors application operations rather than any
// legacy transport handler.
type Organizations interface {
	CreateOrganization(context.Context, iam.Principal, iam.CreateOrganizationInput) (iam.Organization, error)
	ListOrganizations(context.Context, iam.Principal) ([]iam.Organization, error)
	CountOrganizationMembers(context.Context, iam.Principal, string) (int, error)
	ArchiveOrganization(context.Context, iam.Principal, string, uint64) (iam.Organization, error)
	ListWorkspaces(context.Context, iam.Principal) ([]iam.Workspace, error)
	CreateWorkspace(context.Context, iam.Principal, iam.CreateWorkspaceInput) (iam.Workspace, error)
	ArchiveWorkspace(context.Context, iam.Principal, string, uint64) (iam.Workspace, error)
	RestoreWorkspace(context.Context, iam.Principal, string, uint64) (iam.Workspace, error)
	GetAccountProfile(context.Context, iam.Principal) (iam.AccountProfile, error)
	SaveAccountProfile(context.Context, iam.Principal, iam.SaveAccountProfileInput) (iam.AccountProfile, error)
	ListPlatformUsers(context.Context, iam.Principal) ([]iam.PlatformUserView, error)
	CreatePlatformAccount(context.Context, iam.Principal, string, string, iam.PlatformRole, string) (iam.PlatformAccountCreationResult, error)
	SetPlatformRole(context.Context, iam.Principal, string, iam.PlatformRole) error
	SetUserStatus(context.Context, iam.Principal, string, iam.UserStatus) error
	DeleteUser(context.Context, iam.Principal, string) error
	ListWorkspaceAccess(context.Context, iam.Principal, string) (iam.WorkspaceAccess, error)
	ListWorkspaceMemberDirectory(context.Context, iam.Principal, string) ([]iam.WorkspaceDirectoryMember, error)
	InviteWorkspaceMember(context.Context, iam.Principal, string, string, iam.WorkspaceRole) (iam.InvitationResult, error)
	CreateWorkspaceMember(context.Context, iam.Principal, string, string, string, iam.WorkspaceRole) (iam.WorkspaceMemberCreationResult, error)
	ListWorkspaceCandidates(context.Context, iam.Principal, string) ([]iam.WorkspaceCandidate, error)
	AddExistingWorkspaceMember(context.Context, iam.Principal, string, string, iam.WorkspaceRole) (iam.WorkspaceMemberView, error)
	UpdateWorkspaceMember(context.Context, iam.Principal, string, string, iam.WorkspaceRole) error
	RemoveWorkspaceMember(context.Context, iam.Principal, string, string) error
	RevokeWorkspaceInvitation(context.Context, iam.Principal, string, string) error
}

// PersonalInstructions 是当前登录用户 AI 指令的窄依赖；不要求组织权限或 Workspace 绑定。
type PersonalInstructions interface {
	GetPersonalInstructions(context.Context, iam.Principal) (iam.PersonalInstructions, error)
	SavePersonalInstructions(context.Context, iam.Principal, iam.SavePersonalInstructionsInput) (iam.PersonalInstructions, error)
	ListPersonalInstructionVersions(context.Context, iam.Principal) ([]iam.PersonalInstructions, error)
}

// EnterpriseConnectors only exposes safe provider status needed to discover
// workspace-visible requirement sources.
type EnterpriseConnectors interface {
	ListProviderStatuses(context.Context, string) []enterpriseconnector.ProviderStatus
}

type PlatformTelemetry interface {
	Snapshot(context.Context) (platformtelemetry.Snapshot, error)
}

type Config struct {
	EmbeddingRequired    bool
	Onboarding           AccountOnboarding
	OnboardingConnectors OnboardingConnectors
	Organizations        Organizations
	PersonalInstructions PersonalInstructions
	EnterpriseConnectors EnterpriseConnectors
	PlatformTelemetry    PlatformTelemetry
	RequirementSources   []string
	// TrackerRequirementSources 是 tracker Connector 目录的只读端口；为 nil 时
	// 需求来源列表保持环境变量白名单的旧行为。
	TrackerRequirementSources TrackerRequirementSources
}

type Handler struct {
	embeddingRequired    bool
	onboarding           AccountOnboarding
	onboardingConnectors OnboardingConnectors
	organizations        Organizations
	personalInstructions PersonalInstructions
	enterpriseConnectors EnterpriseConnectors
	platformTelemetry    PlatformTelemetry
	requirementSources   []RequirementSource
	trackerSources       TrackerRequirementSources
}

func New(config Config) *Handler {
	return &Handler{
		embeddingRequired:    config.EmbeddingRequired,
		onboarding:           config.Onboarding,
		onboardingConnectors: config.OnboardingConnectors,
		organizations:        config.Organizations,
		personalInstructions: config.PersonalInstructions,
		enterpriseConnectors: config.EnterpriseConnectors,
		platformTelemetry:    config.PlatformTelemetry,
		requirementSources:   AvailableRequirementSources(config.RequirementSources),
		trackerSources:       config.TrackerRequirementSources,
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/v1/auth/me":
		h.authMe(w, r)
	case "/api/v1/account/onboarding-requirements":
		h.onboardingRequirements(w, r)
	case "/api/v1/account/onboarding-get":
		h.onboardingGet(w, r)
	case "/api/v1/account/onboarding-save":
		h.onboardingSave(w, r)
	case "/api/v1/account/onboarding-hidden-connectors":
		h.onboardingHiddenConnectors(w, r)
	case "/api/v1/account/profile-get":
		h.accountProfileGet(w, r)
	case "/api/v1/account/profile-save":
		h.accountProfileSave(w, r)
	case "/api/v1/account/ai-instructions-get":
		h.personalInstructionsGet(w, r)
	case "/api/v1/account/ai-instructions-save":
		h.personalInstructionsSave(w, r)
	case "/api/v1/account/ai-instructions-history":
		h.personalInstructionsHistory(w, r)
	case "/api/v1/organization/list":
		h.organizationList(w, r)
	case "/api/v1/organization/create":
		h.organizationCreate(w, r)
	case "/api/v1/organization/archive":
		h.organizationArchive(w, r)
	case "/api/v1/workspace/list":
		h.workspaceList(w, r)
	case "/api/v1/workspace/get":
		h.workspaceSettingsGet(w, r)
	case "/api/v1/workspace/update":
		h.workspaceSettingsUpdate(w, r)
	case "/api/v1/workspace/create":
		h.workspaceCreate(w, r)
	case "/api/v1/workspace/archive":
		h.workspaceArchive(w, r)
	case "/api/v1/workspace/restore":
		h.workspaceRestore(w, r)
	case "/api/v1/team/list":
		h.teamList(w, r)
	case "/api/v1/team/create-account":
		h.teamCreateAccount(w, r)
	case "/api/v1/team/set-platform-role":
		h.teamSetPlatformRole(w, r)
	case "/api/v1/team/set-user-status":
		h.teamSetUserStatus(w, r)
	case "/api/v1/team/delete-user":
		h.teamDeleteUser(w, r)
	case "/api/v1/platform-telemetry/get":
		h.platformTelemetryGet(w, r)
	case "/api/v1/requirement-source/list-available":
		h.requirementSourceListAvailable(w, r)
	default:
		h.serveWorkspaceAccess(w, r)
	}
}

func (h *Handler) workspaceAccessGet(w http.ResponseWriter, r *http.Request) {
	principal, workspaceID, ok := h.workspaceQuery(w, r)
	if !ok {
		return
	}
	value, err := h.organizations.ListWorkspaceAccess(r.Context(), principal, workspaceID)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

type workspaceAccessCommand struct {
	WorkspaceID  string            `json:"workspaceId"`
	UserID       string            `json:"userId,omitempty"`
	InvitationID string            `json:"invitationId,omitempty"`
	Email        string            `json:"email,omitempty"`
	DisplayName  string            `json:"displayName,omitempty"`
	Role         iam.WorkspaceRole `json:"role,omitempty"`
}

func (h *Handler) workspaceAccessMemberCreate(w http.ResponseWriter, r *http.Request) {
	// Every outcome is non-cacheable because a successful response contains
	// the only plaintext copy of the generated initial password.
	w.Header().Set("Cache-Control", "no-store")
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.Email) == "" || strings.TrimSpace(input.DisplayName) == "" || input.Role == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	value, err := h.organizations.CreateWorkspaceMember(r.Context(), principal, input.WorkspaceID, input.Email, input.DisplayName, input.Role)
	if err != nil {
		if errors.Is(err, iam.ErrConflict) {
			response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "workspace_access.account_exists", Info: "该邮箱已存在账户，原密码未被修改。"})
			return
		}
		identityFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) workspaceAccessCandidates(w http.ResponseWriter, r *http.Request) {
	principal, workspaceID, ok := h.workspaceQuery(w, r)
	if !ok {
		return
	}
	result, err := h.organizations.ListWorkspaceCandidates(r.Context(), principal, workspaceID)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) workspaceAccessMemberAdd(w http.ResponseWriter, r *http.Request) {
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.UserID) == "" || input.Role == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	result, err := h.organizations.AddExistingWorkspaceMember(r.Context(), principal, input.WorkspaceID, input.UserID, input.Role)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.Created(w, r, result)
}

func (h *Handler) workspaceAccessCommand(w http.ResponseWriter, r *http.Request) (workspaceAccessCommand, iam.Principal, bool) {
	if !requireMethod(w, r, http.MethodPost) || !h.hasOrganizations(w, r) {
		return workspaceAccessCommand{}, iam.Principal{}, false
	}
	principal, ok := h.principal(w, r)
	if !ok {
		return workspaceAccessCommand{}, iam.Principal{}, false
	}
	var input workspaceAccessCommand
	if !jsonBody(w, r, &input) || strings.TrimSpace(input.WorkspaceID) == "" {
		return workspaceAccessCommand{}, iam.Principal{}, false
	}
	return input, principal, true
}

func (h *Handler) workspaceAccessInvite(w http.ResponseWriter, r *http.Request) {
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.Email) == "" || input.Role == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	value, err := h.organizations.InviteWorkspaceMember(r.Context(), principal, input.WorkspaceID, input.Email, input.Role)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) workspaceAccessMemberUpdate(w http.ResponseWriter, r *http.Request) {
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.UserID) == "" || input.Role == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	if err := h.organizations.UpdateWorkspaceMember(r.Context(), principal, input.WorkspaceID, input.UserID, input.Role); err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"updated": true})
}

func (h *Handler) workspaceAccessMemberRemove(w http.ResponseWriter, r *http.Request) {
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.UserID) == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	if err := h.organizations.RemoveWorkspaceMember(r.Context(), principal, input.WorkspaceID, input.UserID); err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}

func (h *Handler) workspaceAccessInvitationRevoke(w http.ResponseWriter, r *http.Request) {
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.InvitationID) == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	if err := h.organizations.RevokeWorkspaceInvitation(r.Context(), principal, input.WorkspaceID, input.InvitationID); err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"revoked": true})
}

func (h *Handler) authMe(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) || !validQuery(w, r, decode.Spec{}) {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok {
		return
	}
	response.OK(w, r, newAuthMeResponse(principal))
}

func (h *Handler) accountProfileGet(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) || !validQuery(w, r, decode.Spec{}) {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	value, err := h.organizations.GetAccountProfile(r.Context(), principal)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) accountProfileSave(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	var input saveAccountProfileRequest
	if !jsonBody(w, r, &input) {
		return
	}
	if input.Profile.TaskNotifications == nil || input.Profile.ApprovalNotifications == nil {
		invalidRequest(w, r)
		return
	}
	value, err := h.organizations.SaveAccountProfile(r.Context(), principal, iam.SaveAccountProfileInput{
		Profile:                input.Profile.accountProfile(),
		ChatDetailMode:         input.Profile.ChatDetailMode,
		GitCloneTimeoutMinutes: input.Profile.GitCloneTimeoutMinutes,
		ExpectedRevision:       input.ExpectedRevision,
		ExpectedUserRevision:   input.ExpectedUserRevision,
	})
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

// saveAccountProfileRequest deliberately omits server-managed user identity,
// revisions, and timestamps from the command body.
type saveAccountProfileRequest struct {
	Profile              accountProfileInput `json:"profile"`
	ExpectedRevision     uint64              `json:"expectedRevision"`
	ExpectedUserRevision uint64              `json:"expectedUserRevision"`
}

type accountProfileInput struct {
	ChatDetailMode         *string `json:"chatDetailMode"`
	GitCloneTimeoutMinutes *int    `json:"gitCloneTimeoutMinutes"`
	DisplayName            string  `json:"displayName"`
	Title                  string `json:"title,omitempty"`
	Department             string `json:"department,omitempty"`
	EmployeeID             string `json:"employeeId,omitempty"`
	Manager                string `json:"manager,omitempty"`
	Timezone               string `json:"timezone"`
	Language               string `json:"language"`
	Theme                  string `json:"theme"`
	TaskNotifications      *bool  `json:"taskNotifications"`
	ApprovalNotifications  *bool  `json:"approvalNotifications"`
}

func (input accountProfileInput) accountProfile() iam.AccountProfile {
	return iam.AccountProfile{
		DisplayName: input.DisplayName, Title: input.Title, Department: input.Department,
		EmployeeID: input.EmployeeID, Manager: input.Manager, Timezone: input.Timezone,
		Language: input.Language, Theme: input.Theme, TaskNotifications: *input.TaskNotifications,
		ApprovalNotifications: *input.ApprovalNotifications,
	}
}

type organizationListItem struct {
	iam.Organization
	MemberCount         int                                  `json:"memberCount"`
	EnterpriseProviders []enterpriseconnector.ProviderStatus `json:"enterpriseProviders"`
}

func (h *Handler) organizationList(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	values, ok := h.listQuery(w, r, decode.Spec{})
	if !ok {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	organizations, err := h.organizations.ListOrganizations(r.Context(), principal)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	items := make([]organizationListItem, 0, len(organizations))
	for _, organization := range organizations {
		item := organizationListItem{Organization: organization, EnterpriseProviders: []enterpriseconnector.ProviderStatus{}}
		if principal.CanAdministerOrganization(organization.ID) {
			item.MemberCount, err = h.organizations.CountOrganizationMembers(r.Context(), principal, organization.ID)
			if err != nil {
				identityFailure(w, r, err)
				return
			}
			if h.enterpriseConnectors != nil {
				item.EnterpriseProviders = h.enterpriseConnectors.ListProviderStatuses(r.Context(), organization.ID)
			}
		}
		items = append(items, item)
	}
	page, total := pageSlice(items, values)
	response.List(w, r, http.StatusOK, page, total)
}
func (h *Handler) organizationCreate(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.teamGovernor(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	var input struct {
		Slug         string `json:"slug"`
		Name         string `json:"name"`
		FirstAdminID string `json:"firstAdminId"`
	}
	if !jsonBody(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.FirstAdminID) == "" {
		input.FirstAdminID = principal.SubjectID
	}
	value, err := h.organizations.CreateOrganization(r.Context(), principal, iam.CreateOrganizationInput{Slug: input.Slug, Name: input.Name, FirstAdminID: input.FirstAdminID})
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}
func (h *Handler) organizationArchive(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.teamGovernor(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	var input organizationRevisionTarget
	if !jsonBody(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.OrganizationID) == "" {
		invalidRequest(w, r)
		return
	}
	value, err := h.organizations.ArchiveOrganization(r.Context(), principal, input.OrganizationID, input.ExpectedRevision)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) workspaceList(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	values, ok := h.listQuery(w, r, decode.Spec{})
	if !ok {
		return
	}
	principal, ok := h.platformOperator(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	result, err := h.organizations.ListWorkspaces(r.Context(), principal)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	page, total := pageSlice(result, values)
	response.List(w, r, http.StatusOK, page, total)
}
func (h *Handler) workspaceCreate(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.platformOperator(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	var input iam.CreateWorkspaceInput
	if !jsonBody(w, r, &input) {
		return
	}
	value, err := h.organizations.CreateWorkspace(r.Context(), principal, input)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}
func (h *Handler) workspaceArchive(w http.ResponseWriter, r *http.Request) {
	h.workspaceLifecycle(w, r, false)
}
func (h *Handler) workspaceRestore(w http.ResponseWriter, r *http.Request) {
	h.workspaceLifecycle(w, r, true)
}
func (h *Handler) workspaceLifecycle(w http.ResponseWriter, r *http.Request, restore bool) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.platformOperator(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	var input revisionTarget
	if !jsonBody(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.ID) == "" {
		invalidRequest(w, r)
		return
	}
	var value iam.Workspace
	var err error
	if restore {
		value, err = h.organizations.RestoreWorkspace(r.Context(), principal, input.ID, input.ExpectedRevision)
	} else {
		value, err = h.organizations.ArchiveWorkspace(r.Context(), principal, input.ID, input.ExpectedRevision)
	}
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) teamList(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	values, ok := h.listQuery(w, r, decode.Spec{})
	if !ok {
		return
	}
	principal, ok := h.teamGovernor(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	result, err := h.organizations.ListPlatformUsers(r.Context(), principal)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	page, total := pageSlice(result, values)
	response.List(w, r, http.StatusOK, page, total)
}
func (h *Handler) teamCreateAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.teamGovernor(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	var input struct {
		Email           string           `json:"email"`
		DisplayName     string           `json:"displayName"`
		PlatformRole    iam.PlatformRole `json:"platformRole"`
		InitialPassword string           `json:"initialPassword"`
	}
	if !jsonBody(w, r, &input) {
		return
	}
	result, err := h.organizations.CreatePlatformAccount(r.Context(), principal, input.Email, input.DisplayName, input.PlatformRole, input.InitialPassword)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.Created(w, r, result)
}

func (h *Handler) teamSetPlatformRole(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.teamGovernor(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	var input struct {
		UserID string           `json:"userId"`
		Role   iam.PlatformRole `json:"platformRole"`
	}
	if !jsonBody(w, r, &input) {
		return
	}
	if err := h.organizations.SetPlatformRole(r.Context(), principal, input.UserID, input.Role); err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"updated": true})
}
func (h *Handler) teamSetUserStatus(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.teamGovernor(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	var input struct {
		UserID string         `json:"userId"`
		Status iam.UserStatus `json:"status"`
	}
	if !jsonBody(w, r, &input) {
		return
	}
	if err := h.organizations.SetUserStatus(r.Context(), principal, input.UserID, input.Status); err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"updated": true})
}

func (h *Handler) teamDeleteUser(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.teamGovernor(w, r)
	if !ok || !h.hasOrganizations(w, r) {
		return
	}
	var input struct {
		UserID string `json:"userId"`
	}
	if !jsonBody(w, r, &input) {
		return
	}
	if err := h.organizations.DeleteUser(r.Context(), principal, input.UserID); err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}

func (h *Handler) platformTelemetryGet(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) || !validQuery(w, r, decode.Spec{}) {
		return
	}
	if _, ok := h.teamGovernor(w, r); !ok {
		return
	}
	if h.platformTelemetry == nil {
		unavailable(w, r)
		return
	}
	value, err := h.platformTelemetry.Snapshot(r.Context())
	if err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "platform.telemetry.unavailable", Info: "Platform telemetry is unavailable."})
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) requirementSourceListAvailable(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	values, ok := h.listQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId"}}})
	if !ok {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok {
		return
	}
	sources := append([]RequirementSource(nil), h.requirementSources...)
	workspaceID := values.String("workspaceId")
	if workspaceID != "" {
		if _, err := authz.RequireWorkspace(r.Context(), workspaceID); err != nil {
			authFailure(w, r, err)
			return
		}
		if h.enterpriseConnectors != nil {
			organizationID := ""
			for _, membership := range principal.Memberships {
				if membership.WorkspaceID == workspaceID {
					organizationID = membership.OrganizationID
					break
				}
			}
			for _, status := range h.enterpriseConnectors.ListProviderStatuses(r.Context(), organizationID) {
				if status.Active && status.ContentGrantEnabled {
					sources = append(sources, RequirementSource{ID: status.ID})
				}
			}
		}
	}
	// tracker Connector 是部署级目录，与 workspaceId 无关：已启用的 provider
	// （如 linear）对任何登录用户都可作为任务需求来源。
	sources = append(sources, h.trackerRequirementSources(r.Context())...)
	normalized := AvailableRequirementSources(sourceIDs(sources))
	page, total := pageSlice(normalized, values)
	response.List(w, r, http.StatusOK, page, total)
}

type revisionTarget struct {
	ID               string `json:"workspaceId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type organizationRevisionTarget struct {
	OrganizationID   string `json:"organizationId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

func (h *Handler) listQuery(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, bool) {
	spec.Fields = append(spec.Fields, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	values, err := decode.Query(r, spec)
	if err != nil {
		invalidRequest(w, r)
		return decode.Values{}, false
	}
	if _, err = values.Pagination(); err != nil {
		invalidRequest(w, r)
		return decode.Values{}, false
	}
	return values, true
}
func pageSlice[T any](items []T, values decode.Values) ([]T, int) {
	page, _ := values.Pagination()
	total := len(items)
	start := (page.Page - 1) * page.Size
	if start >= total {
		return []T{}, total
	}
	end := start + page.Size
	if end > total {
		end = total
	}
	return items[start:end], total
}
func sourceIDs(sources []RequirementSource) []string {
	ids := make([]string, 0, len(sources))
	for _, source := range sources {
		ids = append(ids, source.ID)
	}
	return ids
}
func (h *Handler) principal(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	principal, err := authz.Principal(r.Context())
	if err != nil {
		authFailure(w, r, err)
		return iam.Principal{}, false
	}
	return principal, true
}
func (h *Handler) platformOperator(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	principal, ok := h.principal(w, r)
	if !ok {
		return iam.Principal{}, false
	}
	if !principal.CanOperatePlatform() {
		authFailure(w, r, authz.ErrForbidden)
		return iam.Principal{}, false
	}
	return principal, true
}
func (h *Handler) teamGovernor(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	principal, ok := h.principal(w, r)
	if !ok {
		return iam.Principal{}, false
	}
	if !principal.CanGovernTeam() {
		authFailure(w, r, authz.ErrForbidden)
		return iam.Principal{}, false
	}
	return principal, true
}
func (h *Handler) hasOrganizations(w http.ResponseWriter, r *http.Request) bool {
	if h.organizations != nil {
		return true
	}
	unavailable(w, r)
	return false
}
func requireMethod(w http.ResponseWriter, r *http.Request, want string) bool {
	if r.Method == want {
		return true
	}
	w.Header().Set("Allow", want)
	response.Failure(w, r, response.Fault{Status: http.StatusMethodNotAllowed, Code: "http.method_not_allowed", Info: "HTTP method is not allowed for this operation."})
	return false
}
func validQuery(w http.ResponseWriter, r *http.Request, spec decode.Spec) bool {
	if _, err := decode.Query(r, spec); err != nil {
		invalidRequest(w, r)
		return false
	}
	return true
}
func jsonBody(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := decode.JSONBody(r, target, decode.DefaultBodyLimit); err != nil {
		invalidRequest(w, r)
		return false
	}
	return true
}
func invalidRequest(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "http.invalid_request", Info: "Request does not match this operation contract."})
}
func unavailable(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "identity.unavailable", Info: "Identity service is unavailable."})
}
func authFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, authz.ErrUnauthenticated) {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return
	}
	response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "auth.forbidden", Info: "You are not allowed to perform this operation."})
}
func identityFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, iam.ErrForbidden), errors.Is(err, iam.ErrAuthenticationFailed):
		authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, iam.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "identity.not_found", Info: "The requested identity resource was not found."})
	case errors.Is(err, iam.ErrConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "identity.conflict", Info: "The identity resource has changed; refresh and retry."})
	case errors.Is(err, iam.ErrLastWorkspaceAdmin):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "workspace_access.last_admin", Info: "The workspace must retain an administrator."})
	case errors.Is(err, iam.ErrInvalid):
		response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "identity.invalid", Info: "The identity request is invalid."})
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "identity.operation_failed", Info: "The identity operation failed."})
	}
}
