package command

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/application"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/spf13/cobra"
)

// Entrypoints 是命令调用的应用入口。
type Entrypoints struct {
	// Serve 启动 Control Plane 服务。
	Serve func(application.Options) error
	// UpgradeDevelopmentEnvironment 执行一次个人开发环境的托管运行时升级阶段。
	UpgradeDevelopmentEnvironment func(application.Options) error
}

// Execute 兼容已部署启动器的单横杠长参数，并由 Cobra 完成参数解析。
func Execute(args []string, entry Entrypoints, stdout, stderr io.Writer) error {
	cmd := NewRootCommand(entry)
	cmd.SetArgs(normalizeLegacyFlags(cmd, args))
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	return cmd.Execute()
}

func normalizeLegacyFlags(cmd *cobra.Command, args []string) []string {
	normalized := make([]string, len(args))
	expectValue := false
	optionsEnded := false
	for i, arg := range args {
		normalized[i] = arg
		if expectValue {
			expectValue = false
			continue
		}
		if arg == "--" {
			optionsEnded = true
			continue
		}
		if optionsEnded || !strings.HasPrefix(arg, "-") {
			continue
		}
		if arg == "-help" {
			normalized[i] = "--help"
			continue
		}
		name, _, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		noOptDefVal, found := lookupFlag(cmd, name)
		if !found {
			continue
		}
		if !strings.HasPrefix(arg, "--") {
			normalized[i] = "-" + arg
		}
		expectValue = !hasValue && noOptDefVal == ""
	}
	return normalized
}

// lookupFlag 在根命令的本地参数和持久参数中查找参数，返回它不带值时的默认值。
func lookupFlag(cmd *cobra.Command, name string) (string, bool) {
	flag := cmd.Flags().Lookup(name)
	if flag == nil {
		flag = cmd.PersistentFlags().Lookup(name)
	}
	if flag == nil {
		return "", false
	}
	return flag.NoOptDefVal, true
}

// NewRootCommand 创建独立参数状态；帮助和解析错误不会进入启动流程。
// 服务参数是持久参数，子命令 devenv upgrade 也使用它们装配运行时。
func NewRootCommand(entry Entrypoints) *cobra.Command {
	var opts application.Options
	cmd := &cobra.Command{
		Use:           "fusion-control-plane",
		Short:         "Run Fusion Control Plane",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := prepare(&opts); err != nil {
				return err
			}
			// 已弃用的一次性升级参数：转到与 devenv upgrade 相同的入口。
			if strings.TrimSpace(opts.UpgradeDevelopmentEnvironmentUser) != "" {
				return entry.UpgradeDevelopmentEnvironment(opts)
			}
			return entry.Serve(opts)
		},
	}
	bindOptionFlags(cmd, &opts)
	bindDeprecatedUpgradeFlags(cmd, &opts)
	cmd.AddCommand(newDevenvCommand(entry, &opts))
	return cmd
}

// bindDeprecatedUpgradeFlags 注册旧的一次性升级参数。它们已弃用，帮助中隐藏，使用时提示改用 devenv upgrade。
func bindDeprecatedUpgradeFlags(cmd *cobra.Command, opts *application.Options) {
	flags := cmd.Flags()
	flags.StringVar(&opts.UpgradeDevelopmentEnvironmentUser, "upgrade-development-environment-user", "", "one-shot managed runtime upgrade for this personal environment owner")
	flags.StringVar(&opts.UpgradeDevelopmentEnvironmentStage, "upgrade-development-environment-stage", "plan", "one-shot upgrade stage: plan, stop, apply, or start")
	_ = flags.MarkDeprecated("upgrade-development-environment-user", "use \"devenv upgrade --user\" instead")
	_ = flags.MarkDeprecated("upgrade-development-environment-stage", "use \"devenv upgrade --stage\" instead")
}

// newDevenvCommand 创建 devenv 命令组和它的 upgrade 子命令。
func newDevenvCommand(entry Entrypoints, opts *application.Options) *cobra.Command {
	devenv := &cobra.Command{
		Use:   "devenv",
		Short: "Manage personal Development Environments",
		Args:  cobra.NoArgs,
	}
	upgrade := &cobra.Command{
		Use:   "upgrade",
		Short: "Run one managed runtime upgrade stage for a personal Development Environment",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if strings.TrimSpace(opts.UpgradeDevelopmentEnvironmentUser) == "" {
				return errors.New("devenv upgrade requires --user")
			}
			if err := prepare(opts); err != nil {
				return err
			}
			return entry.UpgradeDevelopmentEnvironment(*opts)
		},
	}
	upgrade.Flags().StringVar(&opts.UpgradeDevelopmentEnvironmentUser, "user", "", "personal Development Environment owner")
	upgrade.Flags().StringVar(&opts.UpgradeDevelopmentEnvironmentStage, "stage", "plan", "upgrade stage: plan, stop, apply, or start")
	devenv.AddCommand(upgrade)
	return devenv
}

// bindOptionFlags 把服务参数注册为 cmd 的持久参数。
func bindOptionFlags(cmd *cobra.Command, opts *application.Options) {
	flags := cmd.PersistentFlags()
	flags.StringVar(&opts.Address, "address", "127.0.0.1:8080", "HTTP listen address")
	flags.StringVar(&opts.WebhookAddress, "webhook-address", envOrDefault("FUSION_WEBHOOK_ADDRESS", application.DefaultWebhookAddress), "provider webhook listen address")
	flags.StringVar(&opts.RuntimeDir, "runtime-dir", "", "local demo runtime directory; defaults to an OS temporary directory")
	flags.StringVar(&opts.RequirementSnapshotRoot, "requirement-snapshot-root", strings.TrimSpace(os.Getenv("FUSION_REQUIREMENT_SNAPSHOT_ROOT")), "absolute local/dev shared filesystem root for frozen backend-tdd 2.x requirements")
	flags.StringVar(&opts.WorkMode, "work-mode", envOrDefault("FUSION_WORK_MODE", "all"), "product entry points: all, workflow or cowork; independent execution protocols")
	flags.StringVar(&opts.WebDir, "web-dir", "web/dist", "built Web Console directory")
	flags.StringVar(&opts.DriverMode, "coding-driver", "kubernetes", "execution mode; only kubernetes Runner V1 is supported")
	flags.StringVar(&opts.RunnerImage, "runner-image", "fusion-runtime:local", "Sandbox runner-controller image used by the Kubernetes adapter")
	flags.StringVar(&opts.DevelopmentEnvironmentImage, "development-environment-image", "fusion-runtime:local", "image used by Development Environment Sandboxes; may equal runner-image")
	flags.StringVar(&opts.DevelopmentEnvironmentStorageClass, "development-environment-storage-class", envOrDefault("FUSION_DEVELOPMENT_ENVIRONMENT_STORAGE_CLASS", "local-path"), "StorageClass for the 50Gi personal Development Environment PVC")
	flags.IntVar(&opts.DevelopmentEnvironmentIdleDefault, "development-environment-idle-default-minutes", 60, "default personal Development Environment idle timeout in minutes")
	flags.IntVar(&opts.DevelopmentEnvironmentIdleMinimum, "development-environment-idle-minimum-minutes", 15, "minimum user-selectable idle timeout in minutes")
	flags.IntVar(&opts.DevelopmentEnvironmentIdleMaximum, "development-environment-idle-maximum-minutes", 1440, "maximum user-selectable idle timeout in minutes")
	flags.StringVar(&opts.CapabilityMaterializerImage, "capability-materializer-image", "", "digest-pinned Sandbox capability materializer image")
	flags.StringVar(&opts.TaskSandboxProvider, "task-sandbox-provider", "e2b", "Task Sandbox provider; only e2b is supported (agent-sandbox/kubernetes/external are retired)")
	flags.StringVar(&opts.DevelopmentSandboxProvider, "development-sandbox-provider", "agent-sandbox", "Development Environment Sandbox provider; only agent-sandbox is currently supported")
	flags.StringVar(&opts.SandboxRuntimeClass, "sandbox-runtime-class", "gvisor", "RuntimeClass used by the Agent Sandbox provider; use default to omit runtimeClassName")
	flags.StringVar(&opts.SandboxNamespace, "sandbox-namespace", "fusion", "Kubernetes namespace used for task Sandboxes")
	flags.StringVar(&opts.SandboxInstallationID, "sandbox-installation-id", "fusion-local", "DNS-label installation ID fencing Kubernetes Sandbox resources")
	flags.StringVar(&opts.SandboxInternalBaseURL, "sandbox-internal-base-url", "", "control-plane base URL reachable from Sandboxes; defaults to the in-cluster Service")
	flags.StringVar(&opts.SandboxTaskProxyAddress, "sandbox-task-proxy-address", "", "task-authenticated CONNECT proxy host:port reachable from Sandboxes; defaults to the in-cluster Service")
	flags.StringVar(&opts.GitProxyAddress, "git-proxy-address", ":8082", "internal task repository CONNECT proxy listen address")
	flags.StringVar(&opts.GitCloneDNSOverHTTPS, "git-clone-dns-over-https", "", "optional credential-free HTTPS DNS resolver used only for conversation repository clones")
	flags.StringVar(&opts.AgentBotEndpoint, "agent-bot-endpoint", strings.TrimSpace(os.Getenv("FUSION_AGENT_BOT_ENDPOINT")), "optional remote Agent Bot Server origin; empty uses embedded Eino runtime")
	flags.StringVar(&opts.AgentBotCAFile, "agent-bot-ca-file", strings.TrimSpace(os.Getenv("FUSION_AGENT_BOT_CA_FILE")), "optional CA bundle for a remote Agent Bot Server")
	flags.BoolVar(&opts.PlannerCandidateTools, "planner-candidate-tools", false, "enable experimental persistent Planner candidate construction; semantic verification remains not evaluated")
	flags.BoolVar(&opts.AllowInsecureAgentBot, "allow-insecure-agent-bot", false, "allow plaintext remote Agent Bot transport; loopback sidecars are always allowed")
	flags.StringVar(&opts.SandboxGatewayURL, "sandbox-gateway-url", "http://sandbox.fusion.localhost", "public Sandbox Gateway origin returned to the Console for Sandbox applications")
	flags.StringVar(&opts.SandboxRunnerRelay, "sandbox-runner-relay", "http://fusion-sandbox-gateway.fusion.svc.cluster.local:8084", "internal Sandbox Gateway Runner relay origin")
	flags.StringVar(&opts.SandboxGatewayProxyUpstream, "sandbox-gateway-proxy-upstream", "", "optional internal Sandbox Gateway origin proxied through this HTTP server for same-origin Console access")
}

// prepare 检查启动参数，并从环境读取平台的 MCP 地址策略。开关的值无效时拒绝启动。
func prepare(opts *application.Options) error {
	if err := opts.ValidateSandboxProviders(); err != nil {
		return err
	}
	policy, err := mcpendpoint.FromEnv(os.LookupEnv)
	opts.MCPPolicy = policy
	return err
}

func envOrDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
