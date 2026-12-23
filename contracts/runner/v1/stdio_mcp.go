package runnerv1

import (
	"errors"
	"fmt"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// StdioMCPLock 冻结用户沙箱中执行的发布命令；EnvKeys 仅含键，个人凭据不进入锁。
type StdioMCPLock struct {
	ID         string   `json:"id"`
	ServerName string   `json:"serverName"`
	Version    string   `json:"version"`
	Digest     string   `json:"digest"`
	Command    string   `json:"command"`
	Args       []string `json:"args"`
	EnvKeys    []string `json:"envKeys,omitempty"`
	Required   bool     `json:"required"`
}

// ValidateStdioCommand 校验显式 argv；不解析 shell，也不安装或执行命令。
func ValidateStdioCommand(command string, args []string, envKeys []string) error {
	return api.ValidateLocalCommand(command, args, envKeys)
}

func validateStdioMCPLocks(servers []StdioMCPLock, ids map[string]map[string]struct{}, names map[string]string) error {
	for _, server := range servers {
		if err := validateCapabilityIdentity(server.ID, server.Version); err != nil {
			return err
		}
		if _, exists := ids[server.ID]; exists {
			return fmt.Errorf("duplicate MCP capability %q", server.ID)
		}
		if !runtimeNamePattern.MatchString(server.ServerName) || !capabilityDigestPattern.MatchString(server.Digest) {
			return errors.New("stdio MCP requires a runtime name and release digest")
		}
		if _, exists := names[server.ServerName]; exists {
			return fmt.Errorf("duplicate MCP runtime name %q", server.ServerName)
		}
		if err := ValidateStdioCommand(server.Command, server.Args, server.EnvKeys); err != nil {
			return err
		}
		ids[server.ID], names[server.ServerName] = nil, server.ID
	}
	return nil
}
