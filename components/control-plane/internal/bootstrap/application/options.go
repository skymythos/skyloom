package application

import (
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

const DefaultWebhookAddress = "127.0.0.1:8081"

// WebhookListenAddress 返回实际用于监听和服务信息的地址。
func (opts Options) WebhookListenAddress() string {
	if address := strings.TrimSpace(opts.WebhookAddress); address != "" {
		return address
	}
	return DefaultWebhookAddress
}

// Options 是 Control Plane 启动参数的类型化输入。
type Options struct {
	Address                            string
	WebhookAddress                     string
	RuntimeDir                         string
	RequirementSnapshotRoot            string
	WorkMode                           string
	WebDir                             string
	DriverMode                         string
	RunnerImage                        string
	DevelopmentEnvironmentImage        string
	DevelopmentEnvironmentStorageClass string
	DevelopmentEnvironmentIdleDefault  int
	DevelopmentEnvironmentIdleMinimum  int
	DevelopmentEnvironmentIdleMaximum  int
	UpgradeDevelopmentEnvironmentUser  string
	UpgradeDevelopmentEnvironmentStage string
	CapabilityMaterializerImage        string
	TaskSandboxProvider                string
	DevelopmentSandboxProvider         string
	SandboxRuntimeClass                string
	SandboxNamespace                   string
	SandboxInstallationID              string
	SandboxInternalBaseURL             string
	SandboxTaskProxyAddress            string
	GitProxyAddress                    string
	GitCloneDNSOverHTTPS               string
	AgentBotEndpoint                   string
	AgentBotCAFile                     string
	PlannerCandidateTools              bool
	AllowInsecureAgentBot              bool
	SandboxGatewayURL                  string
	SandboxRunnerRelay                 string
	SandboxGatewayProxyUpstream        string
	MCPPolicy                          mcpendpoint.Policy
}
