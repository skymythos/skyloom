package application

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type registeredExecutionReclaimer interface {
	InspectRegisteredTurn(context.Context, conversationworkspace.RegisteredTurn) (api.TurnExecution, error)
	CancelRegisteredTurn(context.Context, conversationworkspace.RegisteredTurn, uint64) error
	WaitRegisteredTurnStopped(context.Context, conversationworkspace.RegisteredTurn) (api.TurnStopped, error)
}

type registeredExecutionEndpoints interface {
	RegisteredExecutionEndpoint(context.Context, string, string, uint64) (string, uint64, error)
}

type roleReclamationRuntime struct{ development registeredExecutionEndpoints }

func attachExecutionReclamation(a *roleAutoRuntime, development *developmentenvironment.Service) error {
	resolver := roleReclamationRuntime{}
	if development != nil {
		resolver.development = development
	}
	port, err := conversationworkspace.NewExecutionReclaimer(a.authorizeExecutionReclamation, resolver.resolve)
	if err == nil {
		a.reclamation = port
		a.dispatchReclamation, err = conversationworkspace.NewExecutionReclaimer(a.authorizeDispatchStopReclamation, resolver.resolve)
	}
	return err
}

func (r roleReclamationRuntime) resolve(ctx context.Context, binding conversationworkspace.RegisteredTurn) (conversationworkspace.RuntimeAccess, error) {
	if r.development == nil {
		return conversationworkspace.RuntimeAccess{}, conversationworkspace.ErrUnavailable
	}
	if binding.TargetKind != string(collaborationrun.TargetDevelopmentEnvironment) || binding.TargetID == "" || binding.Generation == 0 {
		return conversationworkspace.RuntimeAccess{}, conversationworkspace.ErrForbidden
	}
	endpoint, generation, err := r.development.RegisteredExecutionEndpoint(ctx, binding.OwnerUserID, binding.TargetID, binding.Generation)
	var bearer string
	if tokens, ok := r.development.(interface {
		DaemonBearerToken(context.Context, identity.Principal, uint64) string
	}); ok {
		bearer = tokens.DaemonBearerToken(ctx, identity.Principal{SubjectID: binding.OwnerUserID}, generation)
	}
	return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: endpoint, Generation: generation, BearerToken: bearer}}, err
}
