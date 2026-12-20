package application

import (
	"context"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/jackc/pgx/v5/pgxpool"
)

type idleAgentRuntime struct{}

func (idleAgentRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return agentruntime.RuntimeResult{}, errPlanningFixture
}

func validPlanningDependencies(t *testing.T, pool *pgxpool.Pool) planningDependencies {
	t.Helper()
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), &capabilityregistry.S3BlobStore{})
	if err != nil {
		t.Fatal(err)
	}
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	models, err := workspaceagent.NewPlatformModelResolver(fakePlanningGateway{})
	if err != nil {
		t.Fatal(err)
	}
	return planningDependencies{
		postgresPool: pool, capabilityRegistry: registry, marketplaceAssets: assets, workspaceAgentModels: models,
		workspaceAgentRuntime: idleAgentRuntime{}, workflowMemory: &fakeWorkflowMemory{}, otel: &observability.OTelRuntime{},
	}
}

func assertPlanningServices(t *testing.T, services planningServices) {
	t.Helper()
	if services.StageRegistry == nil || services.FlowRegistry == nil || services.PlanningRepository == nil || services.GeneratedPromotion == nil || services.FlowDesign == nil || services.FlowDesignRuntime == nil {
		t.Fatalf("planning services = %#v", services)
	}
	if services.ValidateFlowInputs == nil || services.PlanFlow == nil || services.ResolvePersonalMemory == nil || services.ResolveProjectMemory == nil {
		t.Fatal("planning callbacks are missing")
	}
}

func TestBuildPlanningMigratesWorkflowRegistries(t *testing.T) {
	t.Parallel()
	pool := lazyPool(t, pgtest.Isolated(t))
	deps := validPlanningDependencies(t, pool)
	deps.plannerCandidateTools = true
	services, err := buildPlanning(false, deps)
	if err != nil {
		t.Fatal(err)
	}
	assertPlanningServices(t, services)
	for _, table := range []string{"workflow_stage_definitions", "workflow_flow_definitions"} {
		var exists bool
		if err = pool.QueryRow(t.Context(), `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil || !exists {
			t.Fatalf("table %s exists = %v, error %v", table, exists, err)
		}
	}
	if err = services.ValidateFlowInputs(t.Context(), planningRequest("intelligent")); err != nil {
		t.Fatalf("validate intelligent Flow inputs: %v", err)
	}
}

func TestBuildPlanningUpgradeSkipsMigration(t *testing.T) {
	t.Parallel()
	services, err := buildPlanning(true, validPlanningDependencies(t, lazyPool(t, "postgres://fusion@127.0.0.1:1/unreachable")))
	if err != nil {
		t.Fatal(err)
	}
	assertPlanningServices(t, services)
}

func TestBuildPlanningReportsTheFailingStep(t *testing.T) {
	t.Parallel()
	unreachable := lazyPool(t, "postgres://fusion@127.0.0.1:1/unreachable")
	for _, test := range []struct {
		name    string
		upgrade bool
		mutate  func(*planningDependencies)
		message string
	}{
		{"worknode registry", true, func(d *planningDependencies) { d.postgresPool = nil }, "configure PostgreSQL WorkNode registry"},
		{"worknode migration", false, func(*planningDependencies) {}, "migrate PostgreSQL WorkNode registry"},
		{"planner agent", true, func(d *planningDependencies) { d.workspaceAgentRuntime = nil }, "configure intelligent Flow Planner Agent"},
	} {
		t.Run(test.name, func(t *testing.T) {
			deps := validPlanningDependencies(t, unreachable)
			test.mutate(&deps)
			_, err := buildPlanning(test.upgrade, deps)
			assertStartupFailure(t, err, 1, test.message)
		})
	}
}
