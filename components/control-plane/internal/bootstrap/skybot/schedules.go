package skybot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const maxScheduleRequestBytes = 32 << 10

type scheduleRoutes struct {
	store    workspaceagent.SkybotScheduleStore
	poller   *workspaceagent.SkybotSchedulePoller
	canceler workspaceagent.ScheduleTurnInspector
}

// RegisterScheduleRoutes mounts SkyBot personal schedule endpoints on mux.
func RegisterScheduleRoutes(mux *http.ServeMux, store workspaceagent.SkybotScheduleStore, poller *workspaceagent.SkybotSchedulePoller, canceler workspaceagent.ScheduleTurnInspector, browser *identity.SessionAuthenticator) {
	if store == nil || browser == nil {
		return
	}
	h := &scheduleRoutes{store: store, poller: poller, canceler: canceler}
	const base = "/api/v1/workspaces/{workspaceId}/skybot/schedules"
	wrap := func(fn func(http.ResponseWriter, *http.Request, identity.Principal, string)) http.Handler {
		return browser.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			p, ok := identity.PrincipalFromContext(r.Context())
			workspaceID := r.PathValue("workspaceId")
			if !ok || p.IsService() || !p.CanAccessWorkspace(workspaceID) || !SameOriginSubscription(r) {
				response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "skybot.schedule.forbidden"})
				return
			}
			fn(w, r, p, workspaceID)
		}))
	}
	mux.Handle("GET "+base, wrap(h.list))
	mux.Handle("POST "+base, wrap(h.create))
	mux.Handle("GET "+base+"/triage", wrap(h.listTriage))
	mux.Handle("POST "+base+"/triage/batch", wrap(h.batchTriage))
	mux.Handle("PUT "+base+"/{scheduleId}", wrap(h.update))
	mux.Handle("DELETE "+base+"/{scheduleId}", wrap(h.delete))
	mux.Handle("POST "+base+"/{scheduleId}/run", wrap(h.runNow))
	mux.Handle("POST "+base+"/{scheduleId}/cancel-run", wrap(h.cancelRun))
	mux.Handle("GET "+base+"/{scheduleId}/runs", wrap(h.listRuns))
	mux.Handle("POST "+base+"/runs/{runId}/read", wrap(h.markRunRead))
	mux.Handle("POST "+base+"/runs/{runId}/archive", wrap(h.archiveRun))
	mux.Handle("POST "+base+"/conversations/{conversationId}/read", wrap(h.markConversationRead))
}

func (h *scheduleRoutes) list(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	items, err := h.store.List(r.Context(), p.SubjectID, workspaceID)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, map[string]any{"items": items})
}

func (h *scheduleRoutes) create(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	input, ok := decodeScheduleInput(w, r)
	if !ok {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.schedule.invalid", Info: "Invalid schedule payload."})
		return
	}
	created, err := h.store.Create(r.Context(), p.SubjectID, workspaceID, input, time.Now().UTC())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, created)
}

func (h *scheduleRoutes) update(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	input, ok := decodeScheduleInput(w, r)
	if !ok {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.schedule.invalid", Info: "Invalid schedule payload."})
		return
	}
	updated, err := h.store.Update(r.Context(), p.SubjectID, workspaceID, r.PathValue("scheduleId"), input, time.Now().UTC())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, updated)
}

func (h *scheduleRoutes) delete(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	id := r.PathValue("scheduleId")
	if err := h.store.Delete(r.Context(), p.SubjectID, workspaceID, id, time.Now().UTC()); err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, map[string]any{"deleted": true, "id": id})
}

func (h *scheduleRoutes) runNow(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	claimed, err := h.store.ClaimManual(r.Context(), p.SubjectID, workspaceID, r.PathValue("scheduleId"), time.Now().UTC())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if h.poller != nil {
		dispatchBase := context.WithoutCancel(r.Context())
		go safego.Run("skybot.schedule_dispatch_claimed", func() { h.poller.DispatchClaimed(dispatchBase, claimed) })
	}
	response.OK(w, r, claimed.Run)
}

func (h *scheduleRoutes) cancelRun(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	runID, canceled, err := workspaceagent.CancelActiveScheduleRun(r.Context(), h.store, h.canceler, p, workspaceID, r.PathValue("scheduleId"), time.Now().UTC())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, map[string]any{"canceled": canceled, "runId": runID})
}

func (h *scheduleRoutes) listRuns(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	limit := parseScheduleLimit(r, 20)
	items, err := h.store.ListRuns(r.Context(), p.SubjectID, workspaceID, r.PathValue("scheduleId"), limit)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, map[string]any{"items": items})
}

func (h *scheduleRoutes) listTriage(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	filter := r.URL.Query().Get("filter")
	if filter != "unread" && filter != "archived" && filter != "all" {
		filter = "all"
	}
	page, err := h.store.ListTriage(r.Context(), p.SubjectID, workspaceID, filter, parseScheduleLimit(r, 40))
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, page)
}

func (h *scheduleRoutes) batchTriage(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	var payload struct {
		Action string   `json:"action"`
		RunIDs []string `json:"runIds"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxScheduleRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil || dec.Decode(new(any)) != io.EOF {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.schedule.invalid", Info: "Invalid batch triage payload."})
		return
	}
	if len(payload.RunIDs) > 200 {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.schedule.invalid", Info: "Too many run IDs."})
		return
	}
	count, err := h.store.BatchTriageRuns(r.Context(), p.SubjectID, workspaceID, payload.Action, payload.RunIDs, time.Now().UTC())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, map[string]any{"updated": count})
}

func (h *scheduleRoutes) markRunRead(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	read := true
	if r.Body != nil {
		var payload struct {
			Read *bool `json:"read"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&payload); err == nil && payload.Read != nil {
			read = *payload.Read
		} else if err != nil && !errors.Is(err, io.EOF) {
			response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.schedule.invalid", Info: "Invalid read payload."})
			return
		}
	}
	updated, err := h.store.MarkRunRead(r.Context(), p.SubjectID, workspaceID, r.PathValue("runId"), read, time.Now().UTC())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, updated)
}

func (h *scheduleRoutes) archiveRun(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	updated, err := h.store.ArchiveRun(r.Context(), p.SubjectID, workspaceID, r.PathValue("runId"), time.Now().UTC())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, updated)
}

func (h *scheduleRoutes) markConversationRead(w http.ResponseWriter, r *http.Request, p identity.Principal, workspaceID string) {
	count, err := h.store.MarkConversationRunsRead(r.Context(), p.SubjectID, workspaceID, r.PathValue("conversationId"), time.Now().UTC())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	response.OK(w, r, map[string]any{"updated": count})
}

func parseScheduleLimit(r *http.Request, fallback int) int {
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 100 {
			return parsed
		}
	}
	return fallback
}

func decodeScheduleInput(w http.ResponseWriter, r *http.Request) (workspaceagent.SkybotScheduleInput, bool) {
	var input workspaceagent.SkybotScheduleInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxScheduleRequestBytes))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		return workspaceagent.SkybotScheduleInput{}, false
	}
	return input, true
}

func writeScheduleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, workspaceagent.ErrScheduleCloudSandboxOnly):
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.schedule.cloud_sandbox_only", Info: "SkyBot schedules only run in your personal cloud sandbox."})
	case errors.Is(err, workspaceagent.ErrScheduleIntervalTooShort):
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.schedule.interval_too_short", Info: "Personal subscription schedules require at least a 15-minute interval."})
	case errors.Is(err, workspaceagent.ErrScheduleFailureArchive):
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.schedule.failure_archive_forbidden", Info: "Failed runs cannot be archived silently."})
	case errors.Is(err, workspaceagent.ErrInvalid):
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.schedule.invalid", Info: err.Error()})
	case errors.Is(err, workspaceagent.ErrScheduleNotFound):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "skybot.schedule.not_found", Info: "Schedule not found."})
	case errors.Is(err, workspaceagent.ErrScheduleConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "skybot.schedule.in_flight", Info: "A scheduled run is already in progress."})
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "skybot.schedule.failed", Info: "Schedule operation failed."})
	}
}
