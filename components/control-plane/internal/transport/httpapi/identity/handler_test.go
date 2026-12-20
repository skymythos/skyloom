package identityhttp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/telemetry"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
)

func TestIdentityHTTPAdapterQueryCommandContract(t *testing.T) {
	t.Parallel()
	service := &fakeOrganizations{}
	handler := New(Config{
		Organizations:        service,
		RequirementSources:   []string{"lark", "lark", "unsupported"},
		EnterpriseConnectors: fakeConnectors{},
		PlatformTelemetry:    fakeTelemetry{},
	})
	admin := iam.Principal{SubjectID: "admin-1", Email: "admin@example.com", DisplayName: "Admin", PlatformRole: iam.PlatformRoleAdmin, Roles: []iam.Role{iam.RoleSystemAdmin}, WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", OrganizationID: "org-a", Role: iam.WorkspaceAdmin}}}
	member := iam.Principal{SubjectID: "member-1", WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", OrganizationID: "org-a", Role: iam.WorkspaceMember}}}

	t.Run("auth me only accepts an authenticated empty query", func(t *testing.T) {
		response := serve(handler, http.MethodGet, "/api/v1/auth/me", "", iam.Principal{})
		assertEnvelope(t, response, http.StatusUnauthorized, "auth.unauthenticated")

		response = serve(handler, http.MethodGet, "/api/v1/auth/me?unexpected=1", "", admin)
		assertEnvelope(t, response, http.StatusBadRequest, "http.invalid_request")

		response = serve(handler, http.MethodGet, "/api/v1/auth/me", "", admin)
		body := assertEnvelope(t, response, http.StatusOK, "ok")
		if body.Data.(map[string]any)["userId"] != "admin-1" {
			t.Fatalf("auth data = %#v", body.Data)
		}
	})

	t.Run("profile query and command use the shared envelope and strict body", func(t *testing.T) {
		response := serve(handler, http.MethodGet, "/api/v1/account/profile-get", "", member)
		assertEnvelope(t, response, http.StatusOK, "ok")
		response = serve(handler, http.MethodPost, "/api/v1/account/profile-save", `{"profile":{"displayName":"Member","timezone":"Asia/Shanghai","language":"zh-CN","theme":"light","taskNotifications":true,"approvalNotifications":true},"expectedRevision":1,"expectedUserRevision":2,"unexpected":true}`, member)
		assertEnvelope(t, response, http.StatusBadRequest, "http.invalid_request")
		response = serve(handler, http.MethodPost, "/api/v1/account/profile-save", `{"profile":{"userId":"user-1","displayName":"Member","timezone":"Asia/Shanghai","language":"zh-CN","theme":"light","taskNotifications":true,"approvalNotifications":true},"expectedRevision":1,"expectedUserRevision":2}`, member)
		assertEnvelope(t, response, http.StatusBadRequest, "http.invalid_request")
		response = serve(handler, http.MethodPost, "/api/v1/account/profile-save", `{"profile":{"displayName":"Member","timezone":"Asia/Shanghai","language":"zh-CN","theme":"light","taskNotifications":true,"approvalNotifications":true},"expectedRevision":1,"expectedUserRevision":2}`, member)
		assertEnvelope(t, response, http.StatusOK, "ok")
		response = serve(handler, http.MethodPost, "/api/v1/account/profile-save", `{"profile":{"displayName":"Member","timezone":"Asia/Shanghai","language":"zh-CN","theme":"light","taskNotifications":true,"approvalNotifications":true,"gitCloneTimeoutMinutes":1.5},"expectedRevision":1,"expectedUserRevision":2}`, member)
		assertEnvelope(t, response, http.StatusBadRequest, "http.invalid_request")
		if !service.profileSaved {
			t.Fatal("profile save was not called")
		}
		response = serve(handler, http.MethodPost, "/api/v1/organization/archive", `{"organizationId":`, admin)
		assertEnvelope(t, response, http.StatusBadRequest, "http.invalid_request")
	})

	t.Run("lists paginate with exact totals", func(t *testing.T) {
		response := serve(handler, http.MethodGet, "/api/v1/organization/list?page=2&size=1", "", admin)
		body := assertEnvelope(t, response, http.StatusOK, "ok")
		if body.Total == nil || *body.Total != 2 {
			t.Fatalf("organization list total = %#v", body.Total)
		}
		if len(body.Data.([]any)) != 1 || body.Data.([]any)[0].(map[string]any)["id"] != "org-b" {
			t.Fatalf("organization page = %#v", body.Data)
		}
		response = serve(handler, http.MethodGet, "/api/v1/requirement-source/list-available?workspaceId=workspace-a&page=1&size=20", "", member)
		body = assertEnvelope(t, response, http.StatusOK, "ok")
		if body.Total == nil || *body.Total != 3 {
			t.Fatalf("requirement sources = %#v", body)
		}
	})

	t.Run("admin operations are direct HTTP commands", func(t *testing.T) {
		for _, path := range []string{"/api/v1/workspace/list", "/api/v1/team/list", "/api/v1/platform-telemetry/get"} {
			response := serve(handler, http.MethodGet, path, "", member)
			assertEnvelope(t, response, http.StatusForbidden, "auth.forbidden")
		}
		for _, command := range []struct {
			path, body string
			status     int
		}{
			{"/api/v1/organization/create", `{"slug":"org-c","name":"Org C"}`, http.StatusCreated},
			{"/api/v1/organization/archive", `{"organizationId":"org-a","expectedRevision":1}`, http.StatusOK},
			{"/api/v1/workspace/create", `{"organizationId":"org-a","name":"Workspace C","region":"local"}`, http.StatusCreated},
			{"/api/v1/workspace/archive", `{"workspaceId":"workspace-a","expectedRevision":1}`, http.StatusOK},
			{"/api/v1/workspace/restore", `{"workspaceId":"workspace-a","expectedRevision":2}`, http.StatusOK},
			{"/api/v1/team/set-platform-role", `{"userId":"member-1","platformRole":"operations"}`, http.StatusOK},
			{"/api/v1/team/set-user-status", `{"userId":"member-1","status":"suspended"}`, http.StatusOK},
		} {
			response := serve(handler, http.MethodPost, command.path, command.body, admin)
			assertEnvelope(t, response, command.status, "ok")
		}
		response := serve(handler, http.MethodGet, "/api/v1/workspace/list?page=1&size=20", "", admin)
		assertEnvelope(t, response, http.StatusOK, "ok")
		response = serve(handler, http.MethodGet, "/api/v1/team/list?page=1&size=20", "", admin)
		assertEnvelope(t, response, http.StatusOK, "ok")
		response = serve(handler, http.MethodGet, "/api/v1/platform-telemetry/get", "", admin)
		assertEnvelope(t, response, http.StatusOK, "ok")
	})

	t.Run("workspace query rejects cross workspace scope", func(t *testing.T) {
		response := serve(handler, http.MethodGet, "/api/v1/requirement-source/list-available?workspaceId=workspace-b", "", member)
		assertEnvelope(t, response, http.StatusForbidden, "auth.forbidden")
	})

	t.Run("workspace access uses query and POST commands", func(t *testing.T) {
		response := serve(handler, http.MethodGet, "/api/v1/workspace-access/get?workspaceId=workspace-a", "", admin)
		assertEnvelope(t, response, http.StatusOK, "ok")
		assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/workspace-access/candidates?workspaceId=workspace-a", "", admin), http.StatusOK, "ok")
		for _, command := range []struct {
			path, body string
			status     int
		}{
			{"/api/v1/workspace-access/invite", `{"workspaceId":"workspace-a","email":"new@example.com","role":"workspace_member"}`, http.StatusCreated},
			{"/api/v1/workspace-access/member-create", `{"workspaceId":"workspace-a","email":"new@example.com","displayName":"New Member","role":"workspace_member"}`, http.StatusCreated},
			{"/api/v1/workspace-access/member-add", `{"workspaceId":"workspace-a","userId":"member-1","role":"workspace_member"}`, http.StatusCreated},
			{"/api/v1/workspace-access/member-update", `{"workspaceId":"workspace-a","userId":"member-1","role":"workspace_viewer"}`, http.StatusOK},
			{"/api/v1/workspace-access/member-remove", `{"workspaceId":"workspace-a","userId":"member-1"}`, http.StatusOK},
			{"/api/v1/workspace-access/invitation-revoke", `{"workspaceId":"workspace-a","invitationId":"invite-1"}`, http.StatusOK},
		} {
			response = serve(handler, http.MethodPost, command.path, command.body, admin)
			assertEnvelope(t, response, command.status, "ok")
			if command.path == "/api/v1/workspace-access/member-create" && response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("member-create Cache-Control = %q", response.Header().Get("Cache-Control"))
			}
		}
		service.createMemberErr = iam.ErrConflict
		response = serve(handler, http.MethodPost, "/api/v1/workspace-access/member-create", `{"workspaceId":"workspace-a","email":"existing@example.com","displayName":"Existing","role":"workspace_member"}`, admin)
		body := assertEnvelope(t, response, http.StatusConflict, "workspace_access.account_exists")
		if body.Info != "该邮箱已存在账户，原密码未被修改。" || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("member-create conflict = %#v Cache-Control=%q", body, response.Header().Get("Cache-Control"))
		}
		service.createMemberErr = nil
		response = serve(handler, http.MethodDelete, "/api/v1/workspace-access/member-remove", "", admin)
		assertEnvelope(t, response, http.StatusMethodNotAllowed, "http.method_not_allowed")
	})
}

func TestTeamDeleteUserHTTPContract(t *testing.T) {
	handler := New(Config{Organizations: &fakeOrganizations{}})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	member := iam.Principal{SubjectID: "member", PlatformRole: iam.PlatformRoleMember}
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/team/delete-user", "", admin), http.StatusMethodNotAllowed, "http.method_not_allowed")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/team/delete-user", `{"userId":"target"}`, member), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/team/delete-user", `{"userId":"target","extra":true}`, admin), http.StatusBadRequest, "http.invalid_request")
	body := assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/team/delete-user", `{"userId":"target"}`, admin), http.StatusOK, "ok")
	if body.Data.(map[string]any)["deleted"] != true {
		t.Fatalf("delete response=%#v", body.Data)
	}
}

func TestTeamCreateAccountHTTPContract(t *testing.T) {
	handler := New(Config{Organizations: &fakeOrganizations{}})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	member := iam.Principal{SubjectID: "member", PlatformRole: iam.PlatformRoleMember}
	path := "/api/v1/team/create-account"
	assertEnvelope(t, serve(handler, http.MethodPost, path, `{"email":"new@example.com","displayName":"New","platformRole":"member"}`, member), http.StatusForbidden, "auth.forbidden")
	response := serve(handler, http.MethodPost, path, `{"email":"new@example.com","displayName":"New","platformRole":"member"}`, admin)
	assertEnvelope(t, response, http.StatusCreated, "ok")
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control=%q", response.Header().Get("Cache-Control"))
	}
}

type testEnvelope struct {
	Code  string `json:"code"`
	Info  string `json:"info"`
	Data  any    `json:"data"`
	Total *int   `json:"total"`
}

func serve(handler http.Handler, method, target, body string, principal iam.Principal) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if principal.SubjectID != "" {
		request = request.WithContext(iam.WithPrincipal(request.Context(), principal))
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func assertEnvelope(t *testing.T, response *httptest.ResponseRecorder, wantStatus int, wantCode string) testEnvelope {
	t.Helper()
	if response.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", response.Code, wantStatus, response.Body.String())
	}
	var body testEnvelope
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid envelope: %v; body=%s", err, response.Body.String())
	}
	if body.Code != wantCode {
		t.Fatalf("code = %q, want %q; body=%s", body.Code, wantCode, response.Body.String())
	}
	return body
}

type fakeOrganizations struct {
	profileSaved    bool
	createMemberErr error
}

func (f *fakeOrganizations) CreateOrganization(context.Context, iam.Principal, iam.CreateOrganizationInput) (iam.Organization, error) {
	return iam.Organization{ID: "org-c"}, nil
}
func (f *fakeOrganizations) ListOrganizations(context.Context, iam.Principal) ([]iam.Organization, error) {
	return []iam.Organization{{ID: "org-a"}, {ID: "org-b"}}, nil
}
func (f *fakeOrganizations) CountOrganizationMembers(context.Context, iam.Principal, string) (int, error) {
	return 1, nil
}
func (f *fakeOrganizations) ArchiveOrganization(context.Context, iam.Principal, string, uint64) (iam.Organization, error) {
	return iam.Organization{ID: "org-a"}, nil
}
func (f *fakeOrganizations) ListWorkspaces(context.Context, iam.Principal) ([]iam.Workspace, error) {
	return []iam.Workspace{{ID: "workspace-a"}}, nil
}
func (f *fakeOrganizations) CreateWorkspace(context.Context, iam.Principal, iam.CreateWorkspaceInput) (iam.Workspace, error) {
	return iam.Workspace{ID: "workspace-c"}, nil
}
func (f *fakeOrganizations) ArchiveWorkspace(context.Context, iam.Principal, string, uint64) (iam.Workspace, error) {
	return iam.Workspace{ID: "workspace-a"}, nil
}
func (f *fakeOrganizations) RestoreWorkspace(context.Context, iam.Principal, string, uint64) (iam.Workspace, error) {
	return iam.Workspace{ID: "workspace-a"}, nil
}
func (f *fakeOrganizations) GetAccountProfile(context.Context, iam.Principal) (iam.AccountProfile, error) {
	return iam.AccountProfile{UserID: "member-1"}, nil
}
func (f *fakeOrganizations) SaveAccountProfile(_ context.Context, _ iam.Principal, input iam.SaveAccountProfileInput) (iam.AccountProfile, error) {
	f.profileSaved = true
	return input.Profile, nil
}
func (f *fakeOrganizations) ListPlatformUsers(context.Context, iam.Principal) ([]iam.PlatformUserView, error) {
	return []iam.PlatformUserView{{UserID: "member-1"}}, nil
}
func (f *fakeOrganizations) CreatePlatformAccount(context.Context, iam.Principal, string, string, iam.PlatformRole, string) (iam.PlatformAccountCreationResult, error) {
	return iam.PlatformAccountCreationResult{User: iam.PlatformUserView{UserID: "new-user"}}, nil
}
func (f *fakeOrganizations) SetPlatformRole(context.Context, iam.Principal, string, iam.PlatformRole) error {
	return nil
}
func (f *fakeOrganizations) SetUserStatus(context.Context, iam.Principal, string, iam.UserStatus) error {
	return nil
}
func (f *fakeOrganizations) DeleteUser(context.Context, iam.Principal, string) error { return nil }
func (f *fakeOrganizations) ListWorkspaceAccess(context.Context, iam.Principal, string) (iam.WorkspaceAccess, error) {
	return iam.WorkspaceAccess{Members: []iam.WorkspaceMemberView{}, Invitations: []iam.WorkspaceInvitation{}}, nil
}
func (f *fakeOrganizations) InviteWorkspaceMember(context.Context, iam.Principal, string, string, iam.WorkspaceRole) (iam.InvitationResult, error) {
	return iam.InvitationResult{Invitation: iam.WorkspaceInvitation{ID: "invite-1"}, Token: "one-time-token"}, nil
}
func (f *fakeOrganizations) CreateWorkspaceMember(context.Context, iam.Principal, string, string, string, iam.WorkspaceRole) (iam.WorkspaceMemberCreationResult, error) {
	if f.createMemberErr != nil {
		return iam.WorkspaceMemberCreationResult{}, f.createMemberErr
	}
	return iam.WorkspaceMemberCreationResult{Member: iam.WorkspaceMemberView{UserID: "new-user"}, InitialPassword: "one-time-password"}, nil
}
func (f *fakeOrganizations) ListWorkspaceCandidates(context.Context, iam.Principal, string) ([]iam.WorkspaceCandidate, error) {
	return []iam.WorkspaceCandidate{{UserID: "member-1"}}, nil
}
func (f *fakeOrganizations) AddExistingWorkspaceMember(context.Context, iam.Principal, string, string, iam.WorkspaceRole) (iam.WorkspaceMemberView, error) {
	return iam.WorkspaceMemberView{UserID: "member-1"}, nil
}
func (f *fakeOrganizations) UpdateWorkspaceMember(context.Context, iam.Principal, string, string, iam.WorkspaceRole) error {
	return nil
}
func (f *fakeOrganizations) RemoveWorkspaceMember(context.Context, iam.Principal, string, string) error {
	return nil
}
func (f *fakeOrganizations) RevokeWorkspaceInvitation(context.Context, iam.Principal, string, string) error {
	return nil
}

type fakeConnectors struct{}

func (fakeConnectors) ListProviderStatuses(context.Context, string) []enterpriseconnector.ProviderStatus {
	return []enterpriseconnector.ProviderStatus{{ID: "lark", Active: true, ContentGrantEnabled: true}}
}

type fakeTelemetry struct{}

func (fakeTelemetry) Snapshot(context.Context) (platformtelemetry.Snapshot, error) {
	return platformtelemetry.Snapshot{CollectedAt: time.Unix(0, 0).UTC()}, nil
}

func TestAccountCloneTimeoutHTTPPreservesLegacySave(t *testing.T) {
	repo := identitytest.NewMemoryRepository()
	now := time.Now().UTC()
	user := iam.User{ID: "member-http", Email: "member-http@example.com", DisplayName: "Member", Status: iam.UserActive, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := repo.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Organizations: iam.NewService(repo)})
	principal := iam.Principal{SubjectID: user.ID}
	save := func(field string, revision, userRevision int) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"profile":{"displayName":"Member","timezone":"Asia/Shanghai","language":"zh-CN","theme":"light","taskNotifications":true,"approvalNotifications":true%s},"expectedRevision":%d,"expectedUserRevision":%d}`, field, revision, userRevision)
		return serve(handler, http.MethodPost, "/api/v1/account/profile-save", body, principal)
	}
	first := assertEnvelope(t, save(`,"gitCloneTimeoutMinutes":45`, 0, 1), http.StatusOK, "ok").Data.(map[string]any)
	if first["gitCloneTimeoutMinutes"] != float64(45) {
		t.Fatalf("first=%v", first)
	}
	legacy := assertEnvelope(t, save("", 1, 2), http.StatusOK, "ok").Data.(map[string]any)
	if legacy["gitCloneTimeoutMinutes"] != float64(45) {
		t.Fatalf("legacy=%v", legacy)
	}
	for _, field := range []string{`,"gitCloneTimeoutMinutes":-1`, `,"gitCloneTimeoutMinutes":1441`, `,"gitCloneTimeoutMinutes":1.5`} {
		response := save(field, 2, 3)
		if response.Code != http.StatusBadRequest && response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid %s: %d %s", field, response.Code, response.Body.String())
		}
	}
	current := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/account/profile-get", "", principal), http.StatusOK, "ok").Data.(map[string]any)
	if current["gitCloneTimeoutMinutes"] != float64(45) || current["revision"] != float64(2) {
		t.Fatalf("after invalid=%v", current)
	}
	reset := assertEnvelope(t, save(`,"gitCloneTimeoutMinutes":0`, 2, 3), http.StatusOK, "ok").Data.(map[string]any)
	if reset["gitCloneTimeoutMinutes"] != float64(0) {
		t.Fatalf("reset=%v", reset)
	}
}

func TestAccountChatDetailModeHTTPPreservesLegacySave(t *testing.T) {
	repo := identitytest.NewMemoryRepository()
	now := time.Now().UTC()
	user := iam.User{ID: "member-chat-mode", Email: "member-chat-mode@example.com", DisplayName: "Member", Status: iam.UserActive, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := repo.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Organizations: iam.NewService(repo)})
	principal := iam.Principal{SubjectID: user.ID}
	save := func(field string, revision, userRevision int) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"profile":{"displayName":"Member","timezone":"Asia/Shanghai","language":"zh-CN","theme":"light","taskNotifications":true,"approvalNotifications":true%s},"expectedRevision":%d,"expectedUserRevision":%d}`, field, revision, userRevision)
		return serve(handler, http.MethodPost, "/api/v1/account/profile-save", body, principal)
	}
	initial := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/account/profile-get", "", principal), http.StatusOK, "ok").Data.(map[string]any)
	if initial["chatDetailMode"] != "verbose" {
		t.Fatalf("initial=%v", initial)
	}
	first := assertEnvelope(t, save(`,"chatDetailMode":"default"`, 0, 1), http.StatusOK, "ok").Data.(map[string]any)
	if first["chatDetailMode"] != "default" {
		t.Fatalf("first=%v", first)
	}
	legacy := assertEnvelope(t, save("", 1, 2), http.StatusOK, "ok").Data.(map[string]any)
	if legacy["chatDetailMode"] != "default" {
		t.Fatalf("legacy=%v", legacy)
	}
	for _, field := range []string{`,"chatDetailMode":"compact"`, `,"chatDetailMode":""`, `,"chatDetailMode":123`} {
		response := save(field, 2, 3)
		if response.Code != http.StatusBadRequest && response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid %s: %d %s", field, response.Code, response.Body.String())
		}
	}
	current := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/account/profile-get", "", principal), http.StatusOK, "ok").Data.(map[string]any)
	if current["chatDetailMode"] != "default" || current["revision"] != float64(2) {
		t.Fatalf("after invalid=%v", current)
	}
	reset := assertEnvelope(t, save(`,"chatDetailMode":"verbose"`, 2, 3), http.StatusOK, "ok").Data.(map[string]any)
	if reset["chatDetailMode"] != "verbose" {
		t.Fatalf("reset=%v", reset)
	}
}
