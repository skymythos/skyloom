package application

import (
	"log/slog"
	"testing"
	"time"

	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// executionPlainProvider 只实现 Provider，不支持持久工作区。
type executionPlainProvider struct{ sandboxruntime.Provider }

func newDevelopmentExecutionInputs(t *testing.T) executionInputs {
	t.Helper()
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	in.developmentEnvironmentRepository = developmentenvironment.NewPostgresRepository(nil)
	return in
}

func TestOpenDevelopmentEnvironmentUsesTheDevelopmentAdapter(t *testing.T) {
	t.Parallel()
	in := newDevelopmentExecutionInputs(t)
	broker := sandboxruntime.NewMemorySecretLeaseBroker(time.Now)
	service, err := openDevelopmentEnvironment(in, broker, executionSandboxes{developmentAdapter: &executionFakeProvider{name: "development"}, developmentMountedID: builtinMountedInstanceID()})
	if err != nil || service == nil {
		t.Fatalf("service = %v, %v", service, err)
	}
	_, err = openDevelopmentEnvironment(in, broker, executionSandboxes{developmentAdapter: executionPlainProvider{}})
	requireExecutionFailure(t, err, 2, "configure development environment service")
	_, err = openDevelopmentEnvironment(in, nil, executionSandboxes{developmentAdapter: &executionFakeProvider{}})
	requireExecutionFailure(t, err, 2, "configure Development Agent CLI provisioner")
}

func TestOpenDevelopmentEnvironmentAcceptsTheRunnerImage(t *testing.T) {
	t.Parallel()
	in := newDevelopmentExecutionInputs(t)
	in.opts.DevelopmentEnvironmentImage = in.opts.RunnerImage
	broker := sandboxruntime.NewMemorySecretLeaseBroker(time.Now)
	service, err := openDevelopmentEnvironment(in, broker, executionSandboxes{developmentAdapter: &executionFakeProvider{name: "development"}, developmentMountedID: builtinMountedInstanceID()})
	if err != nil || service == nil {
		t.Fatalf("service = %v, %v", service, err)
	}
}

func TestDevelopmentEnvironmentConfigCarriesTheMountedCluster(t *testing.T) {
	t.Parallel()
	in := newDevelopmentExecutionInputs(t)
	in.opts.DevelopmentEnvironmentIdleDefault, in.opts.DevelopmentEnvironmentIdleMinimum, in.opts.DevelopmentEnvironmentIdleMaximum = 60, 30, 120
	config := developmentEnvironmentConfig(in, nil, executionSandboxes{developmentMountedID: "cluster-dev"}, nil)
	if config.MountedInstanceID != "cluster-dev" || config.Image != executionTestDevelopmentImage || config.InstallationID != "fusion-local" || config.DefaultIdleTimeoutMinutes != 60 || config.MaximumIdleTimeoutMinutes != 120 {
		t.Fatalf("config = %+v", config)
	}
	if _, err := config.ResolveDevelopment(t.Context(), "ubuntu-24-04", "standard"); err == nil {
		t.Fatal("development catalog resolved without a mounted default cluster")
	}
}

func TestLogManagedServiceHealthRecordsTheEvent(t *testing.T) {
	t.Parallel()
	logs := captureStartupLogs(t)
	logManagedServiceHealth(developmentenvironment.ManagedServiceHealthEvent{EnvironmentID: "env-1", ServiceID: "postgres"})
	if len(logs.records) != 1 || logs.records[0].level != slog.LevelInfo || logs.records[0].attrs[1] != "env-1" || logs.records[0].attrs[3] != "postgres" {
		t.Fatalf("logs = %+v", logs.records)
	}
}
