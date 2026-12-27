package development

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"

	diagnosticbootstrap "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/bootstrap/sandboxdiagnostic"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/bootstrap/servergroup"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	artifactinstall "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/artifactinstall"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/developmentmetrics"
	managed "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/managed"
	taskruntime "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/runtime"
	projectide "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/ide/project"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sandboxsecrets"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sandboxsubscription"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/terminalbroker"
	projectworkdir "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	metricscontract "github.com/SkyMythos-ai/fusion-harness/libraries/platform/developmentmetrics"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/coder/websocket"
	"golang.org/x/sync/errgroup"
)

const (
	defaultWorkspaceAPIPort = "8081"
	defaultTerminalPort     = "17681"
)

type developmentStartup struct {
	editor               *projectworkdir.WorkspaceEditor
	conversationStore    *agentconversation.Store
	metricRuntime        *developmentmetrics.Runtime
	conversationRecorder observability.Recorder
	closeTelemetry       func()
}

func (s *developmentStartup) close(ctx context.Context) {
	if s.conversationStore != nil {
		_ = s.conversationStore.Close()
	}
	if s.closeTelemetry != nil {
		s.closeTelemetry()
	}
	if s.metricRuntime != nil {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if shutdownErr := s.metricRuntime.Shutdown(shutdownCtx); shutdownErr != nil {
			slog.Warn("shutdown development resource metrics", "error", shutdownErr)
		}
	}
	if s.editor != nil {
		closeDevelopmentEditor(s.editor)
	}
}

type developmentConversationOpener interface {
	open(workspace, userID string) (*agentconversation.Store, error)
}

type defaultConversationOpener struct{}

func (defaultConversationOpener) open(workspace, userID string) (*agentconversation.Store, error) {
	return openDevelopmentConversationStore(workspace, userID)
}

type developmentStartupPaths struct {
	workspace          string
	home               string
	runtimeDir         string
	rustupSeed         string
	conversationOpener developmentConversationOpener
}

func prepareDevelopmentIOStartup(ctx context.Context, userID, environmentID string, runtimeGeneration uint64, paths developmentStartupPaths) (*developmentStartup, error) {
	startup := &developmentStartup{}
	opener := paths.conversationOpener
	if opener == nil {
		opener = defaultConversationOpener{}
	}
	var group errgroup.Group
	group.Go(func() error {
		editor, err := openDevelopmentEditor(ctx, paths.workspace, runtimeGeneration)
		if err != nil {
			return fmt.Errorf("open workspace editor: %w", err)
		}
		startup.editor = editor
		return nil
	})
	group.Go(func() error {
		store, err := opener.open(paths.workspace, userID)
		if err != nil {
			return err
		}
		startup.conversationStore = store
		return nil
	})
	group.Go(func() error {
		runtime, err := startDevelopmentMetrics(ctx, userID, environmentID, paths.workspace)
		if err != nil {
			return err
		}
		startup.metricRuntime = runtime
		return nil
	})
	group.Go(func() error {
		startup.conversationRecorder, startup.closeTelemetry = startConversationTelemetry(ctx)
		return nil
	})
	if err := group.Wait(); err != nil {
		startup.close(ctx)
		return nil, err
	}
	return startup, nil
}

func openDevelopmentConversationStore(workspace, userID string) (*agentconversation.Store, error) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("FUSION_RUNNER_STATELESS_CLOUD")), "true") {
		return nil, errors.New("fusion-harness: local SQLite persistence is disabled in stateless cloud mode")
	}
	store, err := agentconversation.Open(filepath.Join(workspace, ".fusion", "agent-conversations"), userID)
	if err != nil {
		return nil, fmt.Errorf("open AgentBot conversation storage: %w", err)
	}
	store.SetProjectRootResolver(projectworkdir.DevelopmentProjectRootResolver(workspace))
	if err := ConfigureProjectMemoryBackend(store); err != nil {
		_ = store.Close()
		return nil, err
	}
	return store, nil
}

func prepareDevelopmentRuntimeEnv(ctx context.Context, home, runtimeDir, rustupSeed string) error {
	if err := prepareDevelopmentShellEnvironment(home, rustupSeed, os.LookupEnv, os.Setenv); err != nil {
		return err
	}
	if err := prepareDevelopmentTools(ctx, home); err != nil {
		return fmt.Errorf("prepare development tool environment: %w", err)
	}
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return err
	}
	if err := materializeAgentCLIFromEnvironment(home, os.LookupEnv, os.Setenv); err != nil {
		return err
	}
	return materializeArtifactConfigurationFromEnvironment(home, sandboxsecrets.LookupEnv, os.Unsetenv)
}

func startDevelopmentMetrics(ctx context.Context, userID, environmentID, workspace string) (*developmentmetrics.Runtime, error) {
	cpuMillis, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("FUSION_DEVELOPMENT_CPU_MILLIS")))
	storageGiB, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("FUSION_DEVELOPMENT_STORAGE_GIB")))
	metricInterval := 5 * time.Second
	if value, parseErr := strconv.ParseInt(strings.TrimSpace(os.Getenv("OTEL_METRIC_EXPORT_INTERVAL")), 10, 64); parseErr == nil && value > 0 {
		metricInterval = time.Duration(value) * time.Millisecond
	}
	metricRuntime, err := developmentmetrics.Start(ctx, developmentmetrics.Config{
		Enabled:           true,
		ExportOTel:        observability.OTelEnabledFromEnvironment(os.LookupEnv),
		UserID:            userID,
		EnvironmentID:     environmentID,
		CPUMillis:         cpuMillis,
		StorageGiB:        storageGiB,
		WorkspacePath:     workspace,
		ExtraStoragePaths: []string{"/home/fusion"},
		Interval:          metricInterval,
	})
	if err != nil {
		return nil, fmt.Errorf("configure development resource metrics: %w", err)
	}
	return metricRuntime, nil
}

func registerDevelopmentLifecycle(ctx context.Context, mux *http.ServeMux, userID string, generation uint64, activity *runtimeactivity.Tracker, credentialDir string) {
	mux.Handle("POST "+lifecycle.PostRestorePath, lifecycle.NewPostRestoreHandler(lifecycle.PostRestoreConfig{
		OwnerID:       userID,
		Generation:    generation,
		CredentialDir: credentialDir,
		Activity:      activity,
	}))
	go safego.Run("development.watch_wall_clock_jump", func() {
		lifecycle.WatchWallClockJump(ctx, lifecycle.DefaultClockWatchInterval, lifecycle.DefaultClockJumpThreshold, lifecycle.WallClockJumpHandler(activity))
	})
}

// Run 组装开发环境能力，并在取消或任一监听失败时关闭全部服务。
func Run(parent context.Context) error {
	userID := strings.TrimSpace(os.Getenv("FUSION_DEVELOPMENT_USER_ID"))
	environmentID := strings.TrimSpace(os.Getenv("FUSION_DEVELOPMENT_ENVIRONMENT_ID"))
	if userID == "" || environmentID == "" || strings.ContainsAny(userID+environmentID, "\r\n/") {
		return errors.New("development environment identity is required")
	}
	workspaceAPIPort, err := managedServicePort(os.LookupEnv, "FUSION_WORKSPACE_API_PORT", defaultWorkspaceAPIPort)
	if err != nil {
		return err
	}
	terminalPort, err := managedServicePort(os.LookupEnv, "FUSION_TERMINAL_PORT", defaultTerminalPort)
	if err != nil {
		return err
	}
	if err := os.MkdirAll("/workspace/.fusion", 0o700); err != nil {
		return err
	}
	runtimeGeneration, err := agentSessionGeneration(os.LookupEnv)
	if err != nil {
		return errors.New("authoritative development runtime generation is required")
	}
	diagnosticIdentity, err := diagnosticbootstrap.PrepareEnvironment(sandboxidentity.Identity{Kind: "development", ID: environmentID, Generation: runtimeGeneration})
	if err != nil {
		return fmt.Errorf("prepare development diagnostic identity: %w", err)
	}
	activity := runtimeactivity.New()
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopPprof, pprofErr := observability.StartPprofFromEnv(ctx)
	if pprofErr != nil {
		slog.Warn("start diagnostic pprof server", "error", pprofErr)
	}
	defer stopPprof()
	paths := developmentStartupPaths{
		workspace:  "/workspace",
		home:       "/home/fusion",
		runtimeDir: "/var/lib/fusion/development-environment",
		rustupSeed: bundledRustupHome,
	}
	// 先在主 goroutine 顺序冻结全局环境变量，再并发执行纯 I/O 启动步骤。
	if err := prepareDevelopmentRuntimeEnv(ctx, paths.home, paths.runtimeDir, paths.rustupSeed); err != nil {
		return err
	}
	startup, err := prepareDevelopmentIOStartup(ctx, userID, environmentID, runtimeGeneration, paths)
	if err != nil {
		return err
	}
	defer startup.close(ctx)
	editor, conversationStore, conversationRecorder := startup.editor, startup.conversationStore, startup.conversationRecorder
	claude := sandboxsubscription.NewClaude("/home/fusion/.fusion/skybot-subscriptions/claude-code")
	codex := sandboxsubscription.NewCodex("/home/fusion/.fusion/skybot-subscriptions/codex")
	qwen := sandboxsubscription.NewQwen(ctx, "/home/fusion/.fusion/skybot-subscriptions")
	agy := sandboxsubscription.NewAGY("/home/fusion/.fusion/skybot-subscriptions/agy")
	defer claude.Close(ctx)
	defer codex.Close()
	defer qwen.Close()
	defer agy.Close(ctx)
	terminals := sandboxTerminalTargets{owner: userID, environment: environmentID, generation: runtimeGeneration, claude: claude, codex: codex, qwen: qwen.Terminal(userID), agy: agy}
	broker, err := terminalbroker.New(terminalbroker.Config{Context: ctx, ReconnectGrace: 10 * time.Minute, MaxReplayBytes: 1 << 20, KeepDetachedAlive: true, Activity: activity, Resolve: terminals.resolve})
	if err != nil {
		return err
	}
	defer func() { _ = broker.Close() }()
	activity.AddSource(func() (bool, error) { return broker.Active(), nil })
	healthMux := http.NewServeMux()
	defer configureRuntimeFeatures(ctx, healthMux, userID, runtimeGeneration, activity)()
	healthMux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte("{\"status\":\"ok\"}\n"))
	})
	healthMux.Handle("GET /internal/v1/runtime-activity", runtimeactivity.Handler(userID, runtimeGeneration, activity))
	healthMux.Handle("GET "+metricscontract.InternalPath, developmentmetrics.Handler(startup.metricRuntime, userID, runtimeGeneration))
	registerDevelopmentLifecycle(ctx, healthMux, userID, runtimeGeneration, activity, "")
	threadWorkspaces, purgeGate := configureProjectWorkspaceFiles(healthMux, conversationStore, "/workspace", userID, editor, activity)
	projectIDE, err := projectide.NewProjectIDEHost(ctx, userID, runtimeGeneration, "/workspace/.fusion/project-ide", "/opt/fusion/code-server/extensions", projectworkdir.ProjectIDERootResolver(conversationStore, "/workspace"), projectide.CodeServerLauncher{ProcessRegistry: activity}, activity)
	if err != nil {
		return fmt.Errorf("configure project IDE: %w", err)
	}
	defer projectIDE.Close()
	projectIDE.SetAccessGuard(projectworkdir.ThreadAccessGuard(conversationStore))
	previewFiles := projectworkdir.ProjectPreviewFileRootResolver(conversationStore, conversationStore, threadWorkspaces, "/workspace")
	projectIDE.SetFileRootResolver(previewFiles)
	previewService, closePreview := configureBrowserPreview(ctx, healthMux, userID, runtimeGeneration, activity, previewFiles)
	defer closePreview()
	healthMux.Handle(projectide.ProjectIDEPrefix, projectIDE)
	diagnosticDirectory := developmentDiagnosticDirectory(conversationStore, "/workspace", userID, runtimeGeneration)
	subscriptions := &sandboxSubscriptions{owner: userID, generation: runtimeGeneration, qwen: qwen, claude: claude, codex: codex, agy: agy, binding: conversationStore.Binding, activity: activity}
	healthMux.Handle("POST "+agentbotv1.SubscriptionPath, subscriptions)
	agentSessions, err := agentsession.NewContext(ctx, agentsession.Config{NativeFactory: acpbot.New,
		SubscriptionEnvironment:    subscriptions.environment,
		SubscriptionModelRoute:     subscriptions.modelRoute,
		SubscriptionWorkingDir:     "/opt/fusion/qwen-chat",
		QwenSubscriptionCommand:    []string{"/usr/local/bin/qwen", "--acp", "--bare", "--safe-mode", "--auth-type", "qwen-subscription", "--approval-mode", "default"},
		NativeEventHistory:         conversationStore.NativeTurnEvents,
		ResolveDiagnosticDirectory: diagnosticDirectory,
		Questions:                  conversationStore,
		PrepareThreadMemberWait:    conversationStore.PrepareThreadMemberWait,
		CodexModelCatalogPath:      "/etc/fusion/codex-models.json",
		Root:                       "/workspace", OwnerID: userID, Generation: runtimeGeneration, Activity: activity,
		AuthorizeConversation: func(ctx context.Context, workspace, conversation string) error {
			return conversationStore.AuthorizeExecution(ctx, workspace, conversation)
		},
		ResolveThreadWorkspace: projectworkdir.ThreadScopeResolver(conversationStore, "/workspace"),
		ResolveWorkingDirectory: func(ctx context.Context, workspaceID, conversationID string) (string, error) {
			return projectworkdir.ThreadExecutionRootResolver(conversationStore, "/workspace")(ctx, workspaceID, conversationID, "")
		},
		Commands: agentruntime.Commands(), NativeCommands: agentruntime.NativeCommands(),
	})
	if err != nil {
		return fmt.Errorf("configure AgentBot ACP sessions: %w", err)
	}
	defer agentSessions.Close()
	if err = conversationStore.ConfigureSidecarLifecycle(ctx, agentSessions.StopConversationSidecars); err != nil {
		return fmt.Errorf("recover conversation Sidecars: %w", err)
	}
	diagnosticServer, err := diagnosticbootstrap.Attach(diagnosticIdentity, agentSessions, developmentDiagnosticAuthorization(diagnosticDirectory, userID), healthMux)
	if err != nil {
		return fmt.Errorf("configure development diagnostics: %w", err)
	}
	threadWorkspaces.SetQuiesce(threadWorkspaceQuiesce(projectIDE, agentSessions))
	configureProjectPurger(conversationStore, projectIDE, agentSessions, "/workspace", purgeGate, editor)
	activity.AddSource(func() (bool, error) { return agentSessions.Active(), nil })
	healthMux.Handle("/internal/v1/agent-sessions/", agentSessions.Handler())
	healthMux.Handle(workspaceFileBridgePath, newWorkspaceFileBridgeHandler("/workspace", userID, runtimeGeneration, agentSessions.ActiveWorkingDirectory, activity))
	artifactInstallations := artifactinstall.NewArtifactInstallationHandler("/home/fusion", userID, activity)
	healthMux.Handle("/internal/v1/artifact-installations", artifactInstallations)
	healthMux.Handle("/internal/v1/artifact-installations/", artifactInstallations)
	managedEngine := managed.NewSupervisorManagedEngine(userID, "/workspace", managed.ProductionManagedRuntimeFactory(taskruntime.ACPConfig{

		AgentBridge: envOr("FUSION_AGENT_BRIDGE_COMMAND", "/app/fusion-agent-bridge"), NativeCommands: agentruntime.NativeCommands(), Commands: agentruntime.Commands(),
	}))
	memberEngine := managed.NewMemberExecutionEngine(managedEngine, agentSessions, runtimeGeneration)
	memberEngine.ConfigureConversations(conversationStore)
	defer memberEngine.Close()
	activity.AddSource(func() (bool, error) { return memberEngine.Active(), nil })
	managedExecutions := managed.NewManagedExecutionHandler("/workspace", userID, memberEngine)
	healthMux.Handle("/internal/v1/managed-role-executions/", managedExecutions)
	conversationOptions := agentconversation.ServerOptions{Telemetry: conversationRecorder}
	if previewService != nil {
		conversationOptions.Browser = previewService
	}
	conversationServer, err := agentconversation.NewServer(ctx, conversationStore, runtimeGeneration, conversationNativeExecutor{sessions: agentSessions, owner: userID, generation: runtimeGeneration}, conversationOptions)
	if err != nil {
		return fmt.Errorf("open AgentBot conversation server: %w", err)
	}
	defer conversationServer.Close()
	conversationServer.RunMemberReconciler(memberEngine)
	daemonToken, tokenErr := loadDaemonToken()
	if tokenErr != nil {
		return tokenErr
	}
	healthHandler, closeConversationRPC := conversationHTTPHandler(healthMux, conversationServer, daemonToken) //nolint:contextcheck // grpc stream interceptor reads ss.Context()
	defer closeConversationRPC()
	healthServer := &http.Server{Addr: "0.0.0.0:" + workspaceAPIPort, Handler: healthHandler, ReadHeaderTimeout: 5 * time.Second}
	terminalServer := &http.Server{Addr: "0.0.0.0:" + terminalPort, Handler: requireDaemonBearer(daemonToken, newTerminalHandler(broker.Handler())), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Minute}
	return servergroup.Run(ctx, func() { stop(); closeConversationRPC() }, diagnosticbootstrap.Servers(diagnosticServer, healthServer, terminalServer)...)

}

func agentSessionGeneration(lookup func(string) (string, bool)) (uint64, error) {
	raw, present := lookup("FUSION_RUNTIME_GENERATION")
	if !present || strings.TrimSpace(raw) == "" {
		// Existing built-in development environments predate the explicit
		// generation field and have an authoritative provider generation of 1.
		return 1, nil
	}
	generation, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || generation == 0 {
		return 0, errors.New("invalid runtime generation")
	}
	return generation, nil
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func managedServicePort(lookup func(string) (string, bool), name, fallback string) (string, error) {
	value := fallback
	if configured, ok := lookup(name); ok && strings.TrimSpace(configured) != "" {
		value = strings.TrimSpace(configured)
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("%s must be a valid TCP port", name)
	}
	return strconv.Itoa(port), nil
}

func newTerminalHandler(terminal http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, request *http.Request) {
		connection, err := websocket.Accept(writer, request, &websocket.AcceptOptions{Subprotocols: []string{terminalbroker.Subprotocol}})
		if err != nil {
			return
		}
		defer connection.CloseNow()
		if connection.Subprotocol() != terminalbroker.Subprotocol {
			_ = connection.Close(websocket.StatusPolicyViolation, "terminal health subprotocol required")
			return
		}
		_ = connection.Close(websocket.StatusNormalClosure, "healthy")
	})
	mux.Handle("/", terminal)
	return mux
}

func resolveTerminalTarget(ownerID, environmentID string, request *http.Request) (terminalbroker.Target, error) {
	pathPrefix := "/api/v1/workspaces/"
	pathSuffix := fmt.Sprintf("/development-environments/%s/terminal/ws", environmentID)
	forwardedUserID := strings.TrimSpace(request.Header.Get("X-Forwarded-User"))
	workspaceID := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, pathPrefix), pathSuffix)
	if !strings.HasPrefix(request.URL.Path, pathPrefix) || !strings.HasSuffix(request.URL.Path, pathSuffix) || workspaceID == "" || strings.Contains(workspaceID, "/") || forwardedUserID != ownerID {
		return terminalbroker.Target{}, terminalbroker.ErrForbidden
	}
	return terminalbroker.Target{
		ID:     ownerID + "/development-environment/" + environmentID,
		UserID: ownerID,
		Command: terminalbroker.Command{
			Path: "/usr/bin/zsh",
			Args: []string{"-l", "-o", "nohup", "-o", "nocheckjobs"},
			Dir:  "/workspace",
			Env:  []string{"SHELL=/usr/bin/zsh"},
		},
	}, nil
}
