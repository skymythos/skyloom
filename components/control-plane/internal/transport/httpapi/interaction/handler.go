// Package interactionhttp 将可信 Web 身份与统一交互合同连接，不拥有来源状态或审批规则。
package interactionhttp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const prefix = "/api/v1/interactions/"

type decisionItems interface {
	SubmitDecision(context.Context, domain.Intent) (domain.Receipt, error)
}

func submitDecision(items Items, ctx context.Context, intent domain.Intent) (domain.Receipt, error) {
	if shared, ok := items.(decisionItems); ok {
		return shared.SubmitDecision(ctx, intent)
	}
	return items.SubmitItem(ctx, intent)
}

type Items interface {
	List(context.Context, domain.Scope, domain.ListOptions) (domain.ItemPage, error)
	GetItem(context.Context, domain.Scope, string) (domain.Item, error)
	SubmitItem(context.Context, domain.Intent) (domain.Receipt, error)
}
type Operations interface {
	Get(context.Context, domain.Scope, string) (domain.Receipt, error)
	Lookup(context.Context, domain.Scope, string) (domain.Receipt, error)
}
type Handler struct {
	items      Items
	operations Operations
}

func New(items Items, operations Operations) *Handler {
	return &Handler{items: items, operations: operations}
}
func (h *Handler) Paths() []string {
	return []string{prefix + "item-list", prefix + "item-get", prefix + "action-submit", prefix + "operation-get", prefix + "operation-lookup"}
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	name := strings.TrimPrefix(r.URL.Path, prefix)
	method := http.MethodGet
	switch name {
	case "action-submit":
		method = http.MethodPost
	case "item-list", "item-get", "operation-get", "operation-lookup":
	default:
		failure(w, r, http.StatusNotFound, "request.not_found")
		return
	}
	if r.URL.Path != prefix+name {
		failure(w, r, http.StatusNotFound, "request.not_found")
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		failure(w, r, http.StatusMethodNotAllowed, "request.method_not_allowed")
		return
	}
	if _, err := authz.Principal(r.Context()); err != nil {
		writeError(w, r, err)
		return
	}
	if h == nil || h.items == nil || h.operations == nil {
		writeError(w, r, domain.ErrUnavailable)
		return
	}
	if name == "action-submit" {
		h.submit(w, r)
		return
	}
	fields := []decode.Field{{Name: "workspaceId", Required: true}}
	switch name {
	case "item-list":
		fields = append(fields, decode.Field{Name: "cursor"}, decode.Field{Name: "limit"}, decode.Field{Name: "taskId"})
	case "item-get":
		fields = append(fields, decode.Field{Name: "itemId", Required: true})
	case "operation-get":
		fields = append(fields, decode.Field{Name: "operationId", Required: true})
	}
	values, err := decode.Query(r, decode.Spec{Fields: fields})
	if err != nil {
		writeError(w, r, domain.ErrInvalid)
		return
	}
	scope, err := scopeFrom(r, values.String("workspaceId"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	var result any
	switch name {
	case "item-list":
		limit := 20
		if raw := values.String("limit"); raw != "" {
			limit, err = strconv.Atoi(raw)
			if err != nil || limit < 1 || limit > 100 {
				writeError(w, r, domain.ErrInvalid)
				return
			}
		}
		h.listItems(w, r, scope, domain.ListOptions{Cursor: values.String("cursor"), Limit: limit, TaskID: values.String("taskId")})
		return
	case "item-get":
		result, err = h.items.GetItem(r.Context(), scope, values.String("itemId"))
	case "operation-get":
		result, err = h.operations.Get(r.Context(), scope, values.String("operationId"))
	case "operation-lookup":
		key, valid := idempotencyKey(r)
		if !valid {
			writeError(w, r, domain.ErrInvalid)
			return
		}
		result, err = h.operations.Lookup(r.Context(), scope, key)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	response.OK(w, r, result)
}
func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	var input struct {
		WorkspaceID            string            `json:"workspaceId"`
		ItemID                 string            `json:"itemId"`
		ExpectedRequestVersion string            `json:"expectedRequestVersion"`
		ActionID               string            `json:"actionId"`
		Inputs                 map[string]string `json:"inputs"`
	}
	if err := decode.JSONBody(r, &input, 64*1024); err != nil {
		writeError(w, r, domain.ErrInvalid)
		return
	}
	scope, err := scopeFrom(r, input.WorkspaceID)
	if err != nil {
		writeError(w, r, err)
		return
	}
	key, valid := idempotencyKey(r)
	if !valid {
		writeError(w, r, domain.ErrInvalid)
		return
	}
	receipt, err := submitDecision(h.items, r.Context(), domain.Intent{Scope: scope, IdempotencyKey: key, ItemID: input.ItemID, RequestVersion: input.ExpectedRequestVersion, ActionID: input.ActionID, Inputs: input.Inputs})
	if err != nil {
		writeError(w, r, err)
		return
	}
	if receipt.State == domain.Confirmed || receipt.State == domain.Rejected {
		response.OK(w, r, receipt)
		return
	}
	response.Accepted(w, r, receipt)
}
func scopeFrom(r *http.Request, workspace string) (domain.Scope, error) {
	if strings.TrimSpace(workspace) == "" || len(workspace) > 200 {
		return domain.Scope{}, domain.ErrInvalid
	}
	p, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		return domain.Scope{}, err
	}
	return domain.Scope{WorkspaceID: workspace, ActorUserID: p.SubjectID}, nil
}
func idempotencyKey(r *http.Request) (string, bool) {
	values := r.Header.Values("Idempotency-Key")
	if len(values) != 1 {
		return "", false
	}
	key := values[0]
	return key, key != "" && key == strings.TrimSpace(key) && len(key) <= 200 && !strings.ContainsAny(key, "\r\n\x00")
}
func failure(w http.ResponseWriter, r *http.Request, status int, code string) {
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: http.StatusText(status)})
}
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, code := http.StatusInternalServerError, "interaction.internal"
	switch {
	case errors.Is(err, authz.ErrUnauthenticated):
		status, code = http.StatusUnauthorized, "auth.unauthenticated"
	case errors.Is(err, authz.ErrForbidden), errors.Is(err, domain.ErrForbidden):
		status, code = http.StatusForbidden, "interaction.forbidden"
	case errors.Is(err, domain.ErrInvalid):
		status, code = http.StatusBadRequest, "interaction.invalid_input"
	case errors.Is(err, domain.ErrNotFound):
		status, code = http.StatusNotFound, "interaction.not_found"
	case errors.Is(err, domain.ErrVersionConflict):
		status, code = http.StatusConflict, "interaction.version_conflict"
	case errors.Is(err, domain.ErrAlreadyResolved):
		status, code = http.StatusConflict, "interaction.already_resolved"
	case errors.Is(err, domain.ErrConflict):
		status, code = http.StatusConflict, "interaction.idempotency_conflict"
	case errors.Is(err, domain.ErrUnavailable):
		status, code = http.StatusServiceUnavailable, "interaction.source_unavailable"
	}
	failure(w, r, status, code)
}
