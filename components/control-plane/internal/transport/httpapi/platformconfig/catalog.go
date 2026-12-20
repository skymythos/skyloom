package platformconfighttp

import (
	"errors"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) sandbox(w http.ResponseWriter, r *http.Request, operation string) {
	runtimeOperation := operation == "sandbox-runtime/get" || operation == "sandbox-runtime/options" || operation == "sandbox-runtime/save"
	if runtimeOperation {
		if h.config.SandboxRuntime == nil {
			h.unavailable(w, r, "sandbox_runtime")
			return
		}
		principal, ok := h.principal(w, r, false)
		if !ok {
			return
		}
		switch operation {
		case "sandbox-runtime/get":
			values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId"}}})
			if err != nil {
				h.invalid(w, r)
				return
			}
			workspaceID := values.String("workspaceId")
			if workspaceID == "" {
				if _, err = authz.RequirePlatformOperator(r.Context()); err != nil {
					h.authFailure(w, r, err)
					return
				}
			} else if _, err = authz.RequireWorkspace(r.Context(), workspaceID); err != nil {
				h.authFailure(w, r, err)
				return
			}
			item, err := h.config.SandboxRuntime.Get(r.Context(), principal, workspaceID)
			h.writeSandboxRuntime(w, r, item, err)
		case "sandbox-runtime/options":
			values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId"}}})
			if err != nil {
				h.invalid(w, r)
				return
			}
			workspaceID := values.String("workspaceId")
			if workspaceID != "" {
				if _, err = authz.RequireWorkspace(r.Context(), workspaceID); err != nil {
					h.authFailure(w, r, err)
					return
				}
			}
			item, err := h.config.SandboxRuntime.Options(r.Context(), principal, workspaceID)
			h.writeSandboxRuntime(w, r, item, err)
		case "sandbox-runtime/save":
			var input sandboxsettings.SaveRequest
			if !h.json(w, r, &input) {
				return
			}
			if input.WorkspaceID == "" {
				if _, err := authz.RequirePlatformOperator(r.Context()); err != nil {
					h.authFailure(w, r, err)
					return
				}
			} else if _, err := authz.RequireWorkspaceAdmin(r.Context(), input.WorkspaceID); err != nil {
				h.authFailure(w, r, err)
				return
			}
			item, err := h.config.SandboxRuntime.Save(r.Context(), principal, input)
			h.writeSandboxRuntime(w, r, item, err)
		}
		return
	}
	if h.config.SandboxCatalog == nil {
		h.unavailable(w, r, "sandbox_catalog")
		return
	}
	platform := operation == "sandbox-provider-definition/list" || operation == "sandbox-provider-instance/list" || operation == "sandbox-provider-instance/save"
	principal, ok := h.principal(w, r, platform)
	if !ok {
		return
	}
	switch operation {
	case "sandbox-provider-definition/list":
		h.sandboxList(w, r, func() (any, int, error) {
			items, err := h.config.SandboxCatalog.ListDefinitions(r.Context(), principal)
			return items, len(items), err
		})
	case "sandbox-provider-instance/list":
		h.sandboxList(w, r, func() (any, int, error) {
			items, err := h.config.SandboxCatalog.ListInstances(r.Context(), principal)
			return items, len(items), err
		})
	case "sandbox-provider-instance/save":
		var input sandboxcatalog.SaveInstanceRequest
		if !h.json(w, r, &input) {
			return
		}
		input.RequireResourceBudget = true
		item, err := h.config.SandboxCatalog.SaveInstance(r.Context(), principal, input)
		h.writeSandboxCatalog(w, r, item, err, input.ExpectedRevision == 0)
	}
}

func (h *Handler) sandboxList(w http.ResponseWriter, r *http.Request, load func() (any, int, error)) {
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "page"}, {Name: "size"}}})
	if err != nil {
		h.invalid(w, r)
		return
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return
	}
	value, total, err := load()
	if err != nil {
		h.sandboxCatalogFailure(w, r, err)
		return
	}
	switch items := value.(type) {
	case []sandboxcatalog.ProviderDefinition:
		response.List(w, r, http.StatusOK, pageSlice(items, page), total)
	case []sandboxcatalog.ProviderInstance:
		response.List(w, r, http.StatusOK, pageSlice(items, page), total)
	}
}
func (h *Handler) writeSandboxRuntime(w http.ResponseWriter, r *http.Request, value any, err error) {
	if err != nil {
		if errors.Is(err, sandboxsettings.ErrForbidden) {
			h.authFailure(w, r, authz.ErrForbidden)
		} else if errors.Is(err, sandboxsettings.ErrRevisionConflict) {
			response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "sandbox_runtime.revision_conflict", Info: "Sandbox runtime settings changed; refresh and retry."})
		} else if errors.Is(err, sandboxsettings.ErrWorkspaceOverrideRetired) {
			response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "sandbox_runtime.workspace_override_retired", Info: "Workspace sandbox runtime overrides are retired. Save the platform runtime configuration instead."})
		} else if errors.Is(err, sandboxsettings.ErrInvalid) {
			h.invalid(w, r)
		} else {
			response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "sandbox_runtime.operation_failed", Info: "Sandbox runtime operation failed."})
		}
		return
	}
	response.OK(w, r, value)
}
func (h *Handler) writeSandboxCatalog(w http.ResponseWriter, r *http.Request, value any, err error, created bool) {
	if err != nil {
		h.sandboxCatalogFailure(w, r, err)
		return
	}
	if created {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}
func (h *Handler) sandboxCatalogFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, sandboxcatalog.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, sandboxcatalog.ErrNotFound), errors.Is(err, sandboxcatalog.ErrNoMatch):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "sandbox_catalog.not_found", Info: "Sandbox catalog resource was not found."})
	case errors.Is(err, sandboxcatalog.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "sandbox_catalog.revision_conflict", Info: "Sandbox catalog resource changed; refresh and retry."})
	case errors.Is(err, sandboxcatalog.ErrInvalid):
		h.invalid(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "sandbox_catalog.operation_failed", Info: "Sandbox catalog operation failed."})
	}
}

func (h *Handler) toolchain(w http.ResponseWriter, r *http.Request, operation string) {
	if h.config.Toolchains == nil {
		h.unavailable(w, r, "toolchain")
		return
	}
	platform := operation == "dependency-source-profile/save" || operation == "toolchain-release/publish"
	principal, ok := h.principal(w, r, platform)
	if !ok {
		return
	}
	switch operation {
	case "dependency-source-profile/list":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "page"}, {Name: "size"}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		items, err := h.config.Toolchains.ListSourceProfiles(r.Context(), principal)
		if err != nil {
			h.toolchainFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "dependency-source-profile/save":
		var input toolchain.SaveSourceProfileRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.Toolchains.SaveSourceProfile(r.Context(), principal, input)
		h.writeToolchain(w, r, item, err, input.ExpectedRevision == 0)
	case "toolchain-release/publish":
		var input toolchain.PublishReleaseRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.Toolchains.PublishRelease(r.Context(), principal, input)
		h.writeToolchain(w, r, item, err, true)
	case "toolchain-policy/get":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		if _, err = authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
			h.authFailure(w, r, err)
			return
		}
		item, err := h.config.Toolchains.GetPolicy(r.Context(), principal, values.String("workspaceId"))
		h.writeToolchain(w, r, item, err, false)
	case "toolchain-policy/save":
		var input toolchain.SavePolicyRequest
		if !h.json(w, r, &input) {
			return
		}
		if _, err := authz.RequireWorkspaceAdmin(r.Context(), input.Policy.WorkspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		item, err := h.config.Toolchains.SavePolicy(r.Context(), principal, input)
		h.writeToolchain(w, r, item, err, false)
	}
}
func (h *Handler) writeToolchain(w http.ResponseWriter, r *http.Request, value any, err error, created bool) {
	if err != nil {
		h.toolchainFailure(w, r, err)
		return
	}
	if created {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}
func (h *Handler) toolchainFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, toolchain.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, toolchain.ErrNotFound), errors.Is(err, toolchain.ErrNoMatch):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "toolchain.not_found", Info: "Toolchain catalog resource was not found."})
	case errors.Is(err, toolchain.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "toolchain.revision_conflict", Info: "Toolchain catalog resource changed; refresh and retry."})
	case errors.Is(err, toolchain.ErrReleaseExists):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "toolchain.release_exists", Info: "Toolchain release already exists."})
	case errors.Is(err, toolchain.ErrInvalid):
		h.invalid(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "toolchain.operation_failed", Info: "Toolchain catalog operation failed."})
	}
}
