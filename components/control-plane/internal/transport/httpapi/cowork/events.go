package agentshttp

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type EventsHandler struct{ Queue *agentsservice.EventQueue }
type eventCommand struct {
	DeliveryID         string                   `json:"deliveryId,omitempty"`
	WorkspaceID        string                   `json:"workspaceId"`
	DefinitionID       string                   `json:"definitionId,omitempty"`
	Revision           uint64                   `json:"revision,omitempty"`
	Inputs             map[string]any           `json:"inputs,omitempty"`
	Subscription       *automation.Subscription `json:"subscription,omitempty"`
	ExpectedGeneration uint64                   `json:"expectedGeneration,omitempty"`
}

func (h EventsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req eventCommand
	workspace := r.URL.Query().Get("workspaceId")
	if r.Method == "POST" {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		d.DisallowUnknownFields()
		if d.Decode(&req) != nil {
			failure(w, r, agentsservice.ErrInvalid)
			return
		}
		var extra any
		if d.Decode(&extra) != io.EOF {
			failure(w, r, agentsservice.ErrInvalid)
			return
		}
		workspace = req.WorkspaceID
	}
	p, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	if h.Queue == nil {
		failure(w, r, agentsservice.ErrUnavailable)
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/api/v1/cowork-events/")
	var result any
	switch r.Method + " " + op {
	case "POST request-run":
		result, err = h.Queue.RequestRun(r.Context(), p, workspace, req.DefinitionID, req.Revision, req.Inputs, r.Header.Get("Idempotency-Key"))
	case "POST subscription-save":
		if req.Subscription == nil || req.Subscription.WorkspaceID != workspace {
			err = agentsservice.ErrInvalid
		} else {
			result, err = h.Queue.SaveSubscription(r.Context(), p, *req.Subscription, req.ExpectedGeneration)
		}
	case "GET subscription-list":
		result, err = h.Queue.Subscriptions(r.Context(), workspace)
	case "GET delivery-list":
		result, err = h.Queue.Deliveries(r.Context(), workspace)
	case "POST delivery-retry":
		if p.SubjectID == "" {
			err = agentsservice.ErrForbidden
		} else {
			err = h.Queue.RetryDeliveryAuthorized(r.Context(), p, workspace, req.DeliveryID)
			result = map[string]bool{"accepted": err == nil}
		}
	case "GET event-list":
		result, err = h.Queue.List(r.Context(), workspace)
	case "GET event-get":
		result, err = h.Queue.Receipt(r.Context(), workspace, r.URL.Query().Get("source"), r.URL.Query().Get("eventId"))
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		failure(w, r, err)
		return
	}
	if op == "request-run" {
		response.Accepted(w, r, result)
	} else {
		response.OK(w, r, result)
	}
}
