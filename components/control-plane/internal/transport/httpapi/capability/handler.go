// Package capabilityhttp exposes the Capability, Skill, and Marketplace
// Query/Command API. It owns only HTTP concerns and depends on narrow domain
// ports; the legacy JSON-RPC Handler is deliberately not a dependency.
package capabilityhttp

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const apiPrefix = "/api/v1/"

// Capabilities is the complete, but domain-focused, capability-registry port.
type Capabilities = capabilityregistry.Service

// SkillWorkspace is intentionally a narrow application-service port.
type SkillWorkspace interface {
	Create(context.Context, iam.Principal, skillworkspace.CreateRequest) (skillworkspace.Draft, error)
	Restore(context.Context, iam.Principal, skillworkspace.RestoreRequest) (skillworkspace.Draft, error)
	List(context.Context, iam.Principal, skillworkspace.ListRequest) ([]skillworkspace.DraftSummary, error)
	Get(context.Context, iam.Principal, skillworkspace.GetRequest) (skillworkspace.Draft, error)
	Delete(context.Context, iam.Principal, skillworkspace.DeleteRequest) error
	Unpublish(context.Context, iam.Principal, skillworkspace.UnpublishRequest) error
	Save(context.Context, iam.Principal, skillworkspace.SaveRequest) (skillworkspace.Draft, error)
	SaveFile(context.Context, iam.Principal, skillworkspace.SaveFileRequest) (skillworkspace.Draft, error)
	DeleteFile(context.Context, iam.Principal, skillworkspace.DeleteFileRequest) (skillworkspace.Draft, error)
	UploadZIP(context.Context, iam.Principal, skillworkspace.UploadZIPRequest) (skillworkspace.Draft, error)
	Validate(context.Context, iam.Principal, skillworkspace.ValidateRequest) (skillworkspace.Draft, error)
	Publish(context.Context, iam.Principal, skillworkspace.PublishRequest) (skillworkspace.PublishResult, error)
}

type SkillSync interface {
	ListSourceViews(context.Context, iam.Principal, string) ([]skillsync.SourceView, error)
	SaveSource(context.Context, iam.Principal, skillsync.SaveSourceRequest) (skillsync.Source, error)
	SyncSources(context.Context, iam.Principal, string, []string) ([]skillsync.BatchResult, error)
}

type Marketplace interface {
	Create(context.Context, iam.Principal, assetlibrary.CreateRequest) (assetlibrary.Asset, error)
	Get(context.Context, iam.Principal, string) (assetlibrary.Asset, error)
	List(context.Context, iam.Principal, assetlibrary.ListRequest) ([]assetlibrary.Asset, error)
	SaveDraft(context.Context, iam.Principal, assetlibrary.SaveDraftRequest) (assetlibrary.Asset, error)
	Promote(context.Context, iam.Principal, assetlibrary.PromoteRequest) (assetlibrary.Asset, error)
	Publish(context.Context, iam.Principal, assetlibrary.PublishRequest) (assetlibrary.Asset, error)
	DeleteDraft(context.Context, iam.Principal, assetlibrary.LifecycleRequest) error
	DiscardDraft(context.Context, iam.Principal, assetlibrary.LifecycleRequest) (assetlibrary.Asset, error)
	Unpublish(context.Context, iam.Principal, assetlibrary.LifecycleRequest) (assetlibrary.Asset, error)
	UploadPackage(context.Context, iam.Principal, assetlibrary.UploadPackageRequest) (assetlibrary.Asset, error)
}

// PublisherNames 读取已授权 Marketplace 资源所引用用户的公开展示名。
type PublisherNames interface {
	ResolveDisplayNames(context.Context, []string) (map[string]string, error)
}

type Toolchains interface {
	ListReleases(context.Context, iam.Principal) ([]toolchain.Release, error)
}

type Config struct {
	MCPPublicBaseURL        string
	ResolveMCPPublicBaseURL func(context.Context) (string, error)
	MCPConfiguration        MCPConfigurationResolver
	Capabilities            Capabilities
	SkillWorkspace          SkillWorkspace
	SkillSync               SkillSync
	Marketplace             Marketplace
	TemplateAssignments     TemplateAssignmentValidator
	PublisherNames          PublisherNames
	Toolchains              Toolchains
}

// operationMethods is deliberately explicit. It makes the Query/Command
// boundary auditable and enables a deterministic 405 rather than routing a
// different verb into a near-match operation.
var operationMethods = map[string]string{
	apiPrefix + "marketplace/builtin-mcp-policy-list": http.MethodGet,
	apiPrefix + "marketplace/builtin-mcp-policy-save": http.MethodPost,
	apiPrefix + "marketplace/mcp-asset-policy-get":    http.MethodGet,
	apiPrefix + "marketplace/mcp-asset-policy-save":   http.MethodPost,
	apiPrefix + "marketplace/agent-role-tag-list":     http.MethodGet,
	apiPrefix + "marketplace/agent-role-tag-create":   http.MethodPost,
	apiPrefix + "marketplace/agent-role-tag-save":     http.MethodPost,
	apiPrefix + "marketplace/agent-role-tag-delete":   http.MethodPost,
	apiPrefix + "marketplace/mcp-preview":             http.MethodPost,
	apiPrefix + "marketplace/mcp-tool-catalog":        http.MethodPost,
	apiPrefix + "marketplace/mcp-tool-policy-save":    http.MethodPost,
	apiPrefix + "marketplace/mcp-connection-status":   http.MethodPost,
	apiPrefix + "marketplace/mcp-oauth-begin":         http.MethodPost,
	apiPrefix + "marketplace/mcp-oauth-revoke":        http.MethodPost,
	apiPrefix + "marketplace/mcp-discover":            http.MethodPost,
	apiPrefix + "capability/list":                     http.MethodGet,
	apiPrefix + "capability/save-draft":               http.MethodPost,
	apiPrefix + "capability/publish":                  http.MethodPost,
	apiPrefix + "capability/delete":                   http.MethodPost,
	apiPrefix + "capability/deprecate":                http.MethodPost,
	apiPrefix + "capability/yank":                     http.MethodPost,
	apiPrefix + "capability/resolve":                  http.MethodPost,
	apiPrefix + "capability/skill-draft-create":       http.MethodPost,
	apiPrefix + "capability/skill-draft-delete":       http.MethodPost,
	apiPrefix + "capability/skill-draft-unpublish":    http.MethodPost,
	apiPrefix + "capability/skill-draft-delete-file":  http.MethodPost,
	apiPrefix + "capability/skill-draft-get":          http.MethodGet,
	apiPrefix + "capability/skill-draft-list":         http.MethodGet,
	apiPrefix + "capability/skill-draft-publish":      http.MethodPost,
	apiPrefix + "capability/skill-draft-save":         http.MethodPost,
	apiPrefix + "capability/skill-draft-save-file":    http.MethodPost,
	apiPrefix + "capability/skill-draft-upload-zip":   http.MethodPost,
	apiPrefix + "capability/skill-draft-validate":     http.MethodPost,
	apiPrefix + "capability/skill-release-get-bundle": http.MethodGet,
	apiPrefix + "capability/skill-source-list":        http.MethodGet,
	apiPrefix + "capability/skill-source-save":        http.MethodPost,
	apiPrefix + "capability/skill-source-sync":        http.MethodPost,
	apiPrefix + "marketplace/asset-create":            http.MethodPost,
	apiPrefix + "marketplace/asset-get":               http.MethodGet,
	apiPrefix + "marketplace/asset-list":              http.MethodGet,
	apiPrefix + "marketplace/asset-promote":           http.MethodPost,
	apiPrefix + "marketplace/asset-publish":           http.MethodPost,
	apiPrefix + "marketplace/asset-save-draft":        http.MethodPost,
	apiPrefix + "marketplace/asset-delete-draft":      http.MethodPost,
	apiPrefix + "marketplace/asset-discard-draft":     http.MethodPost,
	apiPrefix + "marketplace/asset-unpublish":         http.MethodPost,
	apiPrefix + "marketplace/asset-upload-package":    http.MethodPost,
	apiPrefix + "toolchain-release/list":              http.MethodGet,
}

// Paths 从分发清单导出精确路径，供主入口套用认证后注册，避免遗漏接口而返回 Console HTML。
func (h *Handler) Paths() []string {
	unique := make(map[string]struct{}, len(routes))
	for route := range routes {
		_, path, _ := strings.Cut(route, " ")
		unique[path] = struct{}{}
	}
	paths := make([]string, 0, len(unique))
	for path := range unique {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil {
		response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "capability.unavailable", Info: "Capability API is unavailable."})
		return
	}
	if allowed, exists := operationMethods[r.URL.Path]; exists && r.Method != allowed {
		w.Header().Set("Allow", allowed)
		response.Failure(w, r, response.Fault{Status: http.StatusMethodNotAllowed, Code: "request.method_not_allowed", Info: "This operation does not support that HTTP method."})
		return
	}
	if route, exists := routes[r.Method+" "+r.URL.Path]; exists {
		route(h, w, r)
		return
	}
	response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "request.not_found", Info: "The requested operation was not found."})
}

// routes 把 "方法 路径" 映射到处理函数。
var routes = map[string]func(*Handler, http.ResponseWriter, *http.Request){
	http.MethodGet + " " + apiPrefix + "marketplace/builtin-mcp-policy-list":  (*Handler).builtinMCPPolicyList,
	http.MethodPost + " " + apiPrefix + "marketplace/builtin-mcp-policy-save": (*Handler).builtinMCPPolicySave,
	http.MethodGet + " " + apiPrefix + "marketplace/mcp-asset-policy-get":     (*Handler).mcpAssetPolicyGet,
	http.MethodPost + " " + apiPrefix + "marketplace/mcp-asset-policy-save":   (*Handler).mcpAssetPolicySave,
	http.MethodGet + " " + apiPrefix + "marketplace/agent-role-tag-list":      (*Handler).agentRoleTagList,
	http.MethodPost + " " + apiPrefix + "marketplace/agent-role-tag-create":   (*Handler).agentRoleTagCreate,
	http.MethodPost + " " + apiPrefix + "marketplace/agent-role-tag-save":     (*Handler).agentRoleTagSave,
	http.MethodPost + " " + apiPrefix + "marketplace/agent-role-tag-delete":   (*Handler).agentRoleTagDelete,
	http.MethodPost + " " + apiPrefix + "marketplace/mcp-preview":             (*Handler).MCPPreview,
	http.MethodPost + " " + apiPrefix + "marketplace/mcp-tool-catalog":        (*Handler).MCPToolCatalog,
	http.MethodPost + " " + apiPrefix + "marketplace/mcp-tool-policy-save":    (*Handler).MCPToolPolicySave,
	http.MethodPost + " " + apiPrefix + "marketplace/mcp-connection-status":   func(h *Handler, w http.ResponseWriter, r *http.Request) { h.mcpConnection(w, r, "status") },
	http.MethodPost + " " + apiPrefix + "marketplace/mcp-oauth-begin":         func(h *Handler, w http.ResponseWriter, r *http.Request) { h.mcpConnection(w, r, "begin") },
	http.MethodPost + " " + apiPrefix + "marketplace/mcp-oauth-revoke":        func(h *Handler, w http.ResponseWriter, r *http.Request) { h.mcpConnection(w, r, "revoke") },
	http.MethodGet + " " + apiPrefix + "capability/list":                      (*Handler).capabilityList,
	http.MethodPost + " " + apiPrefix + "capability/save-draft":               (*Handler).capabilitySaveDraft,
	http.MethodPost + " " + apiPrefix + "capability/publish":                  (*Handler).capabilityPublish,
	http.MethodPost + " " + apiPrefix + "capability/delete":                   (*Handler).capabilityDelete,
	http.MethodPost + " " + apiPrefix + "capability/deprecate":                func(h *Handler, w http.ResponseWriter, r *http.Request) { h.capabilityMutate(w, r, false) },
	http.MethodPost + " " + apiPrefix + "capability/yank":                     func(h *Handler, w http.ResponseWriter, r *http.Request) { h.capabilityMutate(w, r, true) },
	http.MethodPost + " " + apiPrefix + "capability/resolve":                  (*Handler).capabilityResolve,
	http.MethodGet + " " + apiPrefix + "capability/skill-release-get-bundle":  skillReleaseBundle,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-create":       skillDraftCreate,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-restore":      skillDraftRestore,
	http.MethodGet + " " + apiPrefix + "capability/skill-draft-list":          skillDraftList,
	http.MethodGet + " " + apiPrefix + "capability/skill-draft-get":           skillDraftGet,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-delete":       skillDraftDelete,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-unpublish":    skillDraftUnpublish,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-save":         (*Handler).skillDraftSave,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-save-file":    skillDraftSaveFile,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-delete-file":  skillDraftDeleteFile,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-upload-zip":   skillDraftUploadZIP,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-validate":     skillDraftValidate,
	http.MethodPost + " " + apiPrefix + "capability/skill-draft-publish":      skillDraftPublish,
	http.MethodGet + " " + apiPrefix + "capability/skill-source-list":         skillSourceList,
	http.MethodPost + " " + apiPrefix + "capability/skill-source-save":        skillSourceSave,
	http.MethodPost + " " + apiPrefix + "capability/skill-source-sync":        skillSourceSync,
	http.MethodPost + " " + apiPrefix + "marketplace/mcp-discover":            (*Handler).mcpDiscover,
	http.MethodPost + " " + apiPrefix + "marketplace/asset-create":            marketplaceCreate,
	http.MethodGet + " " + apiPrefix + "marketplace/asset-list":               marketplaceList,
	http.MethodGet + " " + apiPrefix + "marketplace/asset-get":                marketplaceGet,
	http.MethodPost + " " + apiPrefix + "marketplace/asset-save-draft":        marketplaceSave,
	http.MethodPost + " " + apiPrefix + "marketplace/asset-promote":           marketplacePromote,
	http.MethodPost + " " + apiPrefix + "marketplace/asset-publish":           marketplacePublish,
	http.MethodPost + " " + apiPrefix + "marketplace/asset-delete-draft":      marketplaceDeleteDraft,
	http.MethodPost + " " + apiPrefix + "marketplace/asset-discard-draft":     marketplaceDiscardDraft,
	http.MethodPost + " " + apiPrefix + "marketplace/asset-unpublish":         marketplaceUnpublish,
	http.MethodPost + " " + apiPrefix + "marketplace/asset-upload-package":    (*Handler).marketplaceUploadPackage,
	http.MethodGet + " " + apiPrefix + "toolchain-release/list":               toolchainReleaseList,
}

func (h *Handler) capabilityList(w http.ResponseWriter, r *http.Request) {
	values, page, principal, ok := h.workspaceListQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "kind"}, {Name: "includeDeprecated"}}})
	if !ok || !h.hasCapabilities(w, r) {
		return
	}
	includeDeprecated := values.String("includeDeprecated") == "true"
	if raw := values.String("includeDeprecated"); raw != "" && raw != "true" && raw != "false" {
		h.invalid(w, r)
		return
	}
	items, err := h.config.Capabilities.List(r.Context(), principal, capabilityregistry.ListRequest{WorkspaceID: values.String("workspaceId"), Kind: capabilityregistry.Kind(values.String("kind")), IncludeDeprecated: includeDeprecated})
	if err != nil {
		h.capabilityFailure(w, r, err)
		return
	}
	views := capabilityDisplayViews(r.Context(), h.config.PublisherNames, pageSlice(items, page))
	response.List(w, r, http.StatusOK, views, len(items))
}

func (h *Handler) capabilitySaveDraft(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || !h.hasCapabilities(w, r) {
		return
	}
	var request capabilityregistry.SaveDraftRequest
	if !h.json(w, r, &request) {
		return
	}
	value, err := h.config.Capabilities.SaveDraft(r.Context(), principal, request)
	if err != nil {
		h.capabilityFailure(w, r, err)
		return
	}
	if request.ExpectedRevision == 0 {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}

func (h *Handler) capabilityPublish(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || !h.hasCapabilities(w, r) {
		return
	}
	var request capabilityregistry.PublishRequest
	if !h.json(w, r, &request) {
		return
	}
	value, err := h.config.Capabilities.Publish(r.Context(), principal, request)
	if err != nil {
		h.capabilityFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) capabilityDelete(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || !h.hasCapabilities(w, r) {
		return
	}
	var request capabilityregistry.DeleteRequest
	if !h.json(w, r, &request) {
		return
	}
	if err := h.config.Capabilities.Delete(r.Context(), principal, request); err != nil {
		h.capabilityFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}

func (h *Handler) capabilityMutate(w http.ResponseWriter, r *http.Request, yank bool) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || !h.hasCapabilities(w, r) {
		return
	}
	var request capabilityregistry.MutationRequest
	if !h.json(w, r, &request) {
		return
	}
	var value capabilityregistry.Capability
	var err error
	if yank {
		value, err = h.config.Capabilities.Yank(r.Context(), principal, request)
	} else {
		value, err = h.config.Capabilities.Deprecate(r.Context(), principal, request)
	}
	if err != nil {
		h.capabilityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) capabilityResolve(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.bodyPrincipal(w, r)
	if !ok || !h.hasCapabilities(w, r) {
		return
	}
	var request capabilityregistry.ResolveRequest
	if !h.json(w, r, &request) {
		return
	}
	if _, err := authz.RequireWorkspace(r.Context(), request.WorkspaceID); err != nil {
		h.authFailure(w, r, err)
		return
	}
	value, err := h.config.Capabilities.Resolve(r.Context(), principal, request)
	if err != nil {
		h.capabilityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) queryPrincipal(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, iam.Principal, bool) {
	values, err := decode.Query(r, spec)
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, iam.Principal{}, false
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return decode.Values{}, iam.Principal{}, false
	}
	return values, principal, true
}

func (h *Handler) listQuery(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, decode.Page, iam.Principal, bool) {
	spec.Fields = append(spec.Fields, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	values, principal, ok := h.queryPrincipal(w, r, spec)
	if !ok {
		return decode.Values{}, decode.Page{}, iam.Principal{}, false
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, decode.Page{}, iam.Principal{}, false
	}
	return values, page, principal, true
}

func (h *Handler) workspaceListQuery(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, decode.Page, iam.Principal, bool) {
	values, page, principal, ok := h.listQuery(w, r, spec)
	if !ok {
		return decode.Values{}, decode.Page{}, iam.Principal{}, false
	}
	if _, err := authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
		h.authFailure(w, r, err)
		return decode.Values{}, decode.Page{}, iam.Principal{}, false
	}
	return values, page, principal, true
}

func (h *Handler) commandPrincipal(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	principal, ok := h.bodyPrincipal(w, r)
	if !ok {
		return iam.Principal{}, false
	}
	if strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.idempotency_key_required", Info: "Idempotency-Key is required for commands."})
		return iam.Principal{}, false
	}
	return principal, true
}

func (h *Handler) bodyPrincipal(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return iam.Principal{}, false
	}
	return principal, true
}

func (h *Handler) json(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := decode.JSONBody(r, target, decode.DefaultBodyLimit); err != nil {
		h.invalid(w, r)
		return false
	}
	return true
}

func (h *Handler) hasCapabilities(w http.ResponseWriter, r *http.Request) bool {
	if h.config.Capabilities != nil {
		return true
	}
	h.unavailable(w, r, "capability.registry.unavailable", "Capability registry is unavailable.")
	return false
}

func (h *Handler) unavailable(w http.ResponseWriter, r *http.Request, code, info string) {
	response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: code, Info: info})
}

func (h *Handler) operationFailed(w http.ResponseWriter, r *http.Request, code, info string) {
	response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: code, Info: info})
}

func (h *Handler) invalid(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "http.invalid_request", Info: "The request does not match this operation contract."})
}

func (h *Handler) authFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, authz.ErrUnauthenticated) {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return
	}
	response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "auth.forbidden", Info: "You are not authorized for this operation."})
}

func pageSlice[T any](values []T, page decode.Page) []T {
	return response.Paginate(values, page.Page, page.Size)
}

var capabilityErrorRules = []response.ErrorRule{
	response.Rule(capabilityregistry.ErrNotFound, http.StatusNotFound, "capability.not_found", "The Capability was not found."),
	response.Rule(capabilityregistry.ErrForbidden, http.StatusForbidden, "auth.forbidden", "You are not allowed to perform this operation."),
	response.Rule(capabilityregistry.ErrRevisionConflict, http.StatusConflict, "capability.revision_conflict", "The Capability has changed since it was loaded."),
	response.Rule(capabilityregistry.ErrNameExists, http.StatusConflict, "capability.name_exists", "That Capability name already exists."),
	response.Rule(capabilityregistry.ErrVersionExists, http.StatusConflict, "capability.version_exists", "That Capability version already exists."),
	response.Rule(capabilityregistry.ErrYanked, http.StatusConflict, "capability.release_yanked", "The Capability release is yanked."),
	response.Rule(capabilityregistry.ErrResolution, http.StatusConflict, "capability.resolution_failed", "Capability resolution failed."),
	response.Rule(capabilityregistry.ErrInvalid, http.StatusBadRequest, "http.invalid_request", "The request does not match this operation contract."),
}

func (h *Handler) capabilityFailure(w http.ResponseWriter, r *http.Request, err error) {
	defaultFault := response.Fault{Status: http.StatusInternalServerError, Code: "capability.operation_failed", Info: "Capability operation failed."}
	response.WriteMappedError(w, r, err, defaultFault, capabilityErrorRules...)
}

func (h *Handler) marketplaceFailure(w http.ResponseWriter, r *http.Request, err error) {
	marketplaceFailure(h, w, r, err)
}

func (h *Handler) skillDraftFailure(w http.ResponseWriter, r *http.Request, err error) {
	skillDraftFailure(h, w, r, err)
}

func (h *Handler) marketplaceCreate(w http.ResponseWriter, r *http.Request) {
	marketplaceCreate(h, w, r)
}
func (h *Handler) marketplaceGet(w http.ResponseWriter, r *http.Request) {
	marketplaceGet(h, w, r)
}
func (h *Handler) marketplaceSave(w http.ResponseWriter, r *http.Request) {
	marketplaceSave(h, w, r)
}
func (h *Handler) marketplacePromote(w http.ResponseWriter, r *http.Request) {
	marketplacePromote(h, w, r)
}
func (h *Handler) marketplacePublish(w http.ResponseWriter, r *http.Request) {
	marketplacePublish(h, w, r)
}
