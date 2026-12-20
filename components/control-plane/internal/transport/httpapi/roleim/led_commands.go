package roleimhttp

import (
	"context"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type ParticipationCommand struct {
	RootID         string `json:"rootId"`
	AgentID        string `json:"agentId"`
	Provider       string `json:"provider"`
	ExternalChatID string `json:"externalChatId"`
	OperationID    string `json:"operationId"`
}

type ParticipationResult struct {
	State       string `json:"state"`
	SendAllowed bool   `json:"sendAllowed"`
}

type LedCommands interface {
	BindChannel(context.Context, identity.Principal, ParticipationCommand) (ParticipationResult, error)
	ReadRoleProfile(context.Context, identity.Principal, RoleProfileQuery) (RoleProfileResult, error)
	ConfigureRoleProfile(context.Context, identity.Principal, RoleProfileCommand) (RoleProfileResult, error)
}

func NewLedCommands(commands LedCommands) http.Handler { return ledCommands{commands: commands} }

type ledCommands struct{ commands LedCommands }

func (h ledCommands) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path == "/api/v1/role-im/profiles" && r.Method == http.MethodGet {
		p, err := authz.Principal(r.Context())
		if err != nil {
			ingressFail(w, r, http.StatusUnauthorized, "auth.unauthenticated")
			return
		}
		query, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "agentId", Required: true}, {Name: "projectId"}, {Name: "employeeId"}}})
		if err != nil {
			runError(w, r, collaborationrun.ErrInvalid)
			return
		}
		result, err := h.commands.ReadRoleProfile(r.Context(), p, RoleProfileQuery{EmployeeID: query.String("employeeId"), WorkspaceID: query.String("workspaceId"), AgentID: query.String("agentId"), ProjectID: query.String("projectId")})
		if err != nil {
			runError(w, r, err)
			return
		}
		response.OK(w, r, result)
		return
	}
	if r.Method != http.MethodPost {
		ingressFail(w, r, http.StatusMethodNotAllowed, "http.method_not_allowed")
		return
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		ingressFail(w, r, http.StatusUnauthorized, "auth.unauthenticated")
		return
	}
	switch r.URL.Path {
	case "/api/v1/role-im/participations":
		var command ParticipationCommand
		if decode.JSONBody(r, &command, maxBodyBytes) != nil {
			runError(w, r, collaborationrun.ErrInvalid)
			return
		}
		result, bindErr := h.commands.BindChannel(r.Context(), principal, command)
		if bindErr != nil {
			runError(w, r, bindErr)
			return
		}
		response.OK(w, r, result)
	case "/api/v1/role-im/profiles":
		var command RoleProfileCommand
		if decode.JSONBody(r, &command, maxBodyBytes) != nil {
			runError(w, r, collaborationrun.ErrInvalid)
			return
		}
		result, profileErr := h.commands.ConfigureRoleProfile(r.Context(), principal, command)
		if profileErr != nil {
			runError(w, r, profileErr)
			return
		}
		response.OK(w, r, result)
	default:
		ingressFail(w, r, http.StatusNotFound, "http.not_found")
	}
}
