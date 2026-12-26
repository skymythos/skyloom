package authz

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
)

type stubAuthorizer struct {
	allow map[rbac.Permission]bool
	eff   rbac.EffectivePermissions
}

func (s stubAuthorizer) Evaluate(_ context.Context, req rbac.CheckRequest) (rbac.Decision, error) {
	if s.allow[req.Permission] {
		return rbac.Decision{Allowed: true}, nil
	}
	return rbac.Decision{Allowed: false, Reason: rbac.ReasonMissingPermission, Missing: req.Permission}, nil
}

func (s stubAuthorizer) Effective(_ context.Context, _ iam.Principal) (rbac.EffectivePermissions, error) {
	return s.eff, nil
}

func TestRBACMiddlewareEnforcesCustomWorkspaceRole(t *testing.T) {
	authz := stubAuthorizer{
		allow: map[rbac.Permission]bool{rbac.PermWorkflowFlowWrite: true},
	}
	var observedBody string
	handler := RBACMiddleware(authz, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		observedBody = string(raw)
		if _, err := RequireWorkspaceWriter(r.Context(), "ws-1"); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	principal := iam.Principal{
		SubjectID:    "u-custom",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{UserID: "u-custom", WorkspaceID: "ws-1", Role: iam.WorkspaceViewer}},
	}

	payload := `{"workspaceId":"ws-1","name":"demo"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/flow/save-draft", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(iam.WithPrincipal(req.Context(), principal))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowed flow write, got %d body=%s", rec.Code, rec.Body.String())
	}
	if observedBody != payload {
		t.Fatalf("expected restored body %q, got %q", payload, observedBody)
	}

	for _, deniedPath := range []string{"/api/v1/knowledge-base/create", "/api/v1/employees/save"} {
		dReq := httptest.NewRequest(http.MethodPost, deniedPath, bytes.NewBufferString(payload))
		dReq.Header.Set("Content-Type", "application/json")
		dReq = dReq.WithContext(iam.WithPrincipal(dReq.Context(), principal))
		dRec := httptest.NewRecorder()
		handler.ServeHTTP(dRec, dReq)
		if dRec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s, got %d", deniedPath, dRec.Code)
		}
		var env struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(dRec.Body.Bytes(), &env)
		if env.Code != "rbac.forbidden" {
			t.Fatalf("expected rbac.forbidden for %s, got %q", deniedPath, env.Code)
		}
	}
}

func TestRBACMiddlewareEnforcesCustomPlatformRoleAndGrantBridge(t *testing.T) {
	authz := stubAuthorizer{
		allow: map[rbac.Permission]bool{rbac.PermPlatformAIGatewayManage: true},
	}
	handler := RBACMiddleware(authz, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := RequirePlatformOperator(r.Context()); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	principal := iam.Principal{
		SubjectID:    "u-ai-ops",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
	}

	okReq := httptest.NewRequest(http.MethodPost, "/api/v1/llm-gateway/save", nil)
	okReq = okReq.WithContext(iam.WithPrincipal(okReq.Context(), principal))
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowed platform AI gateway manage, got %d", okRec.Code)
	}

	denyReq := httptest.NewRequest(http.MethodPost, "/api/v1/team/create-account", nil)
	denyReq = denyReq.WithContext(iam.WithPrincipal(denyReq.Context(), principal))
	denyRec := httptest.NewRecorder()
	handler.ServeHTTP(denyRec, denyReq)
	if denyRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for denied team create, got %d", denyRec.Code)
	}
}

func TestRBACMiddlewareMissingWorkspaceUsesEffectiveFailClosed(t *testing.T) {
	principal := iam.Principal{SubjectID: "u-1", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember}
	deniedHandler := RBACMiddleware(stubAuthorizer{}, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-base/archive", bytes.NewBufferString(`{"knowledgeBaseId":"kb-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(iam.WithPrincipal(req.Context(), principal))
	rec := httptest.NewRecorder()
	deniedHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected fail-closed 403 when missing workspaceId and no grant, got %d", rec.Code)
	}

	allowedHandler := RBACMiddleware(stubAuthorizer{
		eff: rbac.EffectivePermissions{
			Workspaces: map[string]rbac.WorkspaceGrant{
				"ws-1": {Permissions: []rbac.Permission{rbac.PermKnowledgeBaseDeleteOwn}},
			},
		},
	}, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-base/archive", bytes.NewBufferString(`{"knowledgeBaseId":"kb-1"}`))
	req2.Header.Set("Content-Type", "application/json")
	req2 = req2.WithContext(iam.WithPrincipal(req2.Context(), principal))
	allowedHandler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 when effective permissions contain delete_own, got %d", rec2.Code)
	}
}

func TestRBACMiddlewareSkipsMachineAndServicePrincipals(t *testing.T) {
	called := 0
	denyAll := stubAuthorizer{}
	handler := RBACMiddleware(denyAll, func(r *http.Request) bool {
		return r.Header.Get("X-Machine") == "1"
	}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	}))

	machineReq := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-base/create", nil)
	machineReq.Header.Set("X-Machine", "1")
	machineRec := httptest.NewRecorder()
	handler.ServeHTTP(machineRec, machineReq)
	if machineRec.Code != http.StatusOK || called != 1 {
		t.Fatalf("expected machine caller bypassed, code=%d called=%d", machineRec.Code, called)
	}

	svcReq := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-base/create", nil)
	svcReq = svcReq.WithContext(iam.WithPrincipal(svcReq.Context(), iam.Principal{
		SubjectID: "svc-1",
		Status:    iam.UserActive,
		Kind:      iam.UserKindService,
	}))
	svcRec := httptest.NewRecorder()
	handler.ServeHTTP(svcRec, svcReq)
	if svcRec.Code != http.StatusOK || called != 2 {
		t.Fatalf("expected service principal bypassed, code=%d called=%d", svcRec.Code, called)
	}
}

func TestRBACMiddlewareStaticCEBuiltinCompatibility(t *testing.T) {
	authz := rbac.NewStaticAuthorizer(rbac.EditionCE)
	handler := RBACMiddleware(authz, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	cases := []struct {
		name   string
		p      iam.Principal
		method string
		path   string
		body   string
		want   int
	}{
		{
			name:   "viewer can read flows",
			p:      iam.Principal{SubjectID: "v", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember, Memberships: []iam.Membership{{UserID: "v", WorkspaceID: "ws-1", Role: iam.WorkspaceViewer}}},
			method: http.MethodGet, path: "/api/v1/flow/list?workspaceId=ws-1", want: http.StatusOK,
		},
		{
			name:   "viewer cannot create task",
			p:      iam.Principal{SubjectID: "v", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember, Memberships: []iam.Membership{{UserID: "v", WorkspaceID: "ws-1", Role: iam.WorkspaceViewer}}},
			method: http.MethodPost, path: "/api/v1/task/create", body: `{"workspaceId":"ws-1"}`, want: http.StatusForbidden,
		},
		{
			name:   "member can create task",
			p:      iam.Principal{SubjectID: "m", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember, Memberships: []iam.Membership{{UserID: "m", WorkspaceID: "ws-1", Role: iam.WorkspaceMember}}},
			method: http.MethodPost, path: "/api/v1/task/create", body: `{"workspaceId":"ws-1"}`, want: http.StatusOK,
		},
		{
			name:   "ops can save llm gateway",
			p:      iam.Principal{SubjectID: "o", Status: iam.UserActive, PlatformRole: iam.PlatformRoleOperations},
			method: http.MethodPost, path: "/api/v1/llm-gateway/save", want: http.StatusOK,
		},
		{
			name:   "ops cannot delete user",
			p:      iam.Principal{SubjectID: "o", Status: iam.UserActive, PlatformRole: iam.PlatformRoleOperations},
			method: http.MethodPost, path: "/api/v1/team/delete-user", want: http.StatusForbidden,
		},
		{
			name:   "member directory stays open",
			p:      iam.Principal{SubjectID: "v", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember, Memberships: []iam.Membership{{UserID: "v", WorkspaceID: "ws-1", Role: iam.WorkspaceViewer}}},
			method: http.MethodGet, path: "/api/v1/workspace-access/member-directory?workspaceId=ws-1", want: http.StatusOK,
		},
		{
			name:   "personal environment stays open",
			p:      iam.Principal{SubjectID: "v", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember},
			method: http.MethodGet, path: "/api/v1/environment-config/personal-environment", want: http.StatusOK,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader
			if tc.body != "" {
				body = bytes.NewBufferString(tc.body)
			}
			req := httptest.NewRequest(tc.method, tc.path, body)
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			req = req.WithContext(iam.WithPrincipal(req.Context(), tc.p))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d want %d body=%s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestRBACMiddlewareInjectsIdentityGrantsAndDeleteScope(t *testing.T) {
	// 1. Narrow platform.users:read role gets GrantPlatformUsersRead and is denied create-account.
	readUserAuthz := stubAuthorizer{allow: map[rbac.Permission]bool{rbac.PermPlatformUsersRead: true}}
	var gotPlatformReadGrant bool
	h1 := RBACMiddleware(readUserAuthz, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPlatformReadGrant = iam.HasAuthorizerGrant(r.Context(), iam.GrantPlatformUsersRead, "")
		w.WriteHeader(http.StatusOK)
	}))
	p := iam.Principal{SubjectID: "u-ro", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember}
	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/team/list", nil)
	req1 = req1.WithContext(iam.WithPrincipal(req1.Context(), p))
	rec1 := httptest.NewRecorder()
	h1.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK || !gotPlatformReadGrant {
		t.Fatalf("expected 200 and GrantPlatformUsersRead, code=%d grant=%t", rec1.Code, gotPlatformReadGrant)
	}
	reqDeny := httptest.NewRequest(http.MethodPost, "/api/v1/team/create-account", nil)
	reqDeny = reqDeny.WithContext(iam.WithPrincipal(reqDeny.Context(), p))
	recDeny := httptest.NewRecorder()
	h1.ServeHTTP(recDeny, reqDeny)
	if recDeny.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for create-account with only read grant, got %d", recDeny.Code)
	}

	// 2. Narrow delete_own vs delete_any (both explicit workspaceId and Effective fallback).
	ownOnly := stubAuthorizer{allow: map[rbac.Permission]bool{rbac.PermKnowledgeBaseDeleteOwn: true}}
	hOwn := RBACMiddleware(ownOnly, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if iam.CanMaintainResourceContext(r.Context(), p, "ws-1", "u-other") {
			http.Error(w, "should not delete other", http.StatusForbidden)
			return
		}
		if !iam.CanMaintainResourceContext(r.Context(), p, "ws-1", "u-ro") {
			http.Error(w, "should delete own", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	reqOwn := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-base/archive", bytes.NewBufferString(`{"workspaceId":"ws-1"}`))
	reqOwn.Header.Set("Content-Type", "application/json")
	reqOwn = reqOwn.WithContext(iam.WithPrincipal(reqOwn.Context(), p))
	recOwn := httptest.NewRecorder()
	hOwn.ServeHTTP(recOwn, reqOwn)
	if recOwn.Code != http.StatusOK {
		t.Fatalf("delete_own check failed: code=%d body=%s", recOwn.Code, recOwn.Body.String())
	}

	// Effective fallback without workspaceId prefers delete_any over delete_own.
	bothEff := stubAuthorizer{eff: rbac.EffectivePermissions{
		Workspaces: map[string]rbac.WorkspaceGrant{
			"ws-1": {Permissions: []rbac.Permission{rbac.PermKnowledgeBaseDeleteOwn, rbac.PermKnowledgeBaseDeleteAny}},
		},
	}}
	hAny := RBACMiddleware(bothEff, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !iam.CanMaintainResourceContext(r.Context(), p, "ws-1", "u-other") {
			http.Error(w, "delete_any should allow deleting other resource", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	reqAny := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-base/archive", bytes.NewBufferString(`{"knowledgeBaseId":"kb-1"}`))
	reqAny.Header.Set("Content-Type", "application/json")
	reqAny = reqAny.WithContext(iam.WithPrincipal(reqAny.Context(), p))
	recAny := httptest.NewRecorder()
	hAny.ServeHTTP(recAny, reqAny)
	if recAny.Code != http.StatusOK {
		t.Fatalf("delete_any fallback check failed: code=%d body=%s", recAny.Code, recAny.Body.String())
	}

	// 3. Narrow platform.workspaces:read gets GrantPlatformWorkspacesRead and is denied create.
	readWsAuthz := stubAuthorizer{allow: map[rbac.Permission]bool{rbac.PermPlatformWorkspacesRead: true}}
	var gotWsReadGrant bool
	hWs := RBACMiddleware(readWsAuthz, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotWsReadGrant = iam.HasAuthorizerGrant(r.Context(), iam.GrantPlatformWorkspacesRead, "") && HasPlatformGrant(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	reqWsList := httptest.NewRequest(http.MethodGet, "/api/v1/workspace/list", nil)
	reqWsList = reqWsList.WithContext(iam.WithPrincipal(reqWsList.Context(), p))
	recWsList := httptest.NewRecorder()
	hWs.ServeHTTP(recWsList, reqWsList)
	if recWsList.Code != http.StatusOK || !gotWsReadGrant {
		t.Fatalf("expected 200 and GrantPlatformWorkspacesRead, code=%d grant=%t", recWsList.Code, gotWsReadGrant)
	}
	reqWsCreate := httptest.NewRequest(http.MethodPost, "/api/v1/workspace/create", nil)
	reqWsCreate = reqWsCreate.WithContext(iam.WithPrincipal(reqWsCreate.Context(), p))
	recWsCreate := httptest.NewRecorder()
	hWs.ServeHTTP(recWsCreate, reqWsCreate)
	if recWsCreate.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for workspace/create with only read grant, got %d", recWsCreate.Code)
	}

	// 4. observability.content:read_any takes precedence over read_own in grant ordering.
	obsAuthz := stubAuthorizer{allow: map[rbac.Permission]bool{
		rbac.PermObservabilityContentReadOwn: true,
		rbac.PermObservabilityContentReadAny: true,
	}}
	var gotObsAny bool
	hObs := RBACMiddleware(obsAuthz, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotObsAny = HasWorkspaceGrant(r.Context(), "ws-1", rbac.PermObservabilityContentReadAny)
		w.WriteHeader(http.StatusOK)
	}))
	reqObs := httptest.NewRequest(http.MethodPost, "/api/v1/observability/task-content", bytes.NewBufferString(`{"workspaceId":"ws-1","taskId":"t-1","reveal":true}`))
	reqObs.Header.Set("Content-Type", "application/json")
	reqObs = reqObs.WithContext(iam.WithPrincipal(reqObs.Context(), p))
	recObs := httptest.NewRecorder()
	hObs.ServeHTTP(recObs, reqObs)
	if recObs.Code != http.StatusOK || !gotObsAny {
		t.Fatalf("expected 200 and read_any grant, code=%d grant=%t", recObs.Code, gotObsAny)
	}
}

func TestRBACMiddlewareOwnScopeWithRealStaticAuthorizer(t *testing.T) {
	realAuthz := rbac.NewStaticAuthorizer(rbac.EditionEE)
	var gotScope iam.DeleteScope
	handler := RBACMiddleware(realAuthz, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotScope = iam.DeleteScopeFor(r.Context(), "ws-1")
		w.WriteHeader(http.StatusOK)
	}))

	run := func(role iam.WorkspaceRole) int {
		gotScope = iam.DeleteScopeNone
		p := iam.Principal{
			SubjectID:    "u-1",
			Status:       iam.UserActive,
			PlatformRole: iam.PlatformRoleMember,
			WorkspaceIDs: []string{"ws-1"},
			Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: role}},
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/cowork/definition-delete", bytes.NewBufferString(`{"workspaceId":"ws-1","definitionId":"flow-1"}`))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(iam.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := run(iam.WorkspaceMember); code != http.StatusOK || gotScope != iam.DeleteScopeOwn {
		t.Fatalf("member delete_own: code=%d scope=%v want 200 DeleteScopeOwn", code, gotScope)
	}
	if code := run(iam.WorkspaceAdmin); code != http.StatusOK || gotScope != iam.DeleteScopeAny {
		t.Fatalf("admin delete_any: code=%d scope=%v want 200 DeleteScopeAny", code, gotScope)
	}
	if code := run(iam.WorkspaceViewer); code != http.StatusForbidden {
		t.Fatalf("viewer delete: code=%d want 403", code)
	}
}

func TestRBACMiddlewareMemoryDistillationCE(t *testing.T) {
	ceAuthz := rbac.NewStaticAuthorizer(rbac.EditionCE)
	var gotGrant bool
	handler := RBACMiddleware(ceAuthz, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotGrant = iam.HasAuthorizerGrant(r.Context(), iam.GrantPlatformCapabilitiesManage, "")
		w.WriteHeader(http.StatusOK)
	}))

	run := func(method, path string, role iam.PlatformRole) int {
		gotGrant = false
		p := iam.Principal{SubjectID: "u-ce", Status: iam.UserActive, PlatformRole: role}
		req := httptest.NewRequest(method, path, nil)
		req = req.WithContext(iam.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/memory-distillation/get"},
		{http.MethodPost, "/api/v1/memory-distillation/save"},
	} {
		if code := run(tc.method, tc.path, iam.PlatformRoleAdmin); code != http.StatusOK || !gotGrant {
			t.Fatalf("%s %s ce admin: code=%d grant=%t want 200 true", tc.method, tc.path, code, gotGrant)
		}
		if code := run(tc.method, tc.path, iam.PlatformRoleOperations); code != http.StatusForbidden {
			t.Fatalf("%s %s ce operations: code=%d want 403", tc.method, tc.path, code)
		}
	}
}

func TestRBACMiddlewareCECoreRoutesAndEEBoundaries(t *testing.T) {
	ceAuthz := rbac.NewStaticAuthorizer(rbac.EditionCE)
	handler := RBACMiddleware(ceAuthz, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	run := func(method, path, body string, role iam.WorkspaceRole) int {
		p := iam.Principal{
			SubjectID: "u-ce", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
			WorkspaceIDs: []string{"ws-1"}, Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: role}},
		}
		var req *http.Request
		if body != "" {
			req = httptest.NewRequest(method, path, bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
		} else {
			req = httptest.NewRequest(method, path, nil)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.WithContext(iam.WithPrincipal(req.Context(), p)))
		return rec.Code
	}
	for _, tc := range []struct {
		name, method, path, body string
		role                     iam.WorkspaceRole
		want                     int
	}{
		{"ce runs-list member", http.MethodGet, "/api/v1/observability/runs-list?workspaceId=ws-1", "", iam.WorkspaceMember, http.StatusOK},
		{"ce sessions-list admin", http.MethodGet, "/api/v1/observability/sessions-list?workspaceId=ws-1", "", iam.WorkspaceAdmin, http.StatusOK},
		{"ce experience resource-save", http.MethodPost, "/api/v1/experience/resource-save", `{"workspaceId":"ws-1","kind":"knowledge_base","resourceId":"kb-1"}`, iam.WorkspaceMember, http.StatusOK},
		{"ce im-bindings write", http.MethodPost, "/api/v1/autopilot/agents/ma-1/im-bindings", `{"workspaceId":"ws-1"}`, iam.WorkspaceMember, http.StatusOK},
		{"ce task-trace denied", http.MethodPost, "/api/v1/observability/task-trace", `{"workspaceId":"ws-1","taskId":"t-1"}`, iam.WorkspaceAdmin, http.StatusForbidden},
		{"ce im-quota denied", http.MethodPut, "/api/v1/autopilot/agents/ma-1/im-quota", `{"workspaceId":"ws-1"}`, iam.WorkspaceAdmin, http.StatusForbidden},
	} {
		if got := run(tc.method, tc.path, tc.body, tc.role); got != tc.want {
			t.Fatalf("%s: got %d want %d", tc.name, got, tc.want)
		}
	}
}

func TestRBACMiddlewareWorkspaceGovernanceRoutes(t *testing.T) {
	realAuthz := rbac.NewStaticAuthorizer(rbac.EditionEE)
	handler := RBACMiddleware(realAuthz, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !iam.HasAuthorizerGrant(r.Context(), iam.GrantWorkspaceSettingsManage, "ws-1") {
			http.Error(w, "missing GrantWorkspaceSettingsManage", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	run := func(path, body string, role iam.WorkspaceRole) int {
		p := iam.Principal{
			SubjectID: "u-ws", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
			WorkspaceIDs: []string{"ws-1"}, Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: role}},
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.WithContext(iam.WithPrincipal(req.Context(), p)))
		return rec.Code
	}
	for _, tc := range []struct {
		name, path, body string
		role             iam.WorkspaceRole
		want             int
	}{
		{"model-policy-save admin", "/api/v1/governance/model-policy-save", `{"workspaceId":"ws-1","modelKey":"gw:m"}`, iam.WorkspaceAdmin, http.StatusOK},
		{"model-policy-save member denied", "/api/v1/governance/model-policy-save", `{"workspaceId":"ws-1","modelKey":"gw:m"}`, iam.WorkspaceMember, http.StatusForbidden},
		{"model-default-select admin", "/api/v1/governance/model-default-select", `{"workspaceId":"ws-1","modelKey":"gw:m"}`, iam.WorkspaceAdmin, http.StatusOK},
		{"model-default-select member denied", "/api/v1/governance/model-default-select", `{"workspaceId":"ws-1","modelKey":"gw:m"}`, iam.WorkspaceMember, http.StatusForbidden},
		{"connector-save nested workspace admin", "/api/v1/governance/connector-save", `{"connector":{"workspaceId":"ws-1","id":"c-1"}}`, iam.WorkspaceAdmin, http.StatusOK},
		{"connector-save nested workspace member denied", "/api/v1/governance/connector-save", `{"connector":{"workspaceId":"ws-1","id":"c-1"}}`, iam.WorkspaceMember, http.StatusForbidden},
		{"connector-delete admin", "/api/v1/governance/connector-delete", `{"workspaceId":"ws-1","connectorId":"c-1"}`, iam.WorkspaceAdmin, http.StatusOK},
	} {
		if got := run(tc.path, tc.body, tc.role); got != tc.want {
			t.Fatalf("%s: got %d want %d", tc.name, got, tc.want)
		}
	}
}
