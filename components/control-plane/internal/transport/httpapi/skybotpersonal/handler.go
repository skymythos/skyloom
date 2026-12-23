package skybotpersonal

import (
	"context"
	"errors"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	store "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const prefix = "/api/v1/skybot/personal-runner/"

type runnerStore interface {
	Status(context.Context, string) (store.Status, error)
	CreatePairing(context.Context, string) (store.Pairing, error)
	Pair(context.Context, string) (store.Device, error)
	RequestConnection(context.Context, string, string) (store.Job, error)
	Unpair(context.Context, string) error
	Claim(context.Context, string) (*store.Job, error)
	ActiveJob(context.Context, string, string) (*store.Job, error)
	Heartbeat(context.Context, string, string) (bool, error)
	Complete(context.Context, string, string, store.Completion) error
	Submit(context.Context, string, store.Inference) (store.Job, error)
	Result(context.Context, string, string, string) (string, store.Completion, error)
	Cancel(context.Context, string, string) error
}

type activePrincipal func(context.Context, string) (iam.Principal, error)

type Handler struct {
	store            runnerStore
	resolvePrincipal activePrincipal
}

func New(database runnerStore, resolve activePrincipal) Handler {
	return Handler{store: database, resolvePrincipal: resolve}
}

// Register 把浏览器会话入口与设备凭据入口分开注册。设备端不接受浏览器的账号身份。
func (h Handler) Register(mux *http.ServeMux, authenticate func(http.Handler) http.Handler) {
	for pattern, handler := range map[string]http.HandlerFunc{
		"GET " + prefix + "status":      h.status,
		"POST " + prefix + "pair":       h.createPairing,
		"POST " + prefix + "connect":    h.connection(store.KindConnect),
		"POST " + prefix + "disconnect": h.connection(store.KindDisconnect),
		"POST " + prefix + "refresh":    h.connection(store.KindRefresh),
		"POST " + prefix + "unpair":     h.unpair,
		"POST " + prefix + "chat/run":   h.inference(store.UsageChat),
		"POST " + prefix + "task/run":   h.inference(store.UsageTask),
		"GET " + prefix + "result":      h.result,
		"POST " + prefix + "cancel":     h.cancel,
	} {
		mux.Handle(pattern, authenticate(handler))
	}
	mux.HandleFunc("POST "+prefix+"device/pair", h.pair)
	mux.HandleFunc("POST "+prefix+"device/claim", h.claim)
	mux.HandleFunc("POST "+prefix+"device/complete", h.complete)
}

func (h Handler) status(w http.ResponseWriter, r *http.Request) {
	owner, ok := personalOwner(w, r)
	if !ok {
		return
	}
	status, err := h.store.Status(r.Context(), owner.SubjectID)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, status)
}

func (h Handler) createPairing(w http.ResponseWriter, r *http.Request) {
	owner, ok := personalOwner(w, r)
	if !ok || !readBody(w, r, &struct{}{}) {
		return
	}
	pairing, err := h.store.CreatePairing(r.Context(), owner.SubjectID)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.Created(w, r, pairing)
}

func (h Handler) connection(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner, ok := personalOwner(w, r)
		if !ok || !readBody(w, r, &struct{}{}) {
			return
		}
		job, err := h.store.RequestConnection(r.Context(), owner.SubjectID, kind)
		if err != nil {
			failure(w, r, err)
			return
		}
		response.Accepted(w, r, job)
	}
}

func (h Handler) unpair(w http.ResponseWriter, r *http.Request) {
	owner, ok := personalOwner(w, r)
	if !ok || !readBody(w, r, &struct{}{}) {
		return
	}
	writeResult(w, r, h.store.Unpair(r.Context(), owner.SubjectID))
}

func (h Handler) pair(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Code string `json:"code"`
	}
	if !readBody(w, r, &input) {
		return
	}
	device, err := h.store.Pair(r.Context(), input.Code)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.Created(w, r, device)
}

func (h Handler) claim(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ActiveJobID string `json:"activeJobId,omitempty"`
	}
	token, ok := deviceToken(w, r)
	if !ok || !readBody(w, r, &input) {
		return
	}
	value, err := h.claimJob(r.Context(), token, input.ActiveJobID)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

type claimResult struct {
	Job          *store.Job `json:"job"`
	CancelActive bool       `json:"cancelActive,omitempty"`
}

func (h Handler) claimJob(ctx context.Context, token, activeJobID string) (claimResult, error) {
	if activeJobID != "" {
		cancel, err := h.heartbeat(ctx, token, activeJobID)
		return claimResult{CancelActive: cancel}, err
	}
	job, err := h.store.Claim(ctx, token)
	if err != nil || job == nil {
		return claimResult{}, err
	}
	if !h.jobOwnerAuthorized(ctx, job) {
		err = h.store.Complete(ctx, token, job.ID, store.Completion{Error: "unauthorized"})
		return claimResult{}, err
	}
	return claimResult{Job: job}, nil
}

func (h Handler) heartbeat(ctx context.Context, token, id string) (bool, error) {
	job, err := h.store.ActiveJob(ctx, token, id)
	if err != nil || job == nil {
		return true, err
	}
	if !h.jobOwnerAuthorized(ctx, job) {
		return true, h.store.Cancel(ctx, job.OwnerID, id)
	}
	return h.store.Heartbeat(ctx, token, id)
}

func (h Handler) jobOwnerAuthorized(ctx context.Context, job *store.Job) bool {
	if job.OwnerID == "" || h.resolvePrincipal == nil {
		return false
	}
	principal, err := h.resolvePrincipal(ctx, job.OwnerID)
	if err != nil || principal.SubjectID != job.OwnerID || principal.IsService() {
		return false
	}
	if job.Kind != store.KindInference {
		return true
	}
	return mayRun(principal, job.WorkspaceID, job.Usage)
}

func (h Handler) complete(w http.ResponseWriter, r *http.Request) {
	var input struct {
		JobID string `json:"jobId"`
		store.Completion
	}
	token, ok := deviceToken(w, r)
	if !ok || !readBody(w, r, &input) {
		return
	}
	writeResult(w, r, h.store.Complete(r.Context(), token, input.JobID, input.Completion))
}

func deviceToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	value, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || value == "" || len(value) > 200 || strings.ContainsAny(value, " \r\n\t") {
		failure(w, r, store.ErrUnauthorized)
		return "", false
	}
	return value, true
}

func personalOwner(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	w.Header().Set("Cache-Control", "no-store")
	principal, err := authz.Principal(r.Context())
	if err != nil || principal.IsService() {
		failure(w, r, store.ErrUnauthorized)
		return iam.Principal{}, false
	}
	return principal, true
}

func readBody(w http.ResponseWriter, r *http.Request, input any) bool {
	w.Header().Set("Cache-Control", "no-store")
	if err := decode.JSONBody(r, input, 256<<10); err != nil {
		failure(w, r, store.ErrInvalid)
		return false
	}
	return true
}

func writeResult(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, nil)
}

func failure(w http.ResponseWriter, r *http.Request, err error) {
	status, code := http.StatusInternalServerError, "failed"
	switch {
	case errors.Is(err, store.ErrRetired):
		status, code = http.StatusGone, "retired"
	case errors.Is(err, store.ErrUnauthorized):
		status, code = http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, store.ErrUnavailable):
		status, code = http.StatusServiceUnavailable, "unavailable"
	case errors.Is(err, store.ErrInvalid):
		status, code = http.StatusBadRequest, "invalid"
	case errors.Is(err, store.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, store.ErrConflict):
		status, code = http.StatusConflict, "conflict"
	}
	response.Failure(w, r, response.Fault{Status: status, Code: "skybot.personal_runner." + code})
}
