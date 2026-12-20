package agentshttp

import (
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h Handler) concurrency(w http.ResponseWriter, r *http.Request) {
	p, err := authz.Principal(r.Context())
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	var value agentsservice.ConcurrencySettings
	if r.Method == http.MethodGet {
		query, queryErr := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId"}}})
		if queryErr != nil {
			failure(w, r, agentsservice.ErrInvalid)
			return
		}
		value, err = h.Service.GetConcurrency(r.Context(), p, query.String("workspaceId"))
	} else {
		input, ok := decodeConcurrencySettings(w, r)
		if !ok {
			return
		}
		value, err = h.Service.SaveConcurrency(r.Context(), p, input)
	}
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func decodeConcurrencySettings(w http.ResponseWriter, r *http.Request) (agentsservice.ConcurrencySettings, bool) {
	input, ok := decodeBody[struct {
		WorkspaceID     string  `json:"workspaceId"`
		WorkspaceLimit  *int    `json:"workspaceLimit"`
		AutomationLimit *int    `json:"automationLimit"`
		Revision        *uint64 `json:"revision"`
	}](w, r)
	if !ok {
		return agentsservice.ConcurrencySettings{}, false
	}
	if input.WorkspaceLimit == nil || input.Revision == nil || (input.WorkspaceID == "" && input.AutomationLimit == nil) {
		failure(w, r, agentsservice.ErrInvalid)
		return agentsservice.ConcurrencySettings{}, false
	}
	if input.AutomationLimit == nil {
		value := 0
		input.AutomationLimit = &value
	}
	return agentsservice.ConcurrencySettings{WorkspaceID: input.WorkspaceID, WorkspaceLimit: *input.WorkspaceLimit, AutomationLimit: *input.AutomationLimit, Revision: *input.Revision}, true
}
