package gitconnector

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// AgentCredential is a transient, user-owned HTTPS credential. It is never a
// platform credential, prompt input, or persisted execution snapshot.
type AgentCredential struct {
	ScopeURL   string   `json:"-"`
	Username   string   `json:"-"`
	Token      string   `json:"-"`
	Identity   string   `json:"-"`
	Provider   Provider `json:"-"`
	APIBaseURL string   `json:"-"`
}

// ResolveForAgent resolves all configured personal Git credentials for userID, failing closed if any enabled credential is unavailable.
func (r *Registry) ResolveForAgent(ctx context.Context, userID string) ([]AgentCredential, error) {
	return r.resolveForAgent(ctx, userID, false)
}

// ResolveUsableForAgent resolves currently usable personal Git credentials for userID, skipping connectors whose tokens expired or failed refresh.
func (r *Registry) ResolveUsableForAgent(ctx context.Context, userID string) ([]AgentCredential, error) {
	return r.resolveForAgent(ctx, userID, true)
}

func (r *Registry) resolveForAgent(ctx context.Context, userID string, skipUnavailable bool) ([]AgentCredential, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrForbidden
	}
	credentials, err := r.repository.ListCredentials(ctx, userID)
	if err != nil {
		return nil, ErrSecretUnavailable
	}
	result := make([]AgentCredential, 0, len(credentials))
	for _, credential := range credentials {
		entry, ok, err := r.buildAgentCredential(ctx, userID, credential)
		if err != nil && !skipUnavailable {
			return nil, err
		}
		if ok {
			result = append(result, entry)
		}
	}
	// Stable ordering avoids restarting a live CLI for an unchanged selection.
	sort.Slice(result, func(i, j int) bool { return result[i].Identity < result[j].Identity })
	return result, nil
}

func (r *Registry) buildAgentCredential(ctx context.Context, userID string, credential encryptedCredential) (AgentCredential, bool, error) {
	if !credential.Configured {
		return AgentCredential{}, false, nil
	}
	connector, ok, err := r.lookupEnabledConnector(ctx, credential.ConnectorID)
	if err != nil || !ok {
		return AgentCredential{}, false, err
	}
	if credential.UserID != userID || credential.Revision == 0 {
		return AgentCredential{}, false, ErrSecretUnavailable
	}
	secret, err := r.personalCredentialSecret(ctx, connector, credential)
	if !usableAgentSecret(secret, err) {
		return AgentCredential{}, false, ErrSecretUnavailable
	}
	return AgentCredential{
		ScopeURL:   connector.BaseURL,
		Username:   agentGitUsername(connector.Provider),
		Token:      secret,
		Identity:   fmt.Sprintf("%s:%d:%d", connector.ID, connector.Revision, credential.Revision),
		Provider:   connector.Provider,
		APIBaseURL: connector.APIBaseURL,
	}, true, nil
}

func (r *Registry) lookupEnabledConnector(ctx context.Context, connectorID string) (Connector, bool, error) {
	connector, err := r.repository.GetConnector(ctx, connectorID)
	if errors.Is(err, ErrNotFound) {
		return Connector{}, false, nil
	}
	if err != nil {
		return Connector{}, false, ErrSecretUnavailable
	}
	if !connector.Enabled {
		return Connector{}, false, nil
	}
	connector, err = canonicalConnector(connector)
	if err != nil {
		return Connector{}, false, ErrSecretUnavailable
	}
	return connector, true, nil
}

func usableAgentSecret(secret string, err error) bool {
	return err == nil && secret != "" && !strings.ContainsAny(secret, "\x00\r\n")
}

func agentGitUsername(provider Provider) string {
	if provider == ProviderGitHub {
		return "x-access-token"
	}
	return "oauth2"
}
