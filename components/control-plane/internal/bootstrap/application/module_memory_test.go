package application

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

func writeMemoryToken(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(strings.Repeat("t", 40)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func memoryTestEnv(t *testing.T, _ string) {
	t.Helper()
	t.Setenv("FUSION_MEMORY_EMBEDDING_BASE_URL", "")
	t.Setenv("FUSION_MEMORY_EMBEDDING_MODEL", "")
	t.Setenv("FUSION_MEMORY_EMBEDDING_API_KEY_FILE", "")
	t.Setenv("FUSION_MEMORY_ENABLED", "true")
}

func newMemoryTestDeps(t *testing.T) memoryDeps {
	t.Helper()
	root := t.TempDir()
	memoryTestEnv(t, root)
	pool := moduleTestPool(t)
	ctx := context.Background()
	identityRepository := identity.NewPostgresRepository(pool)
	taskRepository, err := remotetask.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	agentRepository, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, migrate := range []func(context.Context) error{identityRepository.Migrate, taskRepository.Migrate} {
		if err = migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	projectMemory := projectMemoryTestRuntime(t, pool)
	repository, err := personalmemory.NewStoreRepository(projectMemory.store, projectMemory.records)
	if err != nil {
		t.Fatal(err)
	}
	return memoryDeps{pool: pool, repository: repository, projectMemory: projectMemory, taskRepository: taskRepository, workspaceAgentRepo: agentRepository, gatewayRegistry: moduleTestGatewayRegistry(t, pool, moduleTestKeyProvider(t))}
}
func TestBuildMemoryAssemblesNative(t *testing.T) {
	deps := newMemoryTestDeps(t)
	life := newLifecycle()
	defer life.Close()
	module, err := buildMemory(life, deps)
	if err != nil {
		t.Fatal(err)
	}
	if module.personal == nil || module.storeEngine == nil || module.nativeEngine == nil || module.distillation == nil || module.workflowBridge == nil || module.taskRelay == nil || module.evidenceRelay == nil {
		t.Fatal("memory wiring incomplete")
	}
	if enabled, err := module.distillation.Enabled(t.Context()); err != nil || !enabled {
		t.Fatalf("enabled=%v: %v", enabled, err)
	}
}

func TestBuildWorkspaceAgentRuntimeEmbedded(t *testing.T) {
	t.Parallel()
	life := newLifecycle()
	runtime, err := buildWorkspaceAgentRuntime(life, "  ", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if runtime == nil || len(life.stops) != 0 {
		t.Fatalf("runtime = %v, stops = %d", runtime, len(life.stops))
	}
}

func TestBuildWorkspaceAgentRuntimeRemote(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FUSION_AGENT_BOT_TOKEN_FILE", writeMemoryToken(t, dir, "bot-token"))
	life := newLifecycle()
	runtime, err := buildWorkspaceAgentRuntime(life, "http://127.0.0.1:9", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if runtime == nil || len(life.stops) != 1 {
		t.Fatalf("runtime = %v, stops = %d", runtime, len(life.stops))
	}
	life.Close()
}

func TestBuildWorkspaceAgentRuntimeReportsFailures(t *testing.T) {
	t.Setenv("FUSION_AGENT_BOT_TOKEN_FILE", filepath.Join(t.TempDir(), "missing"))
	_, err := buildWorkspaceAgentRuntime(newLifecycle(), "http://127.0.0.1:9", "", true)
	requireStartupFailure(t, err, 1, "open Agent Bot token")
	t.Setenv("FUSION_AGENT_BOT_TOKEN_FILE", writeMemoryToken(t, t.TempDir(), "bot-token"))
	_, err = buildWorkspaceAgentRuntime(newLifecycle(), "ftp://127.0.0.1:9", "", false)
	requireStartupFailure(t, err, 1, "open remote Agent Bot runtime")
}
