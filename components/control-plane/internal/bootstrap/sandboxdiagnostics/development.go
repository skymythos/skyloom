package sandboxdiagnostics

import (
	"context"
	"encoding/json"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

func (s *Service) resolveDevelopment(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
	if s.Chat == nil || s.Development == nil {
		return target, diagnostics.Endpoint{}, nil, workspaceagent.ErrCapabilityUnavailable
	}
	generation, err := s.authorizeDevelopmentTarget(ctx, p, target)
	if err != nil {
		return target, diagnostics.Endpoint{}, nil, err
	}
	evidence, err := s.Chat.SavedCloneDiagnosticEvidence(ctx, p, target)
	if err != nil {
		return target, diagnostics.Endpoint{}, nil, err
	}
	environment, envErr := s.Development.Get(ctx, p)
	if envErr != nil || !environment.Ready {
		return unavailableDevelopmentDiagnostic(target, evidence)
	}
	if !developmentGenerationMatches(target.Generation, generation, environment.Generation) {
		return target, diagnostics.Endpoint{}, evidence, nil
	}
	endpoint, liveGeneration, err := s.Development.ConversationWorkspaceEndpointForTarget(ctx, p, environment.ID, environment.Generation)
	if err != nil {
		return unavailableDevelopmentDiagnostic(target, evidence)
	}
	if liveGeneration != environment.Generation {
		return target, diagnostics.Endpoint{}, nil, workspaceagent.ErrConflict
	}
	target.Generation = liveGeneration
	var bearer string
	if tokens, ok := s.Development.(interface {
		DaemonBearerToken(context.Context, iam.Principal, uint64) string
	}); ok {
		bearer = tokens.DaemonBearerToken(ctx, p, liveGeneration)
	}
	return target, diagnostics.Endpoint{ManagementURL: endpoint, Identity: sandboxidentity.Identity{Kind: "development", ID: environment.ID, Generation: liveGeneration}, BearerToken: bearer}, evidence, nil
}

func developmentGenerationMatches(requested, conversation, current uint64) bool {
	return (requested == 0 || requested == current) && (conversation == 0 || conversation == current)
}

func unavailableDevelopmentDiagnostic(target sandboxdiagnostic.Target, evidence []sandboxdiagnostic.Evidence) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
	return target, diagnostics.Endpoint{}, evidence, nil
}

func (s *Service) authorizeDevelopmentTarget(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) (uint64, error) {
	if target.Kind == "project" {
		return 0, s.authorizeDiagnosticProject(ctx, p, target)
	}
	detail, err := s.Chat.GetConversation(ctx, p, target.WorkspaceID, target.ID)
	if err != nil {
		return 0, err
	}
	conversation := detail.Conversation
	if conversation.Type != workspaceagent.ConversationTypeAgentSession || conversation.MachineID != "" || conversation.UserID != p.SubjectID || conversation.WorkspaceID != target.WorkspaceID {
		return 0, workspaceagent.ErrForbidden
	}
	return conversation.EnvironmentGeneration, nil
}

func (s *Service) authorizeDiagnosticProject(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) error {
	raw, err := s.Chat.ProjectOperation(ctx, p, api.Request{Operation: "project.get", WorkspaceID: target.WorkspaceID, ProjectID: target.ID})
	if err != nil {
		return err
	}
	var project api.Project
	if json.Unmarshal(raw, &project) != nil || project.ID != target.ID || project.UserID != p.SubjectID || project.WorkspaceID != target.WorkspaceID {
		return workspaceagent.ErrForbidden
	}
	return nil
}
