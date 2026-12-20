package application

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

// setLayerEnvironment 设置基础层和平台服务层需要的全部环境变量，数据库使用独立的测试库。
func setLayerEnvironment(t *testing.T) {
	t.Helper()
	clearConfigEnvironment(t)
	setInfraEnvironment(t, pgtest.Isolated(t))
	keyPath := filepath.Join(t.TempDir(), "platform.key")
	if err := os.WriteFile(keyPath, []byte("0123456789abcdef0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_ENCRYPTION_KEY_FILE", keyPath)
	t.Setenv("FUSION_REQUIREMENT_S3_ENDPOINT", "")
	knowledgeTestEnv(t)
	memoryTestEnv(t, t.TempDir())
	connectorsTestEnv(t)
	useFakeCapabilityS3(t)
}

func layerTestOptions(t *testing.T) *Options {
	opts := validConfigOptions()
	opts.RuntimeDir = filepath.Join(t.TempDir(), "runtime")
	opts.RunnerImage = "registry.example/fusion-runner:v1"
	opts.DevelopmentEnvironmentImage = "registry.example/development:v1"
	return &opts
}

func TestAssembleFoundationAndServicesBuildTheRuntimeLayers(t *testing.T) {
	setLayerEnvironment(t)
	opts := layerTestOptions(t)
	life := newLifecycle()
	defer life.Close()
	providers := sandboxProviderModes{task: "e2b", development: "agent-sandbox"}
	f, err := assembleFoundation(life, opts, providers, false)
	if err != nil {
		t.Fatalf("assemble foundation: %v", err)
	}
	if f.opts != opts || f.providers != providers || f.runtimeDir != opts.RuntimeDir || f.keyProvider == nil || len(f.platformKey) != 32 {
		t.Fatalf("foundation = %+v", f)
	}
	if info, statErr := os.Stat(opts.RuntimeDir); statErr != nil || !info.IsDir() {
		t.Fatalf("runtime directory: %v", statErr)
	}
	if opts.RequirementSnapshotRoot != filepath.Join(opts.RuntimeDir, "requirement-snapshots") || f.requirementSnapshots == nil {
		t.Fatalf("requirement snapshot root = %q", opts.RequirementSnapshotRoot)
	}
	requireInfraStores(t, f.stores)
	if f.identity.service == nil || f.identity.authenticator == nil {
		t.Fatalf("identity = %+v", f.identity)
	}
	s, err := assembleServices(life, f, false)
	if err != nil {
		t.Fatalf("assemble services: %v", err)
	}
	if s.knowledge.base == nil || s.connectors.enterprise == nil || s.memory.models == nil || s.agentRuntime == nil {
		t.Fatalf("services = %+v", s)
	}
	assertPlanningServices(t, s.planning)
	if s.marketplace.CapabilityRegistry == nil || s.marketplace.SkillSync == nil {
		t.Fatalf("marketplace = %+v", s.marketplace)
	}
	if !slices.Contains(life.background, "skill-sync-scheduler") {
		t.Fatalf("background = %v, want the Skill synchronization scheduler", life.background)
	}
	in := newExecutionInputs(f, s, false)
	if in.opts.RequirementSnapshotRoot != opts.RequirementSnapshotRoot || in.skipMigrations || in.resolvedRuntimeDir != f.runtimeDir || in.taskProviderMode != "e2b" {
		t.Fatalf("execution inputs = %+v", in)
	}
	if in.postgresPool != f.stores.postgresPool || in.capabilityRegistry != s.marketplace.CapabilityRegistry || in.projectMemoryEndpoint != f.stores.projectMemoryRuntime.endpoint {
		t.Fatal("execution inputs do not reference the assembled services")
	}
}

// migratedLayerDatabase 用一次正常装配迁移测试库，然后关闭它。升级命令要求数据库已经迁移。
func migratedLayerDatabase(t *testing.T) {
	t.Helper()
	setLayerEnvironment(t)
	life := newLifecycle()
	defer life.Close()
	f, err := assembleFoundation(life, layerTestOptions(t), sandboxProviderModes{}, false)
	if err != nil {
		t.Fatalf("migrate foundation: %v", err)
	}
	if _, err = assembleServices(life, f, false); err != nil {
		t.Fatalf("migrate services: %v", err)
	}
}

func TestAssembleRuntimeLayersSkipMigrationsForTheUpgradeCommand(t *testing.T) {
	migratedLayerDatabase(t)
	t.Setenv("FUSION_MEMORY_ROOT", t.TempDir())
	life := newLifecycle()
	defer life.Close()
	f, err := assembleFoundation(life, layerTestOptions(t), sandboxProviderModes{}, true)
	if err != nil {
		t.Fatalf("assemble foundation: %v", err)
	}
	before := publicTableCount(t, f.stores.postgresPool)
	if _, err = assembleServices(life, f, true); err != nil {
		t.Fatalf("assemble services: %v", err)
	}
	if got := publicTableCount(t, f.stores.postgresPool); got != before {
		t.Fatalf("upgrade assembly created tables: %d -> %d", before, got)
	}
	if slices.Contains(life.background, "skill-sync-scheduler") {
		t.Fatalf("background = %v, want no scheduler for the upgrade command", life.background)
	}
	if !newExecutionInputs(f, services{}, true).skipMigrations {
		t.Fatal("execution inputs lost the skip flag")
	}
}

func TestAssembleFoundationStopsAtTheFirstFailure(t *testing.T) {
	clearConfigEnvironment(t)
	life := newLifecycle()
	defer life.Close()
	opts := validConfigOptions()
	opts.WorkMode = "unknown"
	_, err := assembleFoundation(life, &opts, sandboxProviderModes{}, false)
	requireStartupFailure(t, err, 2, "configure work mode")
	if len(life.stops) != 0 {
		t.Fatalf("stops = %d, want none before configuration succeeds", len(life.stops))
	}

	t.Setenv("FUSION_REQUIREMENT_S3_ENDPOINT", "")
	t.Setenv("FUSION_ENCRYPTION_KEY_FILE", "")
	opts = *layerTestOptions(t)
	_, err = assembleFoundation(life, &opts, sandboxProviderModes{}, false)
	requireStartupFailure(t, err, 1, "configure platform encryption key")
}

func TestAssembleServicesStopsAtTheFirstFailure(t *testing.T) {
	setLayerEnvironment(t)
	life := newLifecycle()
	defer life.Close()
	f, err := assembleFoundation(life, layerTestOptions(t), sandboxProviderModes{}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_KNOWLEDGE_S3_BUCKET", "")
	_, err = assembleServices(life, f, true)
	requireStartupFailure(t, err, 1, "configure Knowledge source object storage")
}

func TestPrepareRuntimeDir(t *testing.T) {
	t.Run("temporary directory is removed on stop", func(t *testing.T) {
		t.Setenv("TMPDIR", t.TempDir())
		life := newLifecycle()
		dir, err := prepareRuntimeDir(life, "")
		if err != nil || !strings.HasPrefix(filepath.Base(dir), "fusion-local-") {
			t.Fatalf("dir = %q err = %v", dir, err)
		}
		life.Close()
		if _, statErr := os.Stat(dir); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("temporary runtime directory still exists: %v", statErr)
		}
	})
	t.Run("explicit directory is created and kept", func(t *testing.T) {
		want := filepath.Join(t.TempDir(), "a", "b")
		life := newLifecycle()
		dir, err := prepareRuntimeDir(life, want)
		life.Close()
		if err != nil || dir != want {
			t.Fatalf("dir = %q err = %v", dir, err)
		}
		if info, statErr := os.Stat(want); statErr != nil || !info.IsDir() || info.Mode().Perm() != runtimeDirMode {
			t.Fatalf("runtime directory: %v", statErr)
		}
	})
	t.Run("failures register no cleanup", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		life := newLifecycle()
		_, err := prepareRuntimeDir(life, filepath.Join(file, "child"))
		requireStartupFailure(t, err, 1, "create runtime directory")
		t.Setenv("TMPDIR", filepath.Join(file, "missing"))
		_, err = prepareRuntimeDir(life, "")
		requireStartupFailure(t, err, 1, "create temporary runtime directory")
		if len(life.stops) != 0 {
			t.Fatalf("stops = %d, want none", len(life.stops))
		}
	})
}
