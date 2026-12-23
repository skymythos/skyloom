package capabilityhttp

import (
	"errors"
	"net/http"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func skillReleaseBundle(h *Handler, w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.queryPrincipal(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "capabilityId", Required: true}, {Name: "version", Required: true}}})
	if !ok || !h.hasCapabilities(w, r) {
		return
	}
	if _, err := authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
		h.authFailure(w, r, err)
		return
	}
	value, err := h.config.Capabilities.GetReleaseBundle(r.Context(), principal, capabilityregistry.ReleaseBundleRequest{WorkspaceID: values.String("workspaceId"), CapabilityID: values.String("capabilityId"), Version: values.String("version")})
	if err != nil {
		h.capabilityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func skillDraftCreate(h *Handler, w http.ResponseWriter, r *http.Request) {
	skillDraftCommand(h, w, r, func(p iam.Principal) (any, error) {
		var q skillworkspace.CreateRequest
		if !h.json(w, r, &q) {
			return nil, nil
		}
		return h.config.SkillWorkspace.Create(r.Context(), p, q)
	}, true)
}

func skillDraftRestore(h *Handler, w http.ResponseWriter, r *http.Request) {
	skillDraftCommand(h, w, r, func(p iam.Principal) (any, error) {
		var q skillworkspace.RestoreRequest
		if !h.json(w, r, &q) {
			return nil, nil
		}
		return h.config.SkillWorkspace.Restore(r.Context(), p, q)
	}, true)
}

func skillDraftDelete(h *Handler, w http.ResponseWriter, r *http.Request) {
	skillDraftCommand(h, w, r, func(p iam.Principal) (any, error) {
		var q skillworkspace.DeleteRequest
		if !h.json(w, r, &q) {
			return nil, nil
		}
		return map[string]bool{"deleted": true}, h.config.SkillWorkspace.Delete(r.Context(), p, q)
	}, false)
}

func skillDraftUnpublish(h *Handler, w http.ResponseWriter, r *http.Request) {
	skillDraftCommand(h, w, r, func(p iam.Principal) (any, error) {
		var q skillworkspace.UnpublishRequest
		if !h.json(w, r, &q) {
			return nil, nil
		}
		return map[string]bool{"unpublished": true}, h.config.SkillWorkspace.Unpublish(r.Context(), p, q)
	}, false)
}

func skillDraftSaveFile(h *Handler, w http.ResponseWriter, r *http.Request) {
	skillDraftCommand(h, w, r, func(p iam.Principal) (any, error) {
		var q skillworkspace.SaveFileRequest
		if !h.json(w, r, &q) {
			return nil, nil
		}
		return h.config.SkillWorkspace.SaveFile(r.Context(), p, q)
	}, false)
}

func skillDraftDeleteFile(h *Handler, w http.ResponseWriter, r *http.Request) {
	skillDraftCommand(h, w, r, func(p iam.Principal) (any, error) {
		var q skillworkspace.DeleteFileRequest
		if !h.json(w, r, &q) {
			return nil, nil
		}
		return h.config.SkillWorkspace.DeleteFile(r.Context(), p, q)
	}, false)
}

func skillDraftUploadZIP(h *Handler, w http.ResponseWriter, r *http.Request) {
	skillDraftCommand(h, w, r, func(p iam.Principal) (any, error) {
		var q skillworkspace.UploadZIPRequest
		if !h.json(w, r, &q) {
			return nil, nil
		}
		return h.config.SkillWorkspace.UploadZIP(r.Context(), p, q)
	}, true)
}

func skillDraftValidate(h *Handler, w http.ResponseWriter, r *http.Request) {
	principal, ok := h.bodyPrincipal(w, r)
	if !ok || h.config.SkillWorkspace == nil {
		if ok {
			h.unavailable(w, r, "capability.skill_draft.unavailable", "Skill draft service is unavailable.")
		}
		return
	}
	var q skillworkspace.ValidateRequest
	if !h.json(w, r, &q) {
		return
	}
	value, err := h.config.SkillWorkspace.Validate(r.Context(), principal, q)
	if err != nil {
		skillDraftFailure(h, w, r, err)
		return
	}
	response.OK(w, r, value)
}

func skillDraftPublish(h *Handler, w http.ResponseWriter, r *http.Request) {
	skillDraftCommand(h, w, r, func(p iam.Principal) (any, error) {
		var q skillworkspace.PublishRequest
		if !h.json(w, r, &q) {
			return nil, nil
		}
		return h.config.SkillWorkspace.Publish(r.Context(), p, q)
	}, true)
}

func skillDraftCommand(h *Handler, w http.ResponseWriter, r *http.Request, command func(iam.Principal) (any, error), created bool) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || h.config.SkillWorkspace == nil {
		if ok {
			h.unavailable(w, r, "capability.skill_draft.unavailable", "Skill draft service is unavailable.")
		}
		return
	}
	value, err := command(principal)
	if value == nil && err == nil {
		return
	}
	if err != nil {
		skillDraftFailure(h, w, r, err)
		return
	}
	if draft, isDraft := value.(skillworkspace.Draft); isDraft {
		value = skillDraftDetailDisplayView(r.Context(), h.config.PublisherNames, draft)
	}
	if created {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}

func skillDraftList(h *Handler, w http.ResponseWriter, r *http.Request) {
	values, page, principal, ok := h.workspaceListQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}}})
	if !ok || h.config.SkillWorkspace == nil {
		if ok {
			h.unavailable(w, r, "capability.skill_draft.unavailable", "Skill draft service is unavailable.")
		}
		return
	}
	items, err := h.config.SkillWorkspace.List(r.Context(), principal, skillworkspace.ListRequest{WorkspaceID: values.String("workspaceId")})
	if err != nil {
		skillDraftFailure(h, w, r, err)
		return
	}
	views := skillDraftDisplayViews(r.Context(), h.config.PublisherNames, pageSlice(items, page))
	response.List(w, r, http.StatusOK, views, len(items))
}

func skillDraftGet(h *Handler, w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.queryPrincipal(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "capabilityId", Required: true}}})
	if !ok || h.config.SkillWorkspace == nil {
		if ok {
			h.unavailable(w, r, "capability.skill_draft.unavailable", "Skill draft service is unavailable.")
		}
		return
	}
	if _, err := authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
		h.authFailure(w, r, err)
		return
	}
	value, err := h.config.SkillWorkspace.Get(r.Context(), principal, skillworkspace.GetRequest{WorkspaceID: values.String("workspaceId"), CapabilityID: values.String("capabilityId")})
	if err != nil {
		skillDraftFailure(h, w, r, err)
		return
	}
	response.OK(w, r, skillDraftDetailDisplayView(r.Context(), h.config.PublisherNames, value))
}

func skillSourceList(h *Handler, w http.ResponseWriter, r *http.Request) {
	values, page, principal, ok := h.workspaceListQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}}})
	if !ok || h.config.SkillSync == nil {
		if ok {
			h.unavailable(w, r, "capability.skill_source.unavailable", "Skill source service is unavailable.")
		}
		return
	}
	items, err := h.config.SkillSync.ListSourceViews(r.Context(), principal, values.String("workspaceId"))
	if err != nil {
		skillSourceFailure(h, w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
}

type saveSkillSourceRequest struct {
	CredentialSource gitconnector.CredentialSource `json:"credentialSource"`
	ID               string                        `json:"id"`
	WorkspaceID      string                        `json:"workspaceId,omitempty"`
	Scope            skillsync.Scope               `json:"scope"`
	ServiceID        string                        `json:"serviceId"`
	Repository       string                        `json:"repository"`
	Ref              string                        `json:"ref"`
	DiscoveryRoot    string                        `json:"discoveryRoot"`
	Owner            string                        `json:"owner"`
	IncludePaths     []string                      `json:"includePaths,omitempty"`
	ExcludePatterns  []string                      `json:"excludePatterns,omitempty"`
	ScheduleMinutes  int                           `json:"scheduleMinutes"`
	Paused           bool                          `json:"paused"`
	ExpectedRevision uint64                        `json:"expectedRevision"`
}

func skillSourceSave(h *Handler, w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || h.config.SkillSync == nil {
		if ok {
			h.unavailable(w, r, "capability.skill_source.unavailable", "Skill source service is unavailable.")
		}
		return
	}
	var q saveSkillSourceRequest
	if !h.json(w, r, &q) {
		return
	}
	if q.Scope == skillsync.ScopePublic {
		q.WorkspaceID = ""
	}
	value, err := h.config.SkillSync.SaveSource(r.Context(), principal, skillsync.SaveSourceRequest{CredentialSource: q.CredentialSource, ID: q.ID, WorkspaceID: q.WorkspaceID, Scope: q.Scope, GitServiceID: q.ServiceID, Repository: q.Repository, Ref: q.Ref, DiscoveryRoot: q.DiscoveryRoot, Owner: q.Owner, IncludePaths: q.IncludePaths, ExcludePatterns: q.ExcludePatterns, PollInterval: time.Duration(q.ScheduleMinutes) * time.Minute, Paused: q.Paused, ExpectedRevision: q.ExpectedRevision})
	if err != nil {
		skillSourceFailure(h, w, r, err)
		return
	}
	if q.ExpectedRevision == 0 {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}

func skillSourceSync(h *Handler, w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || h.config.SkillSync == nil {
		if ok {
			h.unavailable(w, r, "capability.skill_source.unavailable", "Skill source service is unavailable.")
		}
		return
	}
	var q struct {
		WorkspaceID string   `json:"workspaceId"`
		SourceIDs   []string `json:"sourceIds"`
	}
	if !h.json(w, r, &q) {
		return
	}
	if _, err := authz.RequireWorkspace(r.Context(), q.WorkspaceID); err != nil {
		h.authFailure(w, r, err)
		return
	}
	value, err := h.config.SkillSync.SyncSources(r.Context(), principal, q.WorkspaceID, q.SourceIDs)
	if err != nil {
		skillSourceFailure(h, w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func toolchainReleaseList(h *Handler, w http.ResponseWriter, r *http.Request) {
	_, page, principal, ok := h.listQuery(w, r, decode.Spec{})
	if !ok || h.config.Toolchains == nil {
		if ok {
			h.unavailable(w, r, "toolchain_release.unavailable", "Toolchain release service is unavailable.")
		}
		return
	}
	items, err := h.config.Toolchains.ListReleases(r.Context(), principal)
	if err != nil {
		toolchainFailure(h, w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
}

func skillDraftFailure(h *Handler, w http.ResponseWriter, r *http.Request, err error) {
	var bundleErr *skillworkspace.BundleValidationError
	switch {
	case errors.Is(err, skillworkspace.ErrForbidden), errors.Is(err, capabilityregistry.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, skillworkspace.ErrNotFound), errors.Is(err, capabilityregistry.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: 404, Code: "capability.skill_draft.not_found", Info: "The Skill Draft was not found."})
	case errors.Is(err, capabilityregistry.ErrVersionExists):
		response.Failure(w, r, response.Fault{Status: 409, Code: "capability.version_exists", Info: "The Skill version already exists."})
	case errors.Is(err, skillworkspace.ErrRevisionConflict), errors.Is(err, capabilityregistry.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: 409, Code: "capability.skill_draft.revision_conflict", Info: "The Skill Draft has changed since it was loaded."})
	case errors.As(err, &bundleErr):
		response.Failure(w, r, response.Fault{
			Status: 400,
			Code:   "capability.skill_draft.invalid_bundle",
			Info:   bundleErr.Error(),
			Data:   validationIssuesData{Issues: bundleErr.Issues},
		})
	case errors.Is(err, skillworkspace.ErrInvalid), errors.Is(err, capabilityregistry.ErrInvalid):
		h.invalid(w, r)
	default:
		h.operationFailed(w, r, "capability.skill_draft.operation_failed", "Skill Draft operation failed.")
	}
}

func skillSourceFailure(h *Handler, w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, skillsync.ErrAuthorizationRequired):
		response.Failure(w, r, response.Fault{Status: 422, Code: "capability.skill_source.authorization_required", Info: "Configure an explicit personal, workspace, or anonymous authorization source."})
	case errors.Is(err, skillsync.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: 404, Code: "capability.skill_source.not_found", Info: "The Skill source was not found."})
	case errors.Is(err, skillsync.ErrRevision), errors.Is(err, skillsync.ErrSyncInProgress):
		response.Failure(w, r, response.Fault{Status: 409, Code: "capability.skill_source.revision_conflict", Info: "The Skill source changed or is already syncing."})
	case errors.Is(err, skillsync.ErrInvalid):
		h.invalid(w, r)
	default:
		h.operationFailed(w, r, "capability.skill_source.operation_failed", "Skill source operation failed.")
	}
}

func toolchainFailure(h *Handler, w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, toolchain.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, toolchain.ErrInvalid):
		h.invalid(w, r)
	default:
		h.operationFailed(w, r, "toolchain_release.operation_failed", "Toolchain release operation failed.")
	}
}
