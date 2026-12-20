package assetlibrary

import (
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func applyOAuthSecretActions(raw, previous json.RawMessage) (json.RawMessage, error) {
	var current, old mcpContent
	if json.Unmarshal(raw, &current) != nil {
		return nil, ErrInvalid
	}
	if len(previous) > 0 && json.Unmarshal(previous, &old) != nil {
		return nil, ErrInvalid
	}
	var document map[string]json.RawMessage
	if json.Unmarshal(raw, &document) != nil {
		return nil, ErrInvalid
	}
	var servers map[string]map[string]json.RawMessage
	if json.Unmarshal(document["mcpServers"], &servers) != nil {
		return nil, ErrInvalid
	}
	for name, server := range servers {
		if err := applyServerOAuthAction(server, current.MCPServers[name].Auth.OAuth, old.MCPServers[name].Auth.OAuth); err != nil {
			return nil, err
		}
	}
	document["mcpServers"], _ = json.Marshal(servers)
	return json.Marshal(document)
}
func applyServerOAuthAction(server map[string]json.RawMessage, current, old *api.OAuthConfig) error {
	if current == nil {
		return nil
	}
	secret, err := resolveOAuthAction(current, old)
	if err != nil {
		return err
	}
	var auth, oauth map[string]json.RawMessage
	if json.Unmarshal(server["auth"], &auth) != nil || json.Unmarshal(auth["oauth"], &oauth) != nil {
		return ErrInvalid
	}
	delete(oauth, "clientSecretAction")
	delete(oauth, "clientSecretConfigured")
	if secret == "" {
		delete(oauth, "clientSecret")
	} else {
		oauth["clientSecret"], _ = json.Marshal(secret)
	}
	auth["oauth"], _ = json.Marshal(oauth)
	server["auth"], _ = json.Marshal(auth)
	return nil
}
func requestedOAuthAction(value *api.OAuthConfig) string {
	if value.ClientSecretAction == "" && value.ClientSecretConfigured && value.ClientSecret == "" {
		return "keep"
	}
	return value.ClientSecretAction
}
func resolveOAuthAction(current, old *api.OAuthConfig) (string, error) {
	switch requestedOAuthAction(current) {
	case "keep":
		return retainedOAuthSecret(current, old)
	case "replace":
		if current.ClientSecret == "" || api.IsLegacyOAuthReference(current.ClientSecret) {
			return "", ErrInvalid
		}
		return current.ClientSecret, nil
	case "clear":
		if current.ClientSecret != "" {
			return "", ErrInvalid
		}
		return "", nil
	case "":
		return current.ClientSecret, nil // legacy raw references retain their original contract.
	default:
		return "", ErrInvalid
	}
}
func retainedOAuthSecret(current, old *api.OAuthConfig) (string, error) {
	if old == nil || old.ClientSecret == "" || old.ClientID != current.ClientID || current.ClientSecret != "" {
		return "", ErrInvalid
	}
	return old.ClientSecret, nil
}
