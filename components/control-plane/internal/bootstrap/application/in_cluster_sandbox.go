package application

// 本文件只放 newInClusterAgentSandbox：它读取集群内的 service account，只能在集群内运行。
// 由 OrbStack e2e 验证，所以改动行覆盖率不统计本文件。

import (
	"os"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/secretlease"
	agentsandbox "github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// newInClusterAgentSandbox 用控制面的 service account 创建 Agent Sandbox 适配器，只能在集群内运行。
func newInClusterAgentSandbox(opts Options, broker *secretlease.PostgresBroker) (sandboxruntime.Provider, error) {
	inCluster, configErr := agentsandbox.InClusterConfig(opts.SandboxNamespace, opts.RunnerImage, opts.SandboxRuntimeClass, opts.SandboxInstallationID)
	if configErr != nil {
		return nil, configErr
	}
	inCluster.DevelopmentTelemetryEnv = developmentTelemetryEnvironment(os.LookupEnv)
	if rawKey := os.Getenv("FUSION_SANDBOX_TOKEN_KEY"); len(rawKey) >= 32 {
		inCluster.DevelopmentDaemonTokenKey = []byte(rawKey)
	}
	inCluster.SecretLeases = broker
	inCluster.PersistentWorkspaceStorageClassName = opts.DevelopmentEnvironmentStorageClass
	inCluster.ProviderInstanceID = builtinMountedInstanceID()
	inCluster.WorkspaceSourceCSIDrivers, inCluster.WorkspaceSourceRunnerImages, configErr = workspaceSourceConfiguration(os.LookupEnv)
	if configErr != nil {
		return nil, configErr
	}
	inCluster.WorkspaceSourceLocalProvisioners, inCluster.WorkspaceSourceLocalStorageRoot, configErr = workspaceSourceLocalConfiguration(os.LookupEnv)
	if configErr != nil {
		return nil, configErr
	}
	return agentsandbox.New(inCluster)
}
