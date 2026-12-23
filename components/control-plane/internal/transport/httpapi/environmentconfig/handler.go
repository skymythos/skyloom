// Package environmentconfighttp exposes logical environment configuration without
// returning stored platform or artifact secret values.
package environmentconfighttp

import (
	"context"
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"net/http"
	"sort"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const prefix = "/api/v1/environment-config/"

type VariableService interface {
	PersonalEnvironment(context.Context, iam.Principal) (environmentconfig.Environment, error)
	ListVariables(context.Context, iam.Principal, string) ([]environmentconfig.Variable, error)
	SaveVariable(context.Context, iam.Principal, environmentconfig.SaveVariableRequest) (environmentconfig.Variable, error)
	DeleteVariable(context.Context, iam.Principal, environmentconfig.DeleteVariableRequest) error
}

type Service interface {
	ListEnvironments(context.Context, iam.Principal, string) ([]environmentconfig.Environment, error)
	SaveEnvironment(context.Context, iam.Principal, environmentconfig.SaveEnvironmentRequest) (environmentconfig.Environment, error)
	DeleteEnvironment(context.Context, iam.Principal, environmentconfig.DeleteEnvironmentRequest) error
	EnvironmentUsedBy(context.Context, iam.Principal, string) ([]environmentconfig.EnvironmentUser, error)
	ListEnvironmentDetails(context.Context, iam.Principal, string) ([]environmentconfig.EnvironmentDetails, error)
	ListPlatformValues(context.Context, iam.Principal, string) ([]environmentconfig.ValueStatus, error)
	SavePlatformValue(context.Context, iam.Principal, environmentconfig.SaveValueRequest) (environmentconfig.ValueStatus, error)
	ListArtifactValues(context.Context, iam.Principal, environmentconfig.ArtifactKind, string, string, string, string) ([]environmentconfig.ValueStatus, error)
	SaveArtifactValue(context.Context, iam.Principal, environmentconfig.SaveValueRequest) (environmentconfig.ValueStatus, error)
	GetTemplate(context.Context, iam.Principal, environmentconfig.ArtifactKind, string, string, string) (environmentconfig.Template, error)
	SaveTemplate(context.Context, iam.Principal, environmentconfig.SaveTemplateRequest) (environmentconfig.Template, error)
	ListReleases(context.Context, iam.Principal, environmentconfig.ArtifactKind, string, string, string) ([]environmentconfig.Release, error)
	Publish(context.Context, iam.Principal, environmentconfig.PublishRequest) (environmentconfig.Release, error)
	Preview(context.Context, iam.Principal, environmentconfig.ResolveRequest) (environmentconfig.Preview, error)
	ResolveForUse(context.Context, iam.Principal, environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error)
}
type Handler struct{ service Service }

func New(service Service) *Handler { return &Handler{service: service} }

var methods = map[string]string{"personal-environment": http.MethodGet, "variables": http.MethodGet, "variables/save": http.MethodPost, "variables/delete": http.MethodPost, "environments": http.MethodGet, "environments/save": http.MethodPost, "environments/delete": http.MethodPost, "environments/used-by": http.MethodGet, "environments/details": http.MethodGet, "platform-values": http.MethodGet, "platform-values/save": http.MethodPost, "artifact-values": http.MethodGet, "artifact-values/save": http.MethodPost, "artifact-template": http.MethodGet, "artifact-template/save": http.MethodPost, "template-releases": http.MethodGet, "publish": http.MethodPost, "preview": http.MethodPost, "use-snapshots": http.MethodPost}

func (h *Handler) Paths() []string {
	out := make([]string, 0, len(methods))
	for p := range methods {
		out = append(out, prefix+p)
	}
	sort.Strings(out)
	return out
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	op := strings.TrimPrefix(r.URL.Path, prefix)
	method, ok := methods[op]
	if !ok || r.URL.Path == op {
		fail(w, r, http.StatusNotFound, "request.not_found", "The requested operation was not found.")
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		fail(w, r, http.StatusMethodNotAllowed, "request.method_not_allowed", "This operation does not support that HTTP method.")
		return
	}
	if method == http.MethodPost && strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
		fail(w, r, http.StatusBadRequest, "request.idempotency_key_required", "Idempotency-Key is required for commands.")
		return
	}
	if h == nil || h.service == nil {
		fail(w, r, http.StatusServiceUnavailable, "environment_config.unavailable", "Environment configuration service is unavailable.")
		return
	}
	p, err := authz.Principal(r.Context())
	if err != nil {
		fail(w, r, http.StatusUnauthorized, "auth.unauthenticated", "Authentication is required.")
		return
	}
	if r.Method == http.MethodGet && !validQuery(w, r, op) {
		return
	}
	h.dispatch(w, r, p, op)
}

func validQuery(w http.ResponseWriter, r *http.Request, operation string) bool {
	fields := map[string][]decode.Field{
		"environments":         {{Name: "workspaceId"}},
		"personal-environment": {},
		"variables":            {{Name: "environmentId", Required: true}},
		"environments/used-by": {{Name: "environmentId", Required: true}},
		"environments/details": {{Name: "workspaceId", Required: true}},
		"platform-values":      {{Name: "environmentId", Required: true}},
		"artifact-values":      {{Name: "artifactKind", Required: true}, {Name: "artifactId", Required: true}, {Name: "artifactVersion", Required: true}, {Name: "workspaceId"}, {Name: "environmentId", Required: true}},
		"artifact-template":    {{Name: "artifactKind", Required: true}, {Name: "artifactId", Required: true}, {Name: "artifactVersion", Required: true}, {Name: "workspaceId"}},
		"template-releases":    {{Name: "artifactKind", Required: true}, {Name: "artifactId", Required: true}, {Name: "artifactVersion", Required: true}, {Name: "workspaceId"}},
	}
	_, err := decode.Query(r, decode.Spec{Fields: fields[operation]})
	if err != nil {
		fail(w, r, http.StatusBadRequest, "request.invalid", "The request is invalid.")
		return false
	}
	return true
}
func (h *Handler) dispatch(w http.ResponseWriter, r *http.Request, p iam.Principal, op string) {
	if h.dispatchVariables(w, r, p, op) {
		return
	}
	if h.dispatchEnvironment(w, r, p, op) {
		return
	}
	q := r.URL.Query()
	kind := environmentconfig.ArtifactKind(q.Get("artifactKind"))
	switch op {
	case "platform-values":
		v, e := h.service.ListPlatformValues(r.Context(), p, q.Get("environmentId"))
		h.write(w, r, v, e)
	case "platform-values/save":
		var x environmentconfig.SaveValueRequest
		if !body(w, r, &x) {
			return
		}
		v, e := h.service.SavePlatformValue(r.Context(), p, x)
		h.write(w, r, v, e)
	case "artifact-values":
		v, e := h.service.ListArtifactValues(r.Context(), p, kind, q.Get("artifactId"), q.Get("artifactVersion"), q.Get("workspaceId"), q.Get("environmentId"))
		h.write(w, r, v, e)
	case "artifact-values/save":
		var x environmentconfig.SaveValueRequest
		if !body(w, r, &x) {
			return
		}
		v, e := h.service.SaveArtifactValue(r.Context(), p, x)
		h.write(w, r, v, e)
	case "artifact-template":
		v, e := h.service.GetTemplate(r.Context(), p, kind, q.Get("artifactId"), q.Get("artifactVersion"), q.Get("workspaceId"))
		h.write(w, r, v, e)
	case "artifact-template/save":
		var x environmentconfig.SaveTemplateRequest
		if !body(w, r, &x) {
			return
		}
		v, e := h.service.SaveTemplate(r.Context(), p, x)
		h.write(w, r, v, e)
	case "template-releases":
		v, e := h.service.ListReleases(r.Context(), p, kind, q.Get("artifactId"), q.Get("artifactVersion"), q.Get("workspaceId"))
		h.write(w, r, v, e)
	case "publish":
		var x environmentconfig.PublishRequest
		if !body(w, r, &x) {
			return
		}
		v, e := h.service.Publish(r.Context(), p, x)
		h.write(w, r, v, e)
	case "preview":
		var x environmentconfig.ResolveRequest
		if !body(w, r, &x) {
			return
		}
		v, e := h.service.Preview(r.Context(), p, x)
		h.write(w, r, v, e)
	case "use-snapshots":
		var x environmentconfig.ResolveRequest
		if !body(w, r, &x) {
			return
		}
		if strings.TrimSpace(x.UseID) == "" {
			x.UseID = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		}
		v, e := h.service.ResolveForUse(r.Context(), p, x)
		if e != nil {
			h.write(w, r, nil, e)
			return
		}
		h.write(w, r, publicSnapshot(v), nil)
	}
}

// dispatchEnvironment 处理环境本身的操作。op 不是环境操作时返回 false。
func (h *Handler) dispatchEnvironment(w http.ResponseWriter, r *http.Request, p iam.Principal, op string) bool {
	q := r.URL.Query()
	switch op {
	case "environments":
		v, e := h.service.ListEnvironments(r.Context(), p, q.Get("workspaceId"))
		h.write(w, r, v, e)
	case "environments/save":
		var x environmentconfig.SaveEnvironmentRequest
		if body(w, r, &x) {
			v, e := h.service.SaveEnvironment(r.Context(), p, x)
			h.write(w, r, v, e)
		}
	case "environments/delete":
		var x environmentconfig.DeleteEnvironmentRequest
		if body(w, r, &x) {
			e := h.service.DeleteEnvironment(r.Context(), p, x)
			h.write(w, r, map[string]string{"environmentId": strings.TrimSpace(x.EnvironmentID)}, e)
		}
	case "environments/used-by":
		v, e := h.service.EnvironmentUsedBy(r.Context(), p, q.Get("environmentId"))
		h.write(w, r, v, e)
	case "environments/details":
		v, e := h.service.ListEnvironmentDetails(r.Context(), p, q.Get("workspaceId"))
		h.write(w, r, v, e)
	default:
		return false
	}
	return true
}

type snapshotProjection struct {
	ID              string                        `json:"id"`
	UseID           string                        `json:"useId"`
	Artifact        environmentconfig.ArtifactRef `json:"artifact"`
	TemplateVersion string                        `json:"templateVersion"`
	EnvironmentID   string                        `json:"environmentId"`
	RenderedContent json.RawMessage               `json:"renderedContent"`
	Digest          string                        `json:"digest"`
	CreatedAt       time.Time                     `json:"createdAt"`
}

func publicSnapshot(v environmentconfig.UseSnapshot) snapshotProjection {
	return snapshotProjection{v.ID, v.UseID, v.Artifact, v.TemplateVersion, v.EnvironmentID, api.RedactOAuthSecrets(v.MaskedRenderedContent), v.Digest, v.CreatedAt}
}
func body(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := decode.JSONBody(r, target, 2<<20); err != nil {
		fail(w, r, http.StatusBadRequest, "request.invalid", "The request is invalid.")
		return false
	}
	return true
}
func (h *Handler) write(w http.ResponseWriter, r *http.Request, v any, err error) {
	if err == nil {
		switch value := v.(type) {
		case environmentconfig.Template:
			value.Content = api.RedactOAuthSecrets(value.Content)
			v = value
		case environmentconfig.Release:
			value.Content = api.RedactOAuthSecrets(value.Content)
			v = value
		case []environmentconfig.Release:
			out := append([]environmentconfig.Release(nil), value...)
			for i := range out {
				out[i].Content = api.RedactOAuthSecrets(out[i].Content)
			}
			v = out
		case environmentconfig.Preview:
			value.RenderedContent = api.RedactOAuthSecrets(value.RenderedContent)
			v = value
		}
		response.OK(w, r, v)
		return
	}
	if conflict, ok := errors.AsType[*api.EnvironmentKeyConflict](err); ok {
		response.Failure(w, r, response.Fault{Status: 400, Code: "environment_config.namespace_conflict", Info: conflict.Error(), Data: conflict})
		return
	}
	if missing, ok := errors.AsType[*environmentconfig.MissingKeysError](err); ok {
		response.Failure(w, r, response.Fault{Status: 422, Code: "environment_config.missing_keys", Info: "Required environment keys are missing.", Data: missing})
		return
	}
	if inUse, ok := errors.AsType[*environmentconfig.InUseError](err); ok {
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "environment.in_use", Info: "The environment is used by flows or assistants.", Data: inUse})
		return
	}
	switch {
	case errors.Is(err, environmentconfig.ErrCapabilityNotFound):
		fail(w, r, http.StatusUnprocessableEntity, "environment_config.capability_not_found", "One or more selected capabilities no longer exist. Remove unavailable items and retry.")
	case errors.Is(err, environmentconfig.ErrInvalid):
		fail(w, r, 400, "environment_config.invalid", "The environment configuration is invalid.")
	case errors.Is(err, environmentconfig.ErrForbidden):
		fail(w, r, 403, "environment_config.forbidden", "The environment configuration operation is forbidden.")
	case errors.Is(err, environmentconfig.ErrNotFound):
		fail(w, r, 404, "environment_config.not_found", "The environment configuration was not found.")
	case errors.Is(err, environmentconfig.ErrRevisionConflict), errors.Is(err, environmentconfig.ErrVersionExists):
		fail(w, r, 409, "environment_config.revision_conflict", "The environment configuration changed. Refresh and retry.")
	case errors.Is(err, environmentconfig.ErrMissingKeys):
		fail(w, r, 422, "environment_config.missing_keys", "Required environment keys are missing.")
	case errors.Is(err, environmentconfig.ErrUnavailable):
		fail(w, r, http.StatusServiceUnavailable, "environment_config.unavailable", "Environment capability resolution is unavailable.")
	default:
		fail(w, r, 500, "environment_config.internal", "The environment configuration operation failed.")
	}
}
func fail(w http.ResponseWriter, r *http.Request, status int, code, info string) {
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: info})
}
