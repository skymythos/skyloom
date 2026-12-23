package integrations

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func AgentGitCredentials(registry *gitconnector.Registry) conversationworkspace.AgentGitCredentialResolver {
	return func(ctx context.Context, principal iam.Principal) ([]native.GitCredential, error) {
		if principal.SubjectID == "" {
			return nil, conversationworkspace.ErrForbidden
		}
		resolved, err := registry.ResolveUsableForAgent(ctx, principal.SubjectID)
		if err != nil {
			return nil, conversationworkspace.ErrUnavailable
		}
		credentials := make([]native.GitCredential, 0, len(resolved))
		for _, value := range resolved {
			credentials = append(credentials, native.GitCredential{
				ScopeURL:   value.ScopeURL,
				Username:   value.Username,
				Token:      value.Token,
				Identity:   value.Identity,
				Provider:   string(value.Provider),
				APIBaseURL: value.APIBaseURL,
			})
		}
		return credentials, nil
	}
}
