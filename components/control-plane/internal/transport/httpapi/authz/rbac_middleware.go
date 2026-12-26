package authz

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const maxWorkspacePeekBytes = 64 << 10

// RBACMiddleware enforces fine-grained declarative route permissions using authorizer.
// Callers may supply skip to bypass routes handled by machine OpenAPI key authorization.
func RBACMiddleware(authorizer rbac.Authorizer, skip func(*http.Request) bool, next http.Handler) http.Handler {
	if authorizer == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, rule, enforce := shouldEnforceRBAC(r, skip)
		if !enforce {
			next.ServeHTTP(w, r)
			return
		}
		grant, hasGrant, allowed, err := authorizeRequest(r.Context(), r, authorizer, principal, rule)
		if err != nil {
			response.Failure(w, r, response.Fault{
				Status: http.StatusInternalServerError,
				Code:   "rbac.evaluation_failed",
				Info:   "Authorization check failed.",
			})
			return
		}
		if !allowed {
			response.Failure(w, r, response.Fault{
				Status: http.StatusForbidden,
				Code:   "rbac.forbidden",
				Info:   "Forbidden: missing required permission.",
			})
			return
		}
		if hasGrant {
			next.ServeHTTP(w, r.WithContext(applyVerifiedGrant(r.Context(), grant)))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func applyVerifiedGrant(ctx context.Context, grant rbacGrant) context.Context {
	ctx = withRBACGrant(ctx, grant.scope, grant.permission)
	if kind, ok := identityGrantKind(grant.permission); ok {
		wsID := ""
		if grant.scope.Type == rbac.ScopeWorkspace {
			wsID = grant.scope.WorkspaceID
		}
		ctx = iam.WithAuthorizerGrant(ctx, kind, wsID)
	}
	if delScope := deleteScopeForPermission(grant.permission); delScope != iam.DeleteScopeNone {
		ctx = iam.WithDeleteScope(ctx, grant.scope.WorkspaceID, delScope)
	}
	return ctx
}

func identityGrantKind(perm rbac.Permission) (iam.ScopeGrantKind, bool) {
	switch perm {
	case rbac.PermPlatformUsersRead:
		return iam.GrantPlatformUsersRead, true
	case rbac.PermPlatformUsersManage:
		return iam.GrantPlatformUsersManage, true
	case rbac.PermPlatformWorkspacesRead:
		return iam.GrantPlatformWorkspacesRead, true
	case rbac.PermPlatformWorkspacesManage:
		return iam.GrantPlatformWorkspacesManage, true
	case rbac.PermPlatformCapabilitiesManage:
		return iam.GrantPlatformCapabilitiesManage, true
	case rbac.PermWorkspaceSettingsRead:
		return iam.GrantWorkspaceSettingsRead, true
	case rbac.PermWorkspaceSettingsManage:
		return iam.GrantWorkspaceSettingsManage, true
	case rbac.PermWorkspaceMembersRead:
		return iam.GrantWorkspaceMembersRead, true
	case rbac.PermWorkspaceMembersManage:
		return iam.GrantWorkspaceMembersManage, true
	default:
		return "", false
	}
}

func deleteScopeForPermission(perm rbac.Permission) iam.DeleteScope {
	s := string(perm)
	if strings.HasSuffix(s, ":delete_any") {
		return iam.DeleteScopeAny
	}
	if strings.HasSuffix(s, ":delete_own") {
		return iam.DeleteScopeOwn
	}
	return iam.DeleteScopeNone
}

func orderPermissionsBroadestFirst(perms []rbac.Permission) []rbac.Permission {
	if len(perms) <= 1 {
		return perms
	}
	out := make([]rbac.Permission, len(perms))
	copy(out, perms)
	slices.SortStableFunc(out, func(a, b rbac.Permission) int {
		return permissionBreadth(b) - permissionBreadth(a)
	})
	return out
}

func permissionBreadth(perm rbac.Permission) int {
	if d := deleteScopeForPermission(perm); d != iam.DeleteScopeNone {
		return int(d)
	}
	s := string(perm)
	if strings.HasSuffix(s, ":read_any") || strings.HasSuffix(s, ":manage") {
		return int(iam.DeleteScopeAny)
	}
	if strings.HasSuffix(s, ":read_own") {
		return int(iam.DeleteScopeOwn)
	}
	return int(iam.DeleteScopeNone)
}

func shouldEnforceRBAC(r *http.Request, skip func(*http.Request) bool) (iam.Principal, routePolicy, bool) {
	if skip != nil && skip(r) {
		return iam.Principal{}, routePolicy{}, false
	}
	rule, matched := lookupRoutePolicy(r.Method, r.URL.Path)
	if !matched {
		return iam.Principal{}, routePolicy{}, false
	}
	principal, ok := iam.PrincipalFromContext(r.Context())
	if !ok || strings.TrimSpace(principal.SubjectID) == "" || principal.IsService() {
		return iam.Principal{}, routePolicy{}, false
	}
	return principal, rule, true
}

func authorizeRequest(ctx context.Context, r *http.Request, authorizer rbac.Authorizer, principal iam.Principal, rule routePolicy) (rbacGrant, bool, bool, error) {
	ordered := orderPermissionsBroadestFirst(rule.anyOf)
	if rule.scope == rbac.ScopePlatform {
		return evaluateAnyOf(ctx, authorizer, principal, rbac.Scope{Type: rbac.ScopePlatform}, ordered)
	}
	if wsID := extractWorkspaceID(r); wsID != "" {
		return evaluateAnyOf(ctx, authorizer, principal, rbac.Scope{Type: rbac.ScopeWorkspace, WorkspaceID: wsID}, ordered)
	}
	matchedPerm, allowed, err := findAnyWorkspacePermission(ctx, authorizer, principal, ordered)
	if err != nil || !allowed {
		return rbacGrant{}, false, allowed, err
	}
	return rbacGrant{scope: rbac.Scope{Type: rbac.ScopeWorkspace}, permission: matchedPerm}, true, true, nil
}

func evaluateAnyOf(ctx context.Context, authorizer rbac.Authorizer, principal iam.Principal, scope rbac.Scope, perms []rbac.Permission) (rbacGrant, bool, bool, error) {
	for _, perm := range perms {
		var resource rbac.ResourceAttrs
		if isOwnScopedPermission(perm) {
			// Transport middleware runs before loading resource ownership from DB;
			// pass SubjectID to check capability here while services enforce owner checks.
			resource.OwnerUserID = principal.SubjectID
		}
		dec, err := authorizer.Evaluate(ctx, rbac.CheckRequest{
			Principal:  principal,
			Scope:      scope,
			Permission: perm,
			Resource:   resource,
		})
		if err != nil {
			return rbacGrant{}, false, false, err
		}
		if dec.Allowed {
			return rbacGrant{scope: scope, permission: perm}, true, true, nil
		}
	}
	return rbacGrant{}, false, false, nil
}

func isOwnScopedPermission(perm rbac.Permission) bool {
	s := string(perm)
	return strings.HasSuffix(s, ":delete_own") || strings.HasSuffix(s, ":read_own") || strings.HasSuffix(s, ":manage_own")
}

func findAnyWorkspacePermission(ctx context.Context, authorizer rbac.Authorizer, principal iam.Principal, perms []rbac.Permission) (rbac.Permission, bool, error) {
	eff, err := authorizer.Effective(ctx, principal)
	if err != nil {
		return "", false, err
	}
	for _, candidate := range perms {
		if slices.Contains(eff.GlobalWorkspacePermissions, candidate) {
			return candidate, true, nil
		}
		for _, grant := range eff.Workspaces {
			if slices.Contains(grant.Permissions, candidate) {
				return candidate, true, nil
			}
		}
	}
	return "", false, nil
}

func extractWorkspaceID(r *http.Request) string {
	if wsID := strings.TrimSpace(r.PathValue("workspaceId")); wsID != "" {
		return wsID
	}
	if wsID := workspaceIDFromPath(r.URL.Path); wsID != "" {
		return wsID
	}
	if wsID := strings.TrimSpace(r.URL.Query().Get("workspaceId")); wsID != "" {
		return wsID
	}
	return peekWorkspaceIDFromJSON(r)
}

func workspaceIDFromPath(path string) string {
	const prefix = "/api/v1/workspaces/"
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(path, prefix)
	if idx := strings.IndexByte(rest, '/'); idx >= 0 {
		rest = rest[:idx]
	}
	return strings.TrimSpace(rest)
}

type workspaceIDEnvelope struct {
	WorkspaceID string `json:"workspaceId"`
	Connector   *struct {
		WorkspaceID string `json:"workspaceId"`
	} `json:"connector"`
}

func peekWorkspaceIDFromJSON(r *http.Request) string {
	if r.Body == nil || r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodDelete {
		return ""
	}
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(ct, "application/json") {
		return ""
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, maxWorkspacePeekBytes))
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(buf), r.Body))
	if err != nil || len(buf) == 0 {
		return ""
	}
	var env workspaceIDEnvelope
	if json.Unmarshal(buf, &env) != nil {
		return ""
	}
	if wsID := strings.TrimSpace(env.WorkspaceID); wsID != "" {
		return wsID
	}
	if env.Connector != nil {
		return strings.TrimSpace(env.Connector.WorkspaceID)
	}
	return ""
}
