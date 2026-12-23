package runtimeadmin

import (
	"context"
	"errors"
	"net/http"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

type browserFeatureService interface {
	BrowserFeature(context.Context, identity.Principal, string) (runtimefeature.Status, error)
	ControlBrowserFeature(context.Context, identity.Principal, development.BrowserFeatureCommand) (runtimefeature.Status, error)
}

func (h *Handler) browserFeature(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "id", Required: true})
	if !ok {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	service, ok := h.services.DevelopmentEnvironments.(browserFeatureService)
	if !ok {
		featureFailure(w, r, development.ErrRuntimeFeatureUnsupported)
		return
	}
	value, err := service.BrowserFeature(r.Context(), p, values.String("id"))
	if err != nil {
		featureFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) controlBrowserFeature(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var input development.BrowserFeatureCommand
	if !body(w, r, &input) {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	service, ok := h.services.DevelopmentEnvironments.(browserFeatureService)
	if !ok {
		featureFailure(w, r, development.ErrRuntimeFeatureUnsupported)
		return
	}
	value, err := service.ControlBrowserFeature(r.Context(), p, input)
	if err != nil {
		featureFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func featureFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, development.ErrRuntimeFeatureUnsupported):
		fail(w, r, 503, "runtime_feature.unsupported", "Update the Sandbox runtime to use optional features.")
	case errors.Is(err, development.ErrRuntimeFeatureUnavailable):
		fail(w, r, 503, "runtime_feature.unavailable", "The optional feature is unavailable. Refresh its status.")
	case errors.Is(err, development.ErrRuntimeFeatureConflict):
		fail(w, r, 409, "runtime_feature.conflict", "Feature status changed. Refresh before retrying.")
	default:
		developmentFailure(w, r, err)
	}
}
