package v1alpha1

import (
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func validateStdioMCP(server MCPServer) error {
	if !identifierPattern.MatchString(server.Name) || server.Version == "" || server.Address != "" || len(server.Headers) > 0 || (server.Authentication.Type != "" && server.Authentication.Type != "none") {
		return errors.New("invalid stdio MCP connection")
	}
	return api.ValidateLocalCommand(server.Command, server.Args, server.EnvKeys)
}
