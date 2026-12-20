package application

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

const (
	upgradeTestOwner       = "11111111-1111-4111-8111-111111111111"
	upgradeTestOther       = "22222222-2222-4222-8222-222222222222"
	upgradeTestEnvironment = "33333333-3333-4333-8333-333333333333"
)

const upgradeTestOldImage = "registry.example/fusion/dev@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

// seedUpgradeDatabase 用一次正常装配迁移测试库，并为 owner 写入一个已停止、使用旧镜像的个人开发环境。
func seedUpgradeDatabase(t *testing.T, owner string) {
	t.Helper()
	setSmokeEnvironment(t)
	life := newLifecycle()
	defer life.Close()
	calls := 0
	rt, err := assembleRuntime(life, smokeOptions(t), sandboxProviderModes{task: "e2b", development: "agent-sandbox"}, false, fakeAgentSandboxFactory(t, &calls, nil))
	if err != nil {
		t.Fatalf("migrate runtime: %v", err)
	}
	t.Cleanup(rt.execution.remoteManager.Close)
	if _, err = rt.foundation.stores.postgresPool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Upgrade owner','active','fixture',now(),now())`, owner, owner+"@example.test"); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	now := time.Now().UTC()
	_, err = rt.foundation.stores.developmentEnvironmentRepository.CreatePersonalEnvironment(t.Context(), developmentenvironment.PersonalEnvironment{
		ID: upgradeTestEnvironment, UserID: owner, Handle: "alice", Name: "Alice", Size: "standard", Image: upgradeTestOldImage, ImageTemplateID: "ubuntu-24-04",
		OperatingSystem: "ubuntu", CPUMillis: 2000, MemoryMiB: 4096, RuntimeRevision: "1", TemplateRef: "development-environment/ubuntu-24-04/standard@1",
		ManagedServicesJSON: json.RawMessage("[]"), AgentCLIPlanJSON: json.RawMessage("null"), AgentCLIStatusesJSON: json.RawMessage("null"),
		WorkspaceReference: "home-alice", WorkspaceIdentity: "pvc-uid", WorkspaceSizeGiB: 10, StorageProfile: "standard",
		DesiredState: developmentenvironment.DesiredStopped, ObservedState: developmentenvironment.StatusStopped, LastActivityAt: now,
		BackupStatus: "none", LegacyMigrationStatus: developmentenvironment.LegacyMigrationNotApplicable, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("seed personal environment: %v", err)
	}
}

func upgradeTestOptions(t *testing.T, owner, stage string) Options {
	opts := *smokeOptions(t)
	opts.UpgradeDevelopmentEnvironmentUser, opts.UpgradeDevelopmentEnvironmentStage = owner, stage
	return opts
}

func TestUpgradeDevelopmentEnvironmentPrintsThePlan(t *testing.T) {
	seedUpgradeDatabase(t, upgradeTestOwner)
	var out bytes.Buffer
	calls := 0
	if err := upgradeDevelopmentEnvironment(upgradeTestOptions(t, " "+upgradeTestOwner+" ", "plan"), fakeAgentSandboxFactory(t, &calls, nil), &out); err != nil {
		t.Fatalf("upgrade plan: %v", err)
	}
	if calls != 1 {
		t.Fatalf("Agent Sandbox factory calls = %d, want 1", calls)
	}
	var plan developmentenvironment.RuntimeUpgradePlan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("output %q: %v", out.String(), err)
	}
	if plan.EnvironmentID != upgradeTestEnvironment || plan.CurrentImage != upgradeTestOldImage || plan.TargetImage != executionTestDevelopmentImage || !plan.UpgradeAvailable || plan.RequiresStop || plan.UpgradeInProgress {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestUpgradeDevelopmentEnvironmentReportsFailures(t *testing.T) {
	seedUpgradeDatabase(t, upgradeTestOwner)
	var out bytes.Buffer
	calls := 0
	err := upgradeDevelopmentEnvironment(upgradeTestOptions(t, upgradeTestOther, "plan"), fakeAgentSandboxFactory(t, &calls, nil), &out)
	var startup StartupError
	if !errors.As(err, &startup) || startup != 1 || out.Len() != 0 {
		t.Fatalf("missing environment: err = %v, output = %q", err, out.String())
	}
	err = upgradeDevelopmentEnvironment(upgradeTestOptions(t, upgradeTestOwner, "plan"), fakeAgentSandboxFactory(t, &calls, errors.New("no service account")), &out)
	if !errors.As(err, &startup) || startup != 2 || out.Len() != 0 {
		t.Fatalf("factory failure: err = %v, output = %q", err, out.String())
	}
	for _, retired := range []string{"agent-sandbox", "kubernetes"} {
		opts := upgradeTestOptions(t, upgradeTestOwner, "plan")
		opts.TaskSandboxProvider = retired
		calls = 0
		err = upgradeDevelopmentEnvironment(opts, fakeAgentSandboxFactory(t, &calls, nil), &out)
		if err == nil || errors.As(err, &startup) || calls != 0 || out.Len() != 0 {
			t.Fatalf("retired provider %q: err = %v, calls = %d, output = %q", retired, err, calls, out.String())
		}
	}
}
