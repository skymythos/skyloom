// Package skybotcapabilities 提供用户级 SkyBot Skill / MCP 安装与同步的控制台 HTTP 接口。
package skybotcapabilities

import (
	"context"
	"errors"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotcapabilities"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// Prefix 定义 SkyBot 能力管理接口的统一路径前缀。
const Prefix = "/api/v1/skybot/capabilities/"

// Service 定义处理器依赖的 SkyBot 个人能力管理领域能力。
type Service interface {
	List(ctx context.Context, principal iam.Principal, workspaceID string) (domain.Snapshot, error)
	Install(ctx context.Context, principal iam.Principal, request domain.InstallRequest) (domain.Snapshot, error)
	Toggle(ctx context.Context, principal iam.Principal, kind, capabilityID string, enabled bool, workspaceID string) (domain.Snapshot, error)
	Uninstall(ctx context.Context, principal iam.Principal, kind, capabilityID, workspaceID string) (domain.Snapshot, error)
	Sync(ctx context.Context, principal iam.Principal, workspaceID string) (domain.Snapshot, error)
}

// Handler 提供控制台查询、安装、启停、卸载和同步 SkyBot Skill/MCP 的 HTTP 入口。
type Handler struct {
	Service Service
}

// New 创建 SkyBot 个人能力管理 HTTP 处理器。
func New(service Service) Handler {
	return Handler{Service: service}
}

// Paths 返回处理器注册的完整 HTTP 路径清单。
func (Handler) Paths() []string {
	return []string{
		Prefix + "list",
		Prefix + "install",
		Prefix + "toggle",
		Prefix + "uninstall",
		Prefix + "sync",
	}
}

// ServeHTTP 按方法与子路径分发 SkyBot 能力管理请求，并拒绝机器 OpenAPI Key 调用。
func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "skybot_capabilities.forbidden", Info: "Machine OpenAPI keys cannot manage personal SkyBot capabilities."})
		return
	}
	routes := map[string]http.HandlerFunc{
		http.MethodGet + " list":       h.list,
		http.MethodPost + " install":   h.install,
		http.MethodPost + " toggle":    h.toggle,
		http.MethodPost + " uninstall": h.uninstall,
		http.MethodPost + " sync":      h.sync,
	}
	op := strings.TrimPrefix(r.URL.Path, Prefix)
	fn, ok := routes[r.Method+" "+op]
	if !ok {
		http.NotFound(w, r)
		return
	}
	fn(w, r)
}

func (h Handler) list(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.sessionPrincipal(w, r)
	if !ok {
		return
	}
	workspaceID := strings.TrimSpace(r.URL.Query().Get("workspaceId"))
	snapshot, err := h.Service.List(r.Context(), principal, workspaceID)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, normalizeSnapshot(snapshot))
}

type installBody struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Enabled     *bool  `json:"enabled"`
}

func (h Handler) install(w http.ResponseWriter, r *http.Request) {
	serveCommand(h, w, r, func(ctx context.Context, principal iam.Principal, body installBody) (domain.Snapshot, error) {
		return h.Service.Install(ctx, principal, domain.InstallRequest{
			Kind:        body.Kind,
			ID:          body.ID,
			WorkspaceID: body.WorkspaceID,
			Enabled:     body.Enabled,
		})
	})
}

type toggleBody struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Enabled *bool  `json:"enabled"`
}

func (h Handler) toggle(w http.ResponseWriter, r *http.Request) {
	serveCommand(h, w, r, func(ctx context.Context, principal iam.Principal, body toggleBody) (domain.Snapshot, error) {
		if body.Enabled == nil {
			return domain.Snapshot{}, domain.ErrInvalid
		}
		return h.Service.Toggle(ctx, principal, body.Kind, body.ID, *body.Enabled, "")
	})
}

type uninstallBody struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func (h Handler) uninstall(w http.ResponseWriter, r *http.Request) {
	serveCommand(h, w, r, func(ctx context.Context, principal iam.Principal, body uninstallBody) (domain.Snapshot, error) {
		return h.Service.Uninstall(ctx, principal, body.Kind, body.ID, "")
	})
}

type syncBody struct{}

func (h Handler) sync(w http.ResponseWriter, r *http.Request) {
	serveCommand(h, w, r, func(ctx context.Context, principal iam.Principal, _ syncBody) (domain.Snapshot, error) {
		return h.Service.Sync(ctx, principal, "")
	})
}

func serveCommand[T any](h Handler, w http.ResponseWriter, r *http.Request, run func(context.Context, iam.Principal, T) (domain.Snapshot, error)) {
	principal, ok := h.sessionPrincipal(w, r)
	if !ok {
		return
	}
	var body T
	if err := decode.JSONBody(r, &body, decode.DefaultBodyLimit); err != nil {
		failDecode(w, r, err)
		return
	}
	snapshot, err := run(r.Context(), principal, body)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, normalizeSnapshot(snapshot))
}

func (h Handler) sessionPrincipal(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	if h.Service == nil {
		response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "skybot_capabilities.unavailable", Info: "SkyBot capability service is unavailable."})
		return iam.Principal{}, false
	}
	principal, err := authz.Principal(r.Context())
	if err != nil || principal.Kind != iam.UserKindHuman || strings.TrimSpace(principal.SubjectID) == "" {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return iam.Principal{}, false
	}
	return principal, true
}

func normalizeSnapshot(snapshot domain.Snapshot) domain.Snapshot {
	if snapshot.Items == nil {
		snapshot.Items = []domain.InstalledCapability{}
	}
	return snapshot
}

func failDecode(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, decode.ErrUnsupportedContentType):
		response.Failure(w, r, response.Fault{Status: http.StatusUnsupportedMediaType, Code: "request.unsupported_content_type", Info: "Request body must use application/json."})
	case errors.Is(err, decode.ErrBodyTooLarge):
		response.Failure(w, r, response.Fault{Status: http.StatusRequestEntityTooLarge, Code: "request.body_too_large", Info: "Request body exceeds the supported limit."})
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot_capabilities.invalid", Info: "Invalid SkyBot capability request payload."})
	}
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	fault := response.Fault{Status: http.StatusInternalServerError, Code: "skybot_capabilities.failed", Info: "SkyBot capability operation failed."}
	switch {
	case errors.Is(err, domain.ErrInvalid):
		fault = response.Fault{Status: http.StatusBadRequest, Code: "skybot_capabilities.invalid", Info: "Invalid SkyBot capability request."}
	case errors.Is(err, domain.ErrForbidden):
		fault = response.Fault{Status: http.StatusForbidden, Code: "skybot_capabilities.forbidden", Info: "You do not have permission to access this SkyBot capability."}
	case errors.Is(err, domain.ErrNotFound):
		fault = response.Fault{Status: http.StatusNotFound, Code: "skybot_capabilities.not_found", Info: "SkyBot capability not found."}
	case errors.Is(err, domain.ErrReservedSkill):
		fault = response.Fault{Status: http.StatusConflict, Code: "skybot_capabilities.reserved_skill", Info: "System built-in skills cannot be installed or overwritten."}
	case errors.Is(err, domain.ErrInvalidSkillBundle):
		fault = response.Fault{Status: http.StatusUnprocessableEntity, Code: "skybot_capabilities.invalid_skill_bundle", Info: "Skill bundle integrity check failed. Re-save or republish the Skill before installing."}
	case errors.Is(err, domain.ErrUnavailable):
		fault = response.Fault{Status: http.StatusServiceUnavailable, Code: "skybot_capabilities.unavailable", Info: "SkyBot capability service is unavailable."}
	}
	response.Failure(w, r, fault)
}
