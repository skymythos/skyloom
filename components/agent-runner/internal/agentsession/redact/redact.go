package redact

import (
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// RequestSecrets extracts sensitive credential values from a RunRequest for log and event redaction.
func RequestSecrets(in agentbotv1.RunRequest) []string {
	values := appendAPIKeySecrets(nil, in.Model.APIKey)
	if in.SmartApprovalModel != nil {
		values = appendAPIKeySecrets(values, in.SmartApprovalModel.APIKey)
	}
	values = appendMCPServerSecrets(values, in.MCPServers, in.SessionTools)
	for _, credential := range in.GitCredentials {
		values = append(values, credential.RedactionValues()...)
	}
	for _, connection := range in.LarkCLI {
		values = append(values, connection.Token, "Bearer "+connection.Token, connection.URL)
	}
	return filterShortSecrets(values)
}

func appendAPIKeySecrets(values []string, apiKey string) []string {
	values = append(values, apiKey)
	if apiKey != "" {
		values = append(values, "Bearer "+apiKey)
	}
	return values
}

func appendMCPServerSecrets(values []string, mcpServers []agentbotv1.MCPServer, sessionTools *agentbotv1.SessionTools) []string {
	servers := mcpServers
	if sessionTools != nil {
		servers = append(append([]agentbotv1.MCPServer{}, servers...), sessionTools.Authorization)
	}
	for _, server := range servers {
		for _, value := range server.Env {
			values = append(values, value)
		}
		for _, header := range server.Headers {
			values = append(values, header.Value)
			if strings.HasPrefix(strings.ToLower(header.Value), "bearer ") {
				values = append(values, strings.TrimSpace(header.Value[7:]))
			}
		}
	}
	return values
}

func filterShortSecrets(values []string) []string {
	result := values[:0]
	for _, value := range values {
		if len(value) >= 4 {
			result = append(result, value)
		}
	}
	return result
}
