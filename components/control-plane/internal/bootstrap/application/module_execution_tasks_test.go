package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/toolchaintest"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// executionEnterpriseDocuments 只用于满足 Connector Broker 的非空检查。
type executionEnterpriseDocuments struct{ enterpriseconnector.Service }

// executionCustomConnectors 提供任务管理器配置需要的用户连接器密钥解析。
type executionCustomConnectors struct{ customconnector.Service }

func (executionCustomConnectors) ResolveSelected(context.Context, string, string, string) (customconnector.SelectedConnection, sandboxruntime.SecretMaterial, error) {
	return customconnector.SelectedConnection{}, nil, nil
}

func TestPrepareTaskServicesCreatesKnowledgeAccessAndProvisioner(t *testing.T) {
	t.Setenv("FUSION_SANDBOX_TOKEN_KEY", executionTestTokenKey)
	t.Setenv("FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT", "")
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	tasks, err := prepareTaskServices(in, resolveExecutionEndpoints(in.opts), &remoteManagerRef{})
	if err != nil {
		t.Fatal(err)
	}
	if string(tasks.tokenKey) != executionTestTokenKey || tasks.knowledgeSigner == nil || tasks.platformCLISigner == nil {
		t.Fatalf("knowledge = %+v", tasks)
	}
	if tasks.capabilityProvisioner == nil || tasks.enterpriseDocumentBroker != nil || tasks.runtimeSnapshots != nil {
		t.Fatalf("services = %+v", tasks)
	}
	releases, err := in.toolchainService.ListReleases(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if err != nil || len(releases) == 0 {
		t.Fatalf("toolchain releases = %d, %v", len(releases), err)
	}
}

func TestPrepareTaskServicesReportsEachFailedStep(t *testing.T) {
	endpoints := executionEndpoints{internalBaseURL: "http://cp:8080", taskProxyAddress: "proxy:8082"}
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	t.Setenv("FUSION_SANDBOX_TOKEN_KEY", "short")
	_, err := prepareTaskServices(in, endpoints, &remoteManagerRef{})
	requireExecutionFailure(t, err, 2, "configure task knowledge access")

	t.Setenv("FUSION_SANDBOX_TOKEN_KEY", executionTestTokenKey)
	in = newExecutionTestInputs(t, executionTestRunnerImage)
	_, err = prepareTaskServices(in, executionEndpoints{internalBaseURL: "cp", taskProxyAddress: "proxy:8082"}, &remoteManagerRef{})
	requireExecutionFailure(t, err, 2, "create capability provisioner")

	in.enterpriseConnectorService, in.identityService, in.postgresPool = executionEnterpriseDocuments{}, &identity.Service{}, newExecutionTestPool(t)
	in.postgresPool.Close()
	_, err = prepareTaskServices(in, endpoints, &remoteManagerRef{})
	requireExecutionFailure(t, err, 2, "configure Connector Broker repository")

	in = newExecutionTestInputs(t, executionTestRunnerImage)
	t.Setenv("FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT", "http://s3.internal")
	_, err = prepareTaskServices(in, endpoints, &remoteManagerRef{})
	requireExecutionFailure(t, err, 2, "configure Runtime Snapshot S3 store")

	in.sandboxRuntimeService = newFailingSettings(t, &failingSettingsRepository{MemoryRepository: sandboxsettingstest.NewMemoryRepository()})
	_, err = prepareTaskServices(in, endpoints, &remoteManagerRef{})
	requireExecutionFailure(t, err, 2, "resolve Sandbox Runtime Profile for Toolchain Catalog")
}

func TestOpenEnterpriseDocumentBrokerMigratesItsRepository(t *testing.T) {
	t.Parallel()
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	in.enterpriseConnectorService, in.identityService, in.postgresPool = executionEnterpriseDocuments{}, &identity.Service{}, newExecutionTestPool(t)
	broker, err := openEnterpriseDocumentBroker(in, []byte(executionTestTokenKey), &remoteManagerRef{})
	if err != nil || broker == nil {
		t.Fatalf("broker = %v, %v", broker, err)
	}
	in.skipMigrations = true
	_, err = openEnterpriseDocumentBroker(in, []byte("short"), &remoteManagerRef{})
	requireExecutionFailure(t, err, 2, "configure Connector Broker")
}

func TestOpenRuntimeSnapshotsCreatesTheCoordinatorFromTheEnvironment(t *testing.T) {
	t.Setenv("FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT", "http://s3.internal:9000")
	t.Setenv("FUSION_RUNTIME_SNAPSHOT_S3_BUCKET", "snapshots")
	t.Setenv("FUSION_RUNTIME_SNAPSHOT_S3_ACCESS_KEY", "access")
	t.Setenv("FUSION_RUNTIME_SNAPSHOT_S3_SECRET_KEY", "secret")
	coordinator, err := openRuntimeSnapshots(t.TempDir())
	if err != nil || coordinator == nil {
		t.Fatalf("coordinator = %v, %v", coordinator, err)
	}
	_, err = openRuntimeSnapshots("relative")
	requireExecutionFailure(t, err, 2, "configure Runtime Snapshot coordinator")
}

func TestLoadRuntimeSnapshotS3ConfigNormalizesAndFallsBackToCapabilityS3(t *testing.T) {
	t.Parallel()
	enabled, cfg := loadRuntimeSnapshotS3Config(func(key string) (string, bool) {
		switch key {
		case "FUSION_CAPABILITY_S3_ENDPOINT":
			return "fusion-ministack.fusion.svc.cluster.local:4566", true
		case "FUSION_CAPABILITY_S3_SECURE":
			return "0", true
		case "FUSION_CAPABILITY_S3_BUCKET":
			return "capabilities", true
		case "FUSION_CAPABILITY_S3_ACCESS_KEY":
			return "ak", true
		case "FUSION_CAPABILITY_S3_SECRET_KEY":
			return "sk", true
		default:
			return "", false
		}
	})
	if !enabled || cfg.Endpoint != "http://fusion-ministack.fusion.svc.cluster.local:4566" || cfg.Bucket != "capabilities" || cfg.Prefix != "runtime-snapshots" || cfg.Region != "us-east-1" {
		t.Fatalf("unexpected fallback snapshot s3 config: enabled=%v cfg=%+v", enabled, cfg)
	}

	explicitOff, _ := loadRuntimeSnapshotS3Config(func(key string) (string, bool) {
		if key == "FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT" {
			return "", true
		}
		if key == "FUSION_CAPABILITY_S3_ENDPOINT" {
			return "fusion-ministack:4566", true
		}
		return "", false
	})
	if explicitOff {
		t.Fatal("expected explicit empty FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT to disable snapshot store")
	}
}

// failingToolchainRepository 让读取 Toolchain 发布记录失败。
type failingToolchainRepository struct {
	*toolchaintest.MemoryRepository
}

func (failingToolchainRepository) GetRelease(context.Context, string) (toolchain.Release, error) {
	return toolchain.Release{}, errors.New("toolchain store unavailable")
}

func TestBootstrapTaskToolchainReportsACatalogFailure(t *testing.T) {
	t.Parallel()
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	toolchains, err := toolchain.New(failingToolchainRepository{MemoryRepository: toolchaintest.NewMemoryRepository()})
	if err != nil {
		t.Fatal(err)
	}
	requireExecutionFailure(t, bootstrapTaskToolchain(in.sandboxRuntimeService, toolchains), 2, "bootstrap Toolchain Catalog")
}

func TestNewRemoteTaskConfigWiresTheExecutionServices(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", " http://otel:4318 ")
	t.Setenv("FUSION_OBSERVABILITY_CAPTURE_CONTENT", "TRUE")
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	store, err := requirement.NewFilesystemStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in.requirementSnapshots, in.customConnectorService = store, executionCustomConnectors{}
	in.opts.GitCloneDNSOverHTTPS, in.opts.CapabilityMaterializerImage, in.opts.SandboxRunnerRelay = "https://dns.example/dns-query", "materializer@sha256:1", "http://relay"
	task := &executionFakeProvider{name: "task"}
	broker := sandboxruntime.NewMemorySecretLeaseBroker(time.Now)
	endpoints := executionEndpoints{internalBaseURL: "http://cp:8080", taskProxyAddress: "proxy:8082"}
	config := newRemoteTaskConfig(in, broker, endpoints, executionSandboxes{taskAdapter: task, templateRef: "template-a", taskMountedID: "cluster-a"}, taskServices{tokenKey: []byte(executionTestTokenKey)})
	if config.Provider != sandboxruntime.Provider(task) || config.TemplateRef != "template-a" || config.SecretLeases != broker || config.GitProxyAddress != "proxy:8082" || config.KnowledgeBaseURL != "http://cp:8080/internal/v1/platform-cli" || config.PlatformCLIURL != "http://cp:8080/internal/v1/platform-cli" {
		t.Fatalf("sandbox config = %+v", config)
	}
	if config.InstallationID != "fusion-local" || config.RunnerImage != executionTestRunnerImage || config.GitCloneDNSOverHTTPS != "https://dns.example/dns-query" || config.CapabilityMaterializerImage != "materializer@sha256:1" || config.RunnerRelayEndpoint != "http://relay" {
		t.Fatalf("options = %+v", config)
	}
	if config.OTLPExporterEndpoint != "http://otel:4318" || !config.CaptureObservationContent || string(config.RunnerTokenKey) != executionTestTokenKey {
		t.Fatalf("environment = %+v", config)
	}
	if config.NotifyTaskTerminal == nil || config.ResolveTaskCapabilities == nil || config.AuthorizeCreation == nil || config.ResolveTaskRequirements == nil {
		t.Fatal("resolvers are missing")
	}
}
