package environmentconfighttp

import (
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"net/http"
)

func (h *Handler) dispatchVariables(w http.ResponseWriter, r *http.Request, p iam.Principal, op string) bool {
	if !isVariableOperation(op) {
		return false
	}
	service, ok := h.service.(VariableService)
	if !ok {
		fail(w, r, 503, "environment_config.unavailable", "Environment variable service is unavailable.")
		return true
	}
	switch op {
	case "personal-environment":
		v, e := service.PersonalEnvironment(r.Context(), p)
		h.write(w, r, v, e)
	case "variables":
		v, e := service.ListVariables(r.Context(), p, r.URL.Query().Get("environmentId"))
		h.write(w, r, v, e)
	case "variables/save":
		var x environmentconfig.SaveVariableRequest
		if body(w, r, &x) {
			v, e := service.SaveVariable(r.Context(), p, x)
			h.write(w, r, v, e)
		}
	case "variables/delete":
		var x environmentconfig.DeleteVariableRequest
		if body(w, r, &x) {
			e := service.DeleteVariable(r.Context(), p, x)
			h.write(w, r, map[string]string{"key": x.Key}, e)
		}
	}
	return true
}

func isVariableOperation(op string) bool {
	switch op {
	case "personal-environment", "variables", "variables/save", "variables/delete":
		return true
	default:
		return false
	}
}
