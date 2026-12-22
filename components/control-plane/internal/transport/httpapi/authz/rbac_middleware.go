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
			next.ServeHTTP(w, r.WithContext(withRBACGrant(r.Context(), grant.scope, grant.permission)))
			return
		}
		next.ServeHTTP(w, r)
	})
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
	if rule.scope == rbac.ScopePlatform {
		return evaluateAnyOf(ctx, authorizer, principal, rbac.Scope{Type: rbac.ScopePlatform}, rule.anyOf)
	}
	if wsID := extractWorkspaceID(r); wsID != "" {
		return evaluateAnyOf(ctx, authorizer, principal, rbac.Scope{Type: rbac.ScopeWorkspace, WorkspaceID: wsID}, rule.anyOf)
	}
	allowed, err := hasAnyWorkspacePermission(ctx, authorizer, principal, rule.anyOf)
	return rbacGrant{}, false, allowed, err
}

func evaluateAnyOf(ctx context.Context, authorizer rbac.Authorizer, principal iam.Principal, scope rbac.Scope, perms []rbac.Permission) (rbacGrant, bool, bool, error) {
	for _, perm := range perms {
		dec, err := authorizer.Evaluate(ctx, rbac.CheckRequest{
			Principal:  principal,
			Scope:      scope,
			Permission: perm,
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

func hasAnyWorkspacePermission(ctx context.Context, authorizer rbac.Authorizer, principal iam.Principal, perms []rbac.Permission) (bool, error) {
	eff, err := authorizer.Effective(ctx, principal)
	if err != nil {
		return false, err
	}
	if containsAnyPermission(eff.GlobalWorkspacePermissions, perms) {
		return true, nil
	}
	for _, grant := range eff.Workspaces {
		if containsAnyPermission(grant.Permissions, perms) {
			return true, nil
		}
	}
	return false, nil
}

func containsAnyPermission(have, want []rbac.Permission) bool {
	for _, candidate := range want {
		if slices.Contains(have, candidate) {
			return true
		}
	}
	return false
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
	return strings.TrimSpace(env.WorkspaceID)
}
