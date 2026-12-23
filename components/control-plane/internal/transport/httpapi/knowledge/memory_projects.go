package knowledgehttp

import (
	"context"
	"net/http"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	project "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func handleIAMGetByID[T any](h *Handler, w http.ResponseWriter, r *http.Request, available func(http.ResponseWriter, *http.Request) bool, field string, fetch func(context.Context, iam.Principal, string) (T, error), onError func(http.ResponseWriter, *http.Request, error)) {
	if !available(w, r) {
		return
	}
	values, principal, ok := h.iamQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: field, Required: true}}})
	if !ok {
		return
	}
	value, err := fetch(r.Context(), principal, values.String(field))
	if err != nil {
		onError(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func handleIAMSave[Req any, Res any](h *Handler, w http.ResponseWriter, r *http.Request, isNew func(Req) bool, save func(context.Context, iam.Principal, Req) (Res, error)) {
	if !h.memoryAvailable(w, r) {
		return
	}
	var input Req
	principal, ok := h.iamBody(w, r, &input)
	if !ok {
		return
	}
	value, err := save(r.Context(), principal, input)
	if err != nil {
		h.memoryFailure(w, r, err)
		return
	}
	status := http.StatusOK
	if isNew(input) {
		status = http.StatusCreated
	}
	response.Write(w, r, status, value)
}

func (h *Handler) projectGet(w http.ResponseWriter, r *http.Request) {
	handleIAMGetByID(h, w, r, h.projectsAvailable, "projectId", h.projects().Get, h.projectFailure)
}

func (h *Handler) projectList(w http.ResponseWriter, r *http.Request) {
	if !h.projectsAvailable(w, r) {
		return
	}
	values, page, principal, ok := h.iamListQuery(w, r, []decode.Field{{Name: "workspaceId", Required: true}})
	if !ok {
		return
	}
	value, err := h.projects().List(r.Context(), principal, values.String("workspaceId"))
	if err != nil {
		h.projectFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, slice(value, page), len(value))
}

func (h *Handler) projectCreate(w http.ResponseWriter, r *http.Request) {
	if !h.projectsAvailable(w, r) {
		return
	}
	var input project.CreateRequest
	principal, ok := h.iamBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.projects().Create(r.Context(), principal, input)
	if err != nil {
		h.projectFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) memoryOverview(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	_, principal, ok := h.iamQuery(w, r, decode.Spec{})
	if !ok {
		return
	}
	value, err := h.memory().Overview(r.Context(), principal)
	if err != nil {
		h.memoryFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) memorySave(w http.ResponseWriter, r *http.Request) {
	handleIAMSave(h, w, r, func(in personalmemory.SaveMemoryRequest) bool { return in.ID == "" }, h.memory().SaveMemory)
}

func (h *Handler) memorySetState(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	var input personalmemory.SetMemoryStateRequest
	principal, ok := h.iamBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.memory().SetMemoryState(r.Context(), principal, input)
	if err != nil {
		h.memoryFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) memoryDelete(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	var input personalmemory.DeleteMemoryRequest
	principal, ok := h.iamBody(w, r, &input)
	if !ok {
		return
	}
	if err := h.memory().DeleteMemory(r.Context(), principal, input); err != nil {
		h.memoryFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}

func (h *Handler) memoryRestore(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	var input personalmemory.RestoreMemoryRequest
	principal, ok := h.iamBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.memory().RestoreMemory(r.Context(), principal, input)
	if err != nil {
		h.memoryFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) memorySettingsSave(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	var input personalmemory.SaveSettingsRequest
	principal, ok := h.iamBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.memory().SaveSettings(r.Context(), principal, input)
	if err != nil {
		h.memoryFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) memoryProfileSave(w http.ResponseWriter, r *http.Request) {
	handleIAMSave(h, w, r, func(in personalmemory.SaveProfileRequest) bool { return in.ID == "" }, h.memory().SaveProfile)
}

func (h *Handler) memorySnapshotGet(w http.ResponseWriter, r *http.Request) {
	handleIAMGetByID(h, w, r, h.memoryAvailable, "snapshotId", h.memory().GetSnapshot, h.memoryFailure)
}

func (h *Handler) memoryRecall(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	var input personalmemory.RecallRequest
	principal, ok := h.iamBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.memory().Recall(r.Context(), principal, input)
	if err != nil {
		h.memoryFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) memoryRecallsList(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	_, page, principal, ok := h.iamListQuery(w, r, nil)
	if !ok {
		return
	}
	value, total, err := h.memory().ListRecallEventsPage(r.Context(), principal, uint(page.Page), uint(page.Size))
	if err != nil {
		h.memoryFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, value, total)
}
