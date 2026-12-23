package application

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

type larkModuleConnectors struct{ enterpriseconnector.Service }

type larkModuleRuntime struct{}

func (larkModuleRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return agentruntime.RuntimeResult{}, nil
}

// requireLarkStartupFailure 断言 err 是指定退出码和日志消息的启动失败。
func requireLarkStartupFailure(t *testing.T, err error, code int, message string) *startupFailure {
	t.Helper()
	failure, ok := errors.AsType[*startupFailure](err)
	if !ok {
		t.Fatalf("error = %#v, want startup failure %q", err, message)
	}
	if failure.code != code || failure.message != message {
		t.Fatalf("startup failure = (%d, %q), want (%d, %q)", failure.code, failure.message, code, message)
	}
	return failure
}

// unreachableLarkPool 返回一个连不上的连接池：pgxpool 延迟连接，所以创建成功，执行 SQL 时失败。
func unreachableLarkPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://fusion@127.0.0.1:1/fusion?connect_timeout=1")
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestControlPlaneHostnameFallsBackWhenLookupFailsOrIsBlank(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		name string
		err  error
		want string
	}{
		"host":   {name: "cp-1", want: "cp-1"},
		"blank":  {name: "  ", want: "control-plane"},
		"failed": {name: "cp-1", err: errors.New("no hostname"), want: "control-plane"},
	}
	for label, tc := range cases {
		got := controlPlaneHostname(func() (string, error) { return tc.name, tc.err })
		if got != tc.want {
			t.Fatalf("%s: hostname = %q, want %q", label, got, tc.want)
		}
	}
}

func TestBuildLarkWithoutConnectorLeavesChannelOff(t *testing.T) {
	t.Parallel()
	module, err := buildLark(larkDependencies{Pool: unreachableLarkPool(t)})
	if err != nil {
		t.Fatalf("buildLark: %v", err)
	}
	if module.Hostname == "" || module.AgentRuns == nil {
		t.Fatalf("module = %#v, want hostname and an unbound Run bridge", module)
	}
	if module.Controller != nil || module.MessageChannels != nil || module.SharedGroups != nil || module.ChatBindingReader != nil {
		t.Fatalf("module = %#v, want the Lark channel off", module)
	}
}

func TestBuildLarkWiresControllerAndSharedGroups(t *testing.T) {
	t.Parallel()
	deps := larkDependencies{
		Pool: unreachableLarkPool(t), Upgrade: true, Connectors: larkModuleConnectors{}, Runtime: larkModuleRuntime{},
		Identity: &identity.Service{}, WorkspaceAgent: &workspaceagent.Application{},
	}
	module, err := buildLark(deps)
	if err != nil {
		t.Fatalf("buildLark: %v", err)
	}
	if module.Controller == nil || module.ChatBindingReader == nil || module.HTTP.repository == nil {
		t.Fatalf("module = %#v, want controller, binding reader and HTTP repository", module)
	}
	status, ok := module.MessageChannels.(larkMessageStatus)
	if !ok || status.controller != module.Controller || status.organizationID != identity.DefaultOrganizationID {
		t.Fatalf("message channels = %#v, want the controller status of the default organization", module.MessageChannels)
	}
	if module.SharedGroups == nil || module.SharedGroups.threadPolicies == nil {
		t.Fatalf("shared groups = %#v, want thread policies from the Bot store", module.SharedGroups)
	}
	if module.HTTP.agent != deps.WorkspaceAgent {
		t.Fatalf("HTTP agent = %p, want %p", module.HTTP.agent, deps.WorkspaceAgent)
	}
}

func TestBuildLarkRejectsMissingPlatformAssistantRuntime(t *testing.T) {
	t.Parallel()
	_, err := buildLark(larkDependencies{Pool: unreachableLarkPool(t), Upgrade: true, Connectors: larkModuleConnectors{}})
	failure := requireLarkStartupFailure(t, err, 2, "configure platform Bot assistant")
	if !errors.Is(failure, ErrPlatformAssistantInvalid) {
		t.Fatalf("cause = %v, want ErrPlatformAssistantInvalid", failure.err)
	}
}

func TestOpenLarkStoresReportsRepositoryFailures(t *testing.T) {
	t.Parallel()
	_, _, err := openLarkStores(nil, false)
	_ = requireLarkStartupFailure(t, err, 2, "open Lark channel repository")

	_, _, err = openLarkStores(unreachableLarkPool(t), false)
	_ = requireLarkStartupFailure(t, err, 2, "migrate Lark channel repository")
}

func TestOpenLarkStoresMigratesBothRepositories(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	repository, botStore, err := openLarkStores(pool, false)
	if err != nil {
		t.Fatalf("openLarkStores: %v", err)
	}
	if repository == nil || botStore == nil {
		t.Fatalf("stores = (%v, %v), want both", repository, botStore)
	}
	// 迁移可以重复执行：第二次启动使用同一个数据库。
	if _, _, err = openLarkStores(pool, false); err != nil {
		t.Fatalf("openLarkStores again: %v", err)
	}
}

func TestLarkPlatformChannelBuildsBackendFromBootstrap(t *testing.T) {
	t.Parallel()
	assistant, err := newLarkPlatformAssistant(larkModuleRuntime{}, &workspaceagent.PlatformModelResolver{}, &identity.Service{}, newPlatformOperationBridge())
	if err != nil {
		t.Fatalf("assistant: %v", err)
	}
	deps := larkDependencies{Identity: &identity.Service{}, WorkspaceAgent: &workspaceagent.Application{}, Interactions: &larkInteractionBridge{}}
	agentRuns := &larkAgentRunBridge{}
	channel := newLarkPlatformChannelFor(deps, nil, assistant, agentRuns, nil)
	if channel.interactions != deps.Interactions {
		t.Fatalf("interactions = %p, want %p", channel.interactions, deps.Interactions)
	}
	backend, err := channel.backend(larkChannelBootstrap{TenantID: "tenant-1"})
	if err != nil {
		t.Fatalf("backend: %v", err)
	}
	platform, ok := backend.(*larkPlatformBackend)
	if !ok || platform.Assistant != assistant || platform.External.config.TenantID != "tenant-1" || platform.WorkspaceAgent != deps.WorkspaceAgent || platform.AgentRuns != agentRuns {
		t.Fatalf("backend = %#v, want assistant, bootstrap, Workspace Agent and Agent runs wired", backend)
	}
}
