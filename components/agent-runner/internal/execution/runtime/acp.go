package taskruntime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/cliaccess"
	nativecore "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"

	agentdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
	acpdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver/acp"
	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/platformcli"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessiongateway"
	sandboxprovider "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1semantic "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

const (
	GatewayAPIKeyEnv        = runnerv1semantic.RunnerModelAPIKeyEnv
	KnowledgeEndpointEnv    = platformcli.EnvEndpoint
	KnowledgeProjectIDEnv   = "SKYMYTHOS_KNOWLEDGE_PROJECT_ID"
	KnowledgeSnapshotIDEnv  = platformcli.EnvKnowledgeSnapshotID
	KnowledgeAccessTokenEnv = platformcli.EnvToken
)

type KnowledgeAccess struct {
	Endpoint    string
	ProjectID   string
	SnapshotID  string
	AccessToken string
}

type ACPConfig struct {
	Commands       map[string][]string
	NativeCommands map[string]string
	TaskCLI        *cliaccess.Client

	// ValidateExecution 在每次节点启动前复验本机授权与可执行文件。
	ValidateExecution func(context.Context) error

	AgentBridge    string
	Toolchain      runnerv1semantic.ToolchainLock
	Knowledge      *KnowledgeAccess
	SessionGateway *sessiongateway.Manager
	CaptureContent bool
}

type ACPRuntime struct {
	driver *acpdriver.Driver
}

func StartACP(ctx context.Context, sandbox sandboxprovider.Sandbox, resolved model.Resolved, config ACPConfig, emit func(dagrun.Event)) (*ACPRuntime, error) {
	runtimeDir := sandbox.RuntimeDir
	if runtimeDir == "" {
		runtimeDir = sandbox.RootDir
	}
	localCLI := resolved.Source == executionmanifest.ModelSourceLocalCLI
	if localCLI && (resolved.LocalCLI == nil || resolved.Secret != "" || resolved.BaseURL != "") {
		return nil, fmt.Errorf("invalid local CLI runtime identity")
	}
	stageModels, err := workNodeModels(sandbox.TaskDir, resolved)
	if err != nil {
		return nil, fmt.Errorf("read frozen WorkNode models: %w", err)
	}
	agentHome := filepath.Join(runtimeDir, "agent-home")
	// 本机 CLI 使用用户原有 HOME 与登录存储；平台配置只写入平台执行的隔离目录。
	workNodeHomes := make(map[string]string)
	var environment []string
	if !localCLI {
		if err := PrepareNativeAgentHome(agentHome, resolved); err != nil {
			return nil, fmt.Errorf("prepare ACP native Agent home: %w", err)
		}
		workNodeRoot := filepath.Join(runtimeDir, "worknodes")
		for id, stageModel := range stageModels {
			stageHome := filepath.Join(workNodeRoot, id, "agent-home")
			if err := PrepareNativeAgentHome(stageHome, stageModel); err != nil {
				return nil, fmt.Errorf("prepare WorkNode %q native Agent home: %w", id, err)
			}
			workNodeHomes[id] = stageHome
		}
		entries, readErr := os.ReadDir(workNodeRoot)
		if readErr != nil && !os.IsNotExist(readErr) {
			return nil, fmt.Errorf("read WorkNode runtime homes: %w", readErr)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			if _, prepared := workNodeHomes[entry.Name()]; prepared {
				continue
			}
			stageHome := filepath.Join(workNodeRoot, entry.Name(), "agent-home")
			if _, err := os.Stat(stageHome); err == nil {
				if err := PrepareNativeAgentHome(stageHome, resolved); err != nil {
					return nil, fmt.Errorf("prepare WorkNode %q native Agent home: %w", entry.Name(), err)
				}
				workNodeHomes[entry.Name()] = stageHome
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}
		environment = append(agentruntime.HomeEnvironment(agentHome), []string{
			"XDG_CACHE_HOME=" + filepath.Join(agentHome, ".cache"),
			"NPM_CONFIG_CACHE=" + filepath.Join(agentHome, ".cache", "npm"),
			"PIP_CACHE_DIR=" + filepath.Join(agentHome, ".cache", "pip"),
			"GRADLE_USER_HOME=" + filepath.Join(agentHome, ".gradle"),
			"CARGO_HOME=" + filepath.Join(agentHome, ".cargo"),
		}...)
		environment = append(environment, directEgressEnvironment()...)
	}
	artifactConfiguration, _ := artifactruntime.PayloadFromContext(ctx)
	if config.Toolchain.SchemaVersion != "" {
		for name, value := range config.Toolchain.ActivationEnvironment() {
			environment = append(environment, name+"="+value)
		}
		for _, item := range []struct {
			name string
			kind runnerv1semantic.ToolchainKind
		}{{"GOPROXY", runnerv1semantic.ToolchainGo}, {"PIP_INDEX_URL", runnerv1semantic.ToolchainPython}, {"NPM_CONFIG_REGISTRY", runnerv1semantic.ToolchainNodeJS}, {"CARGO_REGISTRIES_CRATES_IO_INDEX", runnerv1semantic.ToolchainRust}} {
			if endpoint := config.Toolchain.SourceProfile.Endpoints[item.kind]; endpoint != "" {
				environment = append(environment, item.name+"="+endpoint)
			}
		}
	}
	var cliSecrets []string
	if config.Knowledge != nil {
		environment = append(environment, KnowledgeEndpointEnv+"="+config.Knowledge.Endpoint, KnowledgeAccessTokenEnv+"="+config.Knowledge.AccessToken)
		if config.Knowledge.ProjectID != "" {
			environment = append(environment, KnowledgeProjectIDEnv+"="+config.Knowledge.ProjectID)
		}
		if config.Knowledge.SnapshotID != "" {
			environment = append(environment, KnowledgeSnapshotIDEnv+"="+config.Knowledge.SnapshotID)
		}
		if config.Knowledge.AccessToken != "" {
			cliSecrets = append(cliSecrets, config.Knowledge.AccessToken)
		}
	}
	if err := nativecore.ValidateInstallation(config.Commands, config.NativeCommands, config.AgentBridge); err != nil {
		return nil, err
	}
	driver, err := acpdriver.New(acpdriver.Config{TaskCLI: config.TaskCLI, ValidateExecution: config.ValidateExecution, Adapters: nativecore.Adapters(config.Commands), Model: resolved, Environment: environment, Secrets: cliSecrets, ArtifactConfiguration: artifactConfiguration, WorkNodeHomes: workNodeHomes, WorkNodeModels: stageModels, Emit: emit, CaptureContent: config.CaptureContent, PlatformSystem: stageCompletionInstructions, SessionGateway: config.SessionGateway, AgentBridge: config.AgentBridge, NativeCommands: config.NativeCommands})
	if err != nil {
		return nil, err
	}
	return &ACPRuntime{driver: driver}, nil
}

func directEgressEnvironment() []string {
	return []string{
		"HTTP_PROXY=", "http_proxy=",
		"HTTPS_PROXY=", "https_proxy=",
		"ALL_PROXY=", "all_proxy=",
		"NO_PROXY=", "no_proxy=",
	}
}

func (r *ACPRuntime) Driver() agentdriver.Driver { return r.driver }
func (r *ACPRuntime) Close() error               { return nil }
