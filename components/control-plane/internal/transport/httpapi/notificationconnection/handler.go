package notificationhttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	notifications "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type Handler struct{ Service *notifications.Service }

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p, ok := iam.PrincipalFromContext(r.Context())
	if !ok {
		failure(w, r, notifications.ErrForbidden)
		return
	}
	if h.Service == nil {
		failure(w, r, notifications.ErrUnavailable)
		return
	}
	var result any
	var err error
	switch r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/notification-connections/") {
	case "GET list":
		result, err = h.Service.List(r.Context(), p, r.URL.Query().Get("scope"), r.URL.Query().Get("workspaceId"))
	case "GET usable":
		result, err = h.Service.Usable(r.Context(), p, r.URL.Query().Get("workspaceId"))
	case "GET oauth-options":
		result, err = h.Service.OAuthOptions(r.Context(), p, r.URL.Query().Get("workspaceId"))
	case "POST save":
		var request notifications.SaveRequest
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		d.DisallowUnknownFields()
		if d.Decode(&request) != nil || d.Decode(&struct{}{}) != io.EOF {
			failure(w, r, notifications.ErrInvalid)
			return
		}
		result, err = h.Service.Save(r.Context(), p, request)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func failure(w http.ResponseWriter, r *http.Request, err error) {
	status, code := http.StatusServiceUnavailable, "notification_connection.unavailable"
	switch {
	case errors.Is(err, notifications.ErrForbidden):
		status, code = http.StatusForbidden, "notification_connection.forbidden"
	case errors.Is(err, notifications.ErrInvalid):
		status, code = http.StatusBadRequest, "notification_connection.invalid"
	case errors.Is(err, notifications.ErrConflict):
		status, code = http.StatusConflict, "notification_connection.conflict"
	case errors.Is(err, notifications.ErrNotFound):
		status, code = http.StatusNotFound, "notification_connection.not_found"
	case errors.Is(err, notifications.ErrAuthorization):
		status, code = http.StatusForbidden, "notification_connection.authorization_required"
	}
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: code})
}
