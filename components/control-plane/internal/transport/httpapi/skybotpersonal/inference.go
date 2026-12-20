package skybotpersonal

import (
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	store "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h Handler) inference(usage string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			WorkspaceID string `json:"workspaceId"`
			Runtime     string `json:"runtime,omitempty"`
			Model       string `json:"model"`
			Prompt      string `json:"prompt"`
		}
		owner, ok := personalOwner(w, r)
		if !ok || !readBody(w, r, &input) {
			return
		}
		if !mayRun(owner, input.WorkspaceID, usage) {
			failure(w, r, store.ErrNotFound)
			return
		}
		runtime := input.Runtime
		if usage == store.UsageChat && runtime == "" {
			runtime = store.RuntimePi
		}
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if key == "" || len(key) > 200 {
			failure(w, r, store.ErrInvalid)
			return
		}
		job, err := h.store.Submit(r.Context(), owner.SubjectID, store.Inference{
			Usage: usage, Runtime: runtime, Model: input.Model, Prompt: input.Prompt,
			WorkspaceID: input.WorkspaceID, IdempotencyKey: key,
		})
		if err != nil {
			failure(w, r, err)
			return
		}
		response.Accepted(w, r, map[string]string{"jobId": job.ID})
	}
}

func mayRun(p iam.Principal, workspace, usage string) bool {
	if workspace == "" {
		return false
	}
	switch usage {
	case store.UsageChat:
		return p.CanAccessWorkspace(workspace)
	case store.UsageTask:
		return p.CanWriteWorkspace(workspace)
	default:
		return false
	}
}

func (h Handler) result(w http.ResponseWriter, r *http.Request) {
	owner, ok := personalOwner(w, r)
	if !ok {
		return
	}
	ws, id := r.URL.Query().Get("workspaceId"), r.URL.Query().Get("jobId")
	state, result, err := h.inferenceResult(r, owner, ws, id)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, struct {
		State string `json:"state"`
		store.Completion
	}{State: state, Completion: result})
}

func (h Handler) cancel(w http.ResponseWriter, r *http.Request) {
	var input struct {
		WorkspaceID string `json:"workspaceId"`
		JobID       string `json:"jobId"`
	}
	owner, ok := personalOwner(w, r)
	if !ok || !readBody(w, r, &input) {
		return
	}
	if _, _, err := h.inferenceResult(r, owner, input.WorkspaceID, input.JobID); err != nil {
		failure(w, r, err)
		return
	}
	writeResult(w, r, h.store.Cancel(r.Context(), owner.SubjectID, input.JobID))
}

func (h Handler) inferenceResult(r *http.Request, owner iam.Principal, ws, id string) (string, store.Completion, error) {
	if ws == "" || !owner.CanAccessWorkspace(ws) {
		return "", store.Completion{}, store.ErrNotFound
	}
	return h.store.Result(r.Context(), owner.SubjectID, ws, id)
}
