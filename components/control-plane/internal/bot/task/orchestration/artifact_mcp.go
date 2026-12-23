package remotetask

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration/mcpcrop"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type artifactMCPServer struct {
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

type artifactMCPConfiguration struct {
	MCPServers map[string]artifactMCPServer `json:"mcpServers"`
}

func freezeTaskArtifactSelection(request *CreateRequest, lock sandbox.CapabilityLock) error {
	if err := mcpcrop.ValidateFlowMCPToolEnforcement(request.ArtifactConfiguration, request.FrozenFlow, lock); err != nil {
		return err
	}
	if request.ArtifactConfiguration == nil {
		return nil
	}
	if err := validateArtifactConfigurationSelection(*request.ArtifactConfiguration, lock); err != nil {
		return fmt.Errorf("validate task artifact configuration: %w", err)
	}
	request.ArtifactConfiguration = mcpcrop.ApplyFlowMCPToolScopes(request.ArtifactConfiguration, request.FrozenFlow, lock)
	return nil
}

func validateArtifactConfigurationSelection(selection artifactruntime.Selection, lock sandbox.CapabilityLock) error {
	return mcpcrop.ValidateArtifactConfigurationSelection(selection, lock)
}

// applyArtifactMCPConfiguration maps template secrets into the already existing
// per-MCP sidecar lease. Only environment variable names are persisted in locks.
func applyArtifactMCPConfiguration(payload artifactruntime.Payload, capabilities *CapabilityResolution) error {
	if capabilities == nil {
		return errors.New("artifact MCP configuration requires capability resolution")
	}
	if capabilities.MCPSecrets == nil {
		capabilities.MCPSecrets = make(map[string]sandbox.SecretMaterial)
	}
	validationPayload, err := artifactConfigurationForValidation(payload, capabilities.Lock)
	if err != nil {
		return err
	}
	if err := agentcli.ValidateArtifactConfiguration(validationPayload); err != nil {
		return err
	}
	for _, configuration := range payload.Configurations {
		if configuration.Binding.Kind != "mcp" {
			continue
		}
		var content artifactMCPConfiguration
		if err := decodeArtifactMCPConfiguration(configuration.Content, &content); err != nil {
			return fmt.Errorf("MCP %s@%s configuration must contain exactly one mcpServers entry", configuration.Binding.ID, configuration.Binding.Version)
		}
		if matched, err := validateArtifactStdio(configuration, content, capabilities.Lock); matched || err != nil {
			if err != nil {
				return err
			}
			continue
		}
		localIndex, remoteIndex, serverName := lockedMCP(capabilities.Lock, configuration.Binding.ID, configuration.Binding.Version)
		if serverName == "" {
			return fmt.Errorf("configured MCP %s@%s is not locked", configuration.Binding.ID, configuration.Binding.Version)
		}
		server, ok := content.MCPServers[serverName]
		if !ok {
			return fmt.Errorf("MCP %s@%s configuration name must be %q", configuration.Binding.ID, configuration.Binding.Version, serverName)
		}
		material := capabilities.MCPSecrets[configuration.Binding.ID]
		if material == nil {
			material = sandbox.SecretMaterial{}
			capabilities.MCPSecrets[configuration.Binding.ID] = material
		}
		if localIndex >= 0 {
			if server.URL != "" || server.Command != "" || len(server.Args) != 0 || len(server.Headers) != 0 {
				return fmt.Errorf("local MCP %q Workflow configuration may only provide env", serverName)
			}
			for name, value := range server.Env {
				if strings.TrimSpace(name) == "" {
					return fmt.Errorf("local MCP %q contains an empty environment name", serverName)
				}
				if err := mergeTaskConnectorSecret(capabilities, configuration.Binding.ID, name, []byte(value)); err != nil {
					return err
				}
			}
			continue
		}
		remote := &capabilities.Lock.RemoteMCP[remoteIndex]
		if server.Command != "" || len(server.Args) != 0 || len(server.Env) != 0 {
			return fmt.Errorf("remote MCP %q configuration may only provide url and headers", serverName)
		}
		if configuration.MCPGateway {
			if err := applyGatewayMCPServer(server, remote); err != nil {
				return err
			}
			material = sandbox.SecretMaterial{}
			capabilities.MCPSecrets[configuration.Binding.ID] = material
		}
		if server.URL != "" && server.URL != remote.URL {
			return fmt.Errorf("remote MCP %q configuration cannot override frozen URL", serverName)
		}
		if remote.CredentialHeaders == nil {
			remote.CredentialHeaders = map[string]string{}
		}
		for header, value := range server.Headers {
			if strings.TrimSpace(header) == "" {
				return fmt.Errorf("remote MCP %q contains an empty header name", serverName)
			}
			environment := artifactMCPSecretEnvironment(configuration.Binding.ID, header)
			remote.CredentialHeaders[header] = environment
			material[environment] = []byte(value)
		}
	}
	return nil
}

func artifactConfigurationForValidation(payload artifactruntime.Payload, lock sandbox.CapabilityLock) (artifactruntime.Payload, error) {
	cloned := payload
	cloned.Configurations = append([]artifactruntime.Configuration(nil), payload.Configurations...)
	for index := range cloned.Configurations {
		configuration := &cloned.Configurations[index]
		if configuration.Binding.Kind != "mcp" {
			continue
		}
		localIndex, _, _ := lockedMCP(lock, configuration.Binding.ID, configuration.Binding.Version)
		if localIndex < 0 {
			continue
		}
		var content artifactMCPConfiguration
		decoder := json.NewDecoder(bytes.NewReader(configuration.Content))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&content); err != nil {
			return artifactruntime.Payload{}, err
		}
		for name, server := range content.MCPServers {
			if server.Command == "" && server.URL == "" {
				server.Command = "workflow-sidecar-placeholder"
				content.MCPServers[name] = server
			}
		}
		encoded, err := json.Marshal(content)
		if err != nil {
			return artifactruntime.Payload{}, err
		}
		configuration.Content = encoded
	}
	return cloned, nil
}

func lockedMCP(lock sandbox.CapabilityLock, id, version string) (int, int, string) {
	for _, server := range lock.StdioMCP {
		if server.ID == id && (server.Version == version || version == "current") {
			return -1, -1, server.ServerName
		}
	}
	for index := range lock.LocalMCP {
		if lock.LocalMCP[index].ID == id && (lock.LocalMCP[index].Version == version || version == "current") {
			return index, -1, lock.LocalMCP[index].ServerName
		}
	}
	for index := range lock.RemoteMCP {
		if lock.RemoteMCP[index].ID == id && (lock.RemoteMCP[index].Version == version || version == "current") {
			return -1, index, lock.RemoteMCP[index].ServerName
		}
	}
	return -1, -1, ""
}

func artifactMCPSecretEnvironment(id, field string) string {
	digest := sha256.Sum256([]byte(id + "\x00" + field))
	return "FUSION_ARTIFACT_MCP_" + strings.ToUpper(hex.EncodeToString(digest[:8]))
}

// 只有环境服务经内部管理合同生成、且指向配置 Gateway 的结果可替换源 URL。
func applyGatewayMCPServer(server artifactMCPServer, remote *sandbox.RemoteMCPLock) error {
	client, err := mcpgateway.New(os.Getenv("FUSION_MCP_GATEWAY_URL"), os.Getenv("FUSION_MCP_GATEWAY_TOKEN"))
	if err != nil || !client.TrustedEndpoint(server.URL) {
		return errors.New("untrusted MCP Gateway configuration")
	}
	if len(server.Headers) == 0 {
		return errors.New("invalid MCP Gateway configuration")
	}
	if remote.MCPGateway && remote.URL != "" && remote.URL != server.URL {
		return errors.New("MCP Gateway configuration cannot change the frozen connection")
	}
	remote.URL = server.URL
	remote.Transport = "streamable-http"
	remote.EndpointPath = "/mcp"
	remote.MCPGateway = true
	remote.HealthPath = "/healthz"
	remote.CredentialHeaders = nil
	remote.EgressProxyURL = ""
	remote.EgressProxyTaskID = ""
	remote.EgressProxyTokenEnv = ""
	return nil
}
