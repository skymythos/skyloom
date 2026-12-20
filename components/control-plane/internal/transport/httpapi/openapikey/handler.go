// Package openapikeyhttp 提供平台统一 OpenAPI Key 的管理端 HTTP 接口与外部机器凭据双模鉴权网关。
package openapikeyhttp

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// ManagementPrefix 定义 OpenAPI Key 管理接口统一前缀。
const ManagementPrefix = "/api/v1/openapi-keys/"

// Handler 提供控制台管理 OpenAPI Key 所需的全部浏览器会话接口。
type Handler struct {
	Service openapikey.Service
}

// Paths 返回管理处理器支持的完整 HTTP 路径清单。
func (Handler) Paths() []string {
	return []string{
		ManagementPrefix + "scope-catalog",
		ManagementPrefix + "list",
		ManagementPrefix + "get",
		ManagementPrefix + "events",
		ManagementPrefix + "create",
		ManagementPrefix + "update",
		ManagementPrefix + "renew",
		ManagementPrefix + "rotate",
		ManagementPrefix + "revoke",
		ManagementPrefix + "rebind-owner",
	}
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "openapikey.forbidden", Info: "Machine OpenAPI keys cannot manage keys."})
		return
	}
	routes := map[string]http.HandlerFunc{
		http.MethodGet + " scope-catalog": h.scopeCatalog,
		http.MethodGet + " list":          h.list,
		http.MethodGet + " get":           h.get,
		http.MethodGet + " events":        h.events,
		http.MethodPost + " create":       h.create,
		http.MethodPost + " update":       h.update,
		http.MethodPost + " renew":        h.renew,
		http.MethodPost + " rotate":       h.rotate,
		http.MethodPost + " revoke":       h.revoke,
		http.MethodPost + " rebind-owner": h.rebindOwner,
	}
	op := strings.TrimPrefix(r.URL.Path, ManagementPrefix)
	fn, ok := routes[r.Method+" "+op]
	if !ok {
		http.NotFound(w, r)
		return
	}
	fn(w, r)
}

func (h Handler) scopeCatalog(w http.ResponseWriter, r *http.Request) {
	principal, ok := sessionPrincipal(w, r)
	if !ok {
		return
	}
	catalog, err := h.Service.ScopeCatalog(r.Context(), principal, r.URL.Query().Get("workspaceId"))
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, catalog)
}

func (h Handler) list(w http.ResponseWriter, r *http.Request) {
	principal, ok := sessionPrincipal(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	keys, err := h.Service.List(r.Context(), principal, q.Get("workspaceId"), openapikey.ListFilter{
		Domain:       openapikey.Domain(strings.TrimSpace(q.Get("domain"))),
		ResourceType: openapikey.ResourceType(strings.TrimSpace(q.Get("resourceType"))),
		ResourceID:   strings.TrimSpace(q.Get("resourceId")),
		Status:       openapikey.Status(strings.TrimSpace(q.Get("status"))),
		Query:        q.Get("query"),
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, keys, len(keys))
}

func (h Handler) get(w http.ResponseWriter, r *http.Request) {
	principal, ok := sessionPrincipal(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	key, err := h.Service.Get(r.Context(), principal, q.Get("workspaceId"), q.Get("keyId"))
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, key)
}

func (h Handler) events(w http.ResponseWriter, r *http.Request) {
	principal, ok := sessionPrincipal(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			fail(w, r, openapikey.ErrInvalid)
			return
		}
		limit = parsed
	}
	items, err := h.Service.ListEvents(r.Context(), principal, q.Get("workspaceId"), q.Get("keyId"), limit)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, items, len(items))
}

type createBody struct {
	WorkspaceID   string             `json:"workspaceId"`
	Name          string             `json:"name"`
	Description   string             `json:"description"`
	ExpiresInDays *int               `json:"expiresInDays"`
	ExpiresAt     *time.Time         `json:"expiresAt"`
	Grants        []openapikey.Grant `json:"grants"`
}

func serveJSONCommand[Req, Res any](w http.ResponseWriter, r *http.Request, created bool, run func(context.Context, iam.Principal, Req) (Res, error)) {
	principal, ok := sessionPrincipal(w, r)
	if !ok {
		return
	}
	var body Req
	if !decodeJSON(w, r, &body) {
		return
	}
	res, err := run(r.Context(), principal, body)
	if err != nil {
		fail(w, r, err)
		return
	}
	if created {
		response.Created(w, r, res)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) create(w http.ResponseWriter, r *http.Request) {
	serveJSONCommand(w, r, true, func(ctx context.Context, p iam.Principal, body createBody) (openapikey.CreatedKey, error) {
		return h.Service.Create(ctx, p, openapikey.CreateInput{
			WorkspaceID: body.WorkspaceID, Name: body.Name, Description: body.Description,
			ExpiresInDays: body.ExpiresInDays, ExpiresAt: body.ExpiresAt, Grants: body.Grants,
		})
	})
}

type updateBody struct {
	WorkspaceID      string             `json:"workspaceId"`
	KeyID            string             `json:"keyId"`
	ExpectedRevision int64              `json:"expectedRevision"`
	Name             string             `json:"name"`
	Description      string             `json:"description"`
	Grants           []openapikey.Grant `json:"grants"`
}

func (h Handler) update(w http.ResponseWriter, r *http.Request) {
	serveJSONCommand(w, r, false, func(ctx context.Context, p iam.Principal, body updateBody) (openapikey.Key, error) {
		return h.Service.Update(ctx, p, openapikey.UpdateInput{
			WorkspaceID: body.WorkspaceID, KeyID: body.KeyID, ExpectedRevision: body.ExpectedRevision,
			Name: body.Name, Description: body.Description, Grants: body.Grants,
		})
	})
}

type renewBody struct {
	WorkspaceID      string     `json:"workspaceId"`
	KeyID            string     `json:"keyId"`
	ExpectedRevision int64      `json:"expectedRevision"`
	ExpiresInDays    *int       `json:"expiresInDays"`
	ExpiresAt        *time.Time `json:"expiresAt"`
}

func (h Handler) renew(w http.ResponseWriter, r *http.Request) {
	serveJSONCommand(w, r, false, func(ctx context.Context, p iam.Principal, body renewBody) (openapikey.Key, error) {
		return h.Service.Renew(ctx, p, openapikey.RenewInput{
			WorkspaceID: body.WorkspaceID, KeyID: body.KeyID, ExpectedRevision: body.ExpectedRevision,
			ExpiresInDays: body.ExpiresInDays, ExpiresAt: body.ExpiresAt,
		})
	})
}

func (h Handler) rotate(w http.ResponseWriter, r *http.Request) {
	serveJSONCommand(w, r, false, func(ctx context.Context, p iam.Principal, body renewBody) (openapikey.CreatedKey, error) {
		return h.Service.Rotate(ctx, p, openapikey.RotateInput{
			WorkspaceID: body.WorkspaceID, KeyID: body.KeyID, ExpectedRevision: body.ExpectedRevision,
			ExpiresInDays: body.ExpiresInDays, ExpiresAt: body.ExpiresAt,
		})
	})
}

type targetBody struct {
	WorkspaceID      string `json:"workspaceId"`
	KeyID            string `json:"keyId"`
	ExpectedRevision int64  `json:"expectedRevision"`
}

func (h Handler) revoke(w http.ResponseWriter, r *http.Request) {
	principal, ok := sessionPrincipal(w, r)
	if !ok {
		return
	}
	var body targetBody
	if !decodeJSON(w, r, &body) {
		return
	}
	revoked, err := h.Service.Revoke(r.Context(), principal, body.WorkspaceID, body.KeyID, body.ExpectedRevision)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, revoked)
}

func (h Handler) rebindOwner(w http.ResponseWriter, r *http.Request) {
	principal, ok := sessionPrincipal(w, r)
	if !ok {
		return
	}
	var body targetBody
	if !decodeJSON(w, r, &body) {
		return
	}
	rebound, err := h.Service.RebindOwner(r.Context(), principal, body.WorkspaceID, body.KeyID, body.ExpectedRevision)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, rebound)
}

func sessionPrincipal(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	principal, err := authz.Principal(r.Context())
	if err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return iam.Principal{}, false
	}
	return principal, true
}

func decodeJSON[T any](w http.ResponseWriter, r *http.Request, target *T) bool {
	decoded, err := decode.JSONMaxBytes[T](w, r, decode.DefaultBodyLimit)
	if err != nil {
		fail(w, r, openapikey.ErrInvalid)
		return false
	}
	*target = decoded
	return true
}

var openAPIKeyErrorRules = []response.ErrorRule{
	response.Rule(openapikey.ErrForbidden, http.StatusForbidden, "openapikey.forbidden", "OpenAPI key access denied."),
	response.Rule(openapikey.ErrNotFound, http.StatusNotFound, "openapikey.not_found", "OpenAPI key not found."),
	response.Rule(openapikey.ErrInvalidExpiry, http.StatusBadRequest, "openapikey.invalid_expiry", "OpenAPI key expiry must be between 1 and 365 days."),
	response.Rule(openapikey.ErrInvalid, http.StatusBadRequest, "openapikey.invalid", "Invalid OpenAPI key request."),
	response.Rule(openapikey.ErrLimitReached, http.StatusConflict, "openapikey.limit_reached", "Workspace active OpenAPI key limit reached."),
	response.Rule(openapikey.ErrRevokedImmutable, http.StatusConflict, "openapikey.revoked_immutable", "Revoked OpenAPI key cannot be modified or renewed."),
	response.Rule(openapikey.ErrConflict, http.StatusConflict, "openapikey.conflict", "OpenAPI key revision conflict."),
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	defaultFault := response.Fault{Status: http.StatusInternalServerError, Code: "openapikey.failed", Info: "OpenAPI key operation failed."}
	response.WriteMappedError(w, r, err, defaultFault, openAPIKeyErrorRules...)
}
