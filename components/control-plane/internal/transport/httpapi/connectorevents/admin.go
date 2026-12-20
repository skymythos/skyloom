package connectorevents

import (
	"errors"
	"net/http"
	"strings"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	connevent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/event"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type adminView struct {
	ConnectorID      string     `json:"connectorId"`
	Provider         string     `json:"provider"`
	Supported        bool       `json:"supported"`
	ConnectorEnabled bool       `json:"connectorEnabled"`
	Enabled          bool       `json:"enabled"`
	Ready            bool       `json:"ready"`
	Reason           string     `json:"reason,omitempty"`
	Revision         uint64     `json:"revision"`
	Path             string     `json:"path"`
	WebhookURL       string     `json:"webhookUrl"`
	Secret           string     `json:"secret,omitempty"`
	VerifiedAt       *time.Time `json:"verifiedAt,omitempty"`
}

func requireOperator(w http.ResponseWriter, r *http.Request) bool {
	if _, err := authz.RequirePlatformOperator(r.Context()); err != nil {
		authorizationFailure(w, r, err)
		return false
	}
	return true
}
func validConnector(id string) bool {
	_, ok := agentsservice.GlobalConnectorEventIngressTarget(id)
	return ok
}
func (h *Handler) adminGet(w http.ResponseWriter, r *http.Request) {
	if !requireOperator(w, r) {
		return
	}
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "connectorId", Required: true}}})
	if err != nil || !validConnector(values.String("connectorId")) {
		invalidQuery(w, r)
		return
	}
	h.writeAdmin(w, r, values.String("connectorId"))
}

type adminSaveRequest struct {
	ConnectorID      string  `json:"connectorId"`
	Enabled          *bool   `json:"enabled"`
	ExpectedRevision *uint64 `json:"expectedRevision"`
}

func decodeAdminSave(r *http.Request) (adminSaveRequest, bool) {
	var body adminSaveRequest
	err := decode.JSONBody(r, &body, decode.DefaultBodyLimit)
	return body, err == nil && validConnector(body.ConnectorID) && body.Enabled != nil && body.ExpectedRevision != nil
}

func supportsSave(provider string, enabled bool) bool {
	_, supported := connevent.Lookup(provider)
	return !enabled || supported
}

func (h *Handler) adminSave(w http.ResponseWriter, r *http.Request) {
	if !requireOperator(w, r) {
		return
	}
	body, valid := decodeAdminSave(r)
	if !valid {
		invalidQuery(w, r)
		return
	}
	if h.config.Connectors == nil || h.config.Settings == nil {
		unavailable(w, r)
		return
	}
	provider, _, err := h.config.Connectors.ResolveEventConnector(r.Context(), body.ConnectorID)
	if err != nil {
		unavailable(w, r)
		return
	}
	if provider == "" {
		notFound(w, r)
		return
	}
	if !supportsSave(provider, *body.Enabled) {
		response.Failure(w, r, response.Fault{Status: 400, Code: "connector-events.unsupported", Info: "Connector does not support webhook events."})
		return
	}
	_, err = h.config.Settings.SaveWebhookSettings(r.Context(), body.ConnectorID, *body.Enabled, *body.ExpectedRevision)
	if err != nil {
		adminSaveFailure(w, r, err)
		return
	}
	h.writeAdmin(w, r, body.ConnectorID)
}

func adminSaveFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, agentsservice.ErrConflict):
		response.Failure(w, r, response.Fault{Status: 409, Code: "connector-events.conflict", Info: "Webhook settings have changed."})
	case errors.Is(err, agentsservice.ErrInvalid):
		invalidQuery(w, r)
	default:
		unavailable(w, r)
	}
}
func (h *Handler) writeAdmin(w http.ResponseWriter, r *http.Request, id string) {
	if h.config.Connectors == nil || h.config.Settings == nil || h.config.Evidence == nil {
		unavailable(w, r)
		return
	}
	provider, enabled, err := h.config.Connectors.ResolveEventConnector(r.Context(), id)
	if err != nil {
		unavailable(w, r)
		return
	}
	if provider == "" {
		notFound(w, r)
		return
	}
	settings, err := h.config.Settings.WebhookSettings(r.Context(), id)
	if err != nil {
		unavailable(w, r)
		return
	}
	_, supported := connevent.Lookup(provider)
	path := agentsservice.GlobalConnectorEventIngressPath(id)
	baseURL, err := h.publicBaseURL(r.Context())
	if err != nil {
		unavailable(w, r)
		return
	}
	view := adminView{ConnectorID: id, Provider: provider, Supported: supported, ConnectorEnabled: enabled, Enabled: settings.Enabled, Revision: settings.Revision, Path: path, WebhookURL: strings.TrimRight(baseURL, "/") + path}
	if err := h.adminVerification(r, &view); err != nil {
		unavailable(w, r)
		return
	}
	setAdminReadiness(&view)
	response.OK(w, r, view)
}

func (h *Handler) adminVerification(r *http.Request, view *adminView) error {
	if !view.Supported {
		return nil
	}
	secret, err := agentsservice.GlobalConnectorEventSecret(h.config.RootSecret, view.ConnectorID, view.Provider)
	if errors.Is(err, agentsservice.ErrUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	view.Secret = secret
	evidence, found, err := h.config.Evidence.ConnectorEventVerification(r.Context(), agentsservice.GlobalConnectorEventScope, view.ConnectorID)
	if err != nil {
		return err
	}
	if found && evidence.Provider == view.Provider && evidence.SecretFingerprint == agentsservice.ConnectorEventSecretFingerprint(secret) {
		view.VerifiedAt = &evidence.VerifiedAt
	}
	return nil
}

func setAdminReadiness(view *adminView) {
	switch {
	case !view.Supported:
		view.Reason = "unsupported"
	case !view.ConnectorEnabled:
		view.Reason = ConnectorReasonDisabled
	case !view.Enabled:
		view.Reason = ConnectorReasonWebhookDisabled
	case view.VerifiedAt == nil:
		view.Reason = ConnectorReasonNotConfigured
	default:
		view.Ready = true
	}
}
