package sandboxsettings_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
)

type corruptRepository struct{ value sandboxsettings.Catalog }

func (repository *corruptRepository) Get(context.Context) (sandboxsettings.Catalog, error) {
	return repository.value, nil
}

func (repository *corruptRepository) Save(context.Context, sandboxsettings.Catalog, uint64) (sandboxsettings.Catalog, error) {
	return sandboxsettings.Catalog{}, sandboxsettings.ErrRevisionConflict
}

func (repository *corruptRepository) GetWorkspaceOverride(context.Context, string) (sandboxsettings.WorkspaceOverride, error) {
	return sandboxsettings.WorkspaceOverride{}, sandboxsettings.ErrNotFound
}

func (repository *corruptRepository) SaveWorkspaceOverride(context.Context, string, sandboxsettings.Catalog, uint64) (sandboxsettings.WorkspaceOverride, error) {
	return sandboxsettings.WorkspaceOverride{}, sandboxsettings.ErrRevisionConflict
}

func (repository *corruptRepository) ResetWorkspaceOverride(context.Context, string, string, time.Time, uint64) (sandboxsettings.WorkspaceOverride, error) {
	return sandboxsettings.WorkspaceOverride{}, sandboxsettings.ErrRevisionConflict
}

func TestServiceBootstrapsAndCASUpdatesRuntimeProfile(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	defaults := sandboxsettings.DefaultCatalog("registry.example/fusion:v1", "registry.example/development:v1")
	service, err := sandboxsettings.New(t.Context(), repository, defaults)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	initial, err := service.Get(t.Context(), admin, "")
	if err != nil || initial.Revision != 1 || initial.Workflow.MaxRetentionSeconds != sandboxsettings.DefaultRetentionSeconds {
		t.Fatalf("initial = %#v, %v", initial, err)
	}
	request := sandboxsettings.SaveRequest{Catalog: initial, ExpectedRevision: initial.Revision}
	request.Catalog.Workflow.Image = "registry.example/fusion@sha256:" + repeat("a", 64)
	request.Catalog.Workflow.Resources.CPULimitMillis = 4000
	saved, err := service.Save(t.Context(), admin, request)
	if err != nil || saved.Revision != 2 || saved.UpdatedBy != "admin" {
		t.Fatalf("saved = %#v, %v", saved, err)
	}
	if _, err := service.Save(t.Context(), admin, request); !errors.Is(err, sandboxsettings.ErrRevisionConflict) {
		t.Fatalf("stale save error = %v", err)
	}
	if _, err := service.Get(context.Background(), identity.Principal{SubjectID: "member"}, ""); !errors.Is(err, sandboxsettings.ErrForbidden) {
		t.Fatalf("member get error = %v", err)
	}
}

func TestWorkspaceOverrideWritesAreRejectedAndResolveUsesPlatformConfig(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "workspace-admin", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceAdmin}}}
	platformAdmin := identity.Principal{SubjectID: "platform-admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	initial, err := service.Get(t.Context(), admin, "workspace-a")
	if err != nil || initial.Overridden || initial.WorkspaceID != "workspace-a" || initial.Workflow.Image != "registry.example/runner:v1" {
		t.Fatalf("initial workspace catalog = %#v, %v", initial, err)
	}
	request := sandboxsettings.SaveRequest{WorkspaceID: "workspace-a", Catalog: initial, ExpectedRevision: initial.Revision}
	request.Catalog.Workflow.Image = "registry.example/workspace-runner@sha256:" + repeat("a", 64)
	if _, err = service.Save(t.Context(), admin, request); !errors.Is(err, sandboxsettings.ErrWorkspaceOverrideRetired) {
		t.Fatalf("workspace save error = %v", err)
	}
	if _, err = service.Save(t.Context(), platformAdmin, sandboxsettings.SaveRequest{WorkspaceID: "workspace-a", ExpectedRevision: 1, ResetOverride: true}); !errors.Is(err, sandboxsettings.ErrWorkspaceOverrideRetired) {
		t.Fatalf("reset error = %v", err)
	}
	stored := initial
	stored.Workflow.Image = "registry.example/historical-override@sha256:" + repeat("b", 64)
	if _, err = repository.SaveWorkspaceOverride(t.Context(), "workspace-a", stored, 0); err != nil {
		t.Fatal(err)
	}
	effective, err := service.Get(t.Context(), admin, "workspace-a")
	if err != nil || effective.Overridden || effective.Workflow.Image != "registry.example/runner:v1" {
		t.Fatalf("historical override must not affect the effective catalog = %#v, %v", effective, err)
	}
	workflow, err := service.ResolveWorkflow(t.Context(), "workspace-a")
	if err != nil || workflow.RunnerImage != "registry.example/runner:v1" {
		t.Fatalf("workflow = %#v, %v", workflow, err)
	}
	global := initial
	global.Workflow.Image = "registry.example/platform-next@sha256:" + repeat("c", 64)
	global.Workflow.ClusterIDs = []string{"fusion-agent-sandbox-local"}
	global.Workflow.ClusterID = "fusion-agent-sandbox-local"
	global.Agents.Image = "registry.example/agents@sha256:" + repeat("d", 64)
	global.Agents.ClusterIDs = []string{"agents-cluster"}
	global.Agents.ClusterID = "agents-cluster"
	if err := service.SetRuntimeClusters(staticClusters{clusters: []sandboxsettings.RuntimeCluster{usableCluster("fusion-agent-sandbox-local"), usableCluster("agents-cluster")}}); err != nil {
		t.Fatal(err)
	}
	saved, err := service.Save(t.Context(), platformAdmin, sandboxsettings.SaveRequest{Catalog: global, ExpectedRevision: initial.Revision})
	if err != nil {
		t.Fatalf("platform save = %v", err)
	}
	if saved.Workflow.Image != global.Workflow.Image || saved.Agents.Image != global.Agents.Image || saved.Development.Images[0].Image != "registry.example/development:v1" {
		t.Fatalf("saved platform catalog = %#v", saved)
	}
	agents, err := service.ResolveAgents(t.Context(), "workspace-a")
	if err != nil || agents.RunnerImage != global.Agents.Image || agents.ProviderInstanceID != "agents-cluster" || agents.RunnerImage == saved.Workflow.Image {
		t.Fatalf("agents = %#v, %v", agents, err)
	}
	workflow, err = service.ResolveWorkflow(t.Context(), "workspace-b")
	if err != nil || workflow.RunnerImage != global.Workflow.Image || workflow.ProviderInstanceID != "fusion-agent-sandbox-local" {
		t.Fatalf("workflow after platform save = %#v, %v", workflow, err)
	}
}

func TestWorkspaceOverrideRejectsMemberAndForeignWorkspaceAdministrator(t *testing.T) {
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember}}}
	foreignAdmin := identity.Principal{SubjectID: "foreign-admin", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, Memberships: []identity.Membership{{WorkspaceID: "workspace-b", Role: identity.WorkspaceAdmin}}}
	global, err := service.ResolveCatalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, principal := range []identity.Principal{member, foreignAdmin} {
		if _, err := service.Save(t.Context(), principal, sandboxsettings.SaveRequest{WorkspaceID: "workspace-a", Catalog: global, ExpectedRevision: 0}); !errors.Is(err, sandboxsettings.ErrForbidden) {
			t.Fatalf("principal %#v save error = %v", principal, err)
		}
		if _, err := service.Save(t.Context(), principal, sandboxsettings.SaveRequest{WorkspaceID: "workspace-a", ExpectedRevision: 1, ResetOverride: true}); !errors.Is(err, sandboxsettings.ErrForbidden) {
			t.Fatalf("principal %#v reset error = %v", principal, err)
		}
	}
}

func TestValidateRejectsFloatingImageAndInvalidResources(t *testing.T) {
	for _, profile := range []sandboxsettings.Profile{
		sandboxsettings.DefaultProfile("registry.example/fusion:latest"),
		func() sandboxsettings.Profile {
			value := sandboxsettings.DefaultProfile("registry.example/fusion:v1")
			value.CPURequestMillis = value.CPULimitMillis + 1
			return value
		}(),
		func() sandboxsettings.Profile {
			value := sandboxsettings.DefaultProfile("registry.example/fusion:v1")
			value.MaxRetentionSeconds = 30
			return value
		}(),
	} {
		if !errors.Is(sandboxsettings.Validate(profile), sandboxsettings.ErrInvalid) {
			t.Fatalf("profile should be invalid: %#v", profile)
		}
	}
}

func TestCatalogSeparatesDevelopmentWorkflowAndServerlessTemplates(t *testing.T) {
	runnerImage := "registry.example/workflow@sha256:" + repeat("a", 64)
	developmentImage := "registry.example/development@sha256:" + repeat("b", 64)
	catalog := sandboxsettings.DefaultCatalog(runnerImage, developmentImage)
	catalog.Development.Images = append(catalog.Development.Images, sandboxsettings.ImageTemplate{ID: "debian-12", Name: "Debian 12", OperatingSystem: "debian", Image: "registry.example/debian-development@sha256:" + repeat("c", 64)})
	catalog.Serverless.Sizes = append(catalog.Serverless.Sizes, sandboxsettings.ResourceTemplate{ID: "large", Name: "Large", CPURequestMillis: 1000, MemoryRequestMiB: 2048, CPULimitMillis: 2000, MemoryLimitMiB: 4096})

	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), catalog)
	if err != nil {
		t.Fatal(err)
	}
	workflow, err := service.ResolveWorkflow(t.Context(), "")
	if err != nil || workflow.RunnerImage != runnerImage || workflow.CPURequestMillis != sandboxsettings.DefaultCPURequestMillis {
		t.Fatalf("workflow = %#v, %v", workflow, err)
	}
	serverless, err := service.ResolveServerless(t.Context(), "", "large")
	if err != nil || serverless.RunnerImage != runnerImage || serverless.CPURequestMillis != 1000 || serverless.MemoryLimitMiB != 4096 {
		t.Fatalf("serverless = %#v, %v", serverless, err)
	}
	development, err := service.ResolveDevelopment(t.Context(), "debian-12", "enhanced")
	if err != nil || development.Image.OperatingSystem != "debian" || development.Image.Image == workflow.RunnerImage || development.Resources.CPULimitMillis != 4000 {
		t.Fatalf("development = %#v, %v", development, err)
	}
	wantServices := []sandboxsettings.ManagedServiceDefinition{
		{ID: "workspace-api", DisplayName: "Workspace API", Port: 8081, Protocol: "http", Exposure: "internal", HealthProbe: "http", UserVisible: true},
		{ID: "terminal", DisplayName: "Web Terminal", Port: 17681, Protocol: "websocket", Exposure: "internal", HealthProbe: "websocket", UserVisible: true},
	}
	if !reflect.DeepEqual(development.ManagedServices, wantServices) {
		t.Fatalf("managed services = %#v", development.ManagedServices)
	}
}

func TestServiceRejectsCorruptAuthoritativeCatalog(t *testing.T) {
	value := sandboxsettings.DefaultCatalog("registry.example/workflow:v1", "registry.example/development:v1")
	repository := &corruptRepository{value: value}
	if _, err := sandboxsettings.New(t.Context(), repository, value); !errors.Is(err, sandboxsettings.ErrCorruptCatalog) {
		t.Fatalf("New error = %v", err)
	}

	value.Revision, value.UpdatedBy, value.UpdatedAt = 1, "bootstrap", timeNow()
	repository.value = value
	service, err := sandboxsettings.New(t.Context(), repository, value)
	if err != nil {
		t.Fatal(err)
	}
	repository.value.Revision = 0
	if err := service.Ready(t.Context()); !errors.Is(err, sandboxsettings.ErrCorruptCatalog) {
		t.Fatalf("Ready error = %v", err)
	}
}

func TestServiceHydratesManagedServicesForLegacyCatalog(t *testing.T) {
	value := sandboxsettings.DefaultCatalog("registry.example/workflow:v1", "registry.example/development:v1")
	value.Revision, value.UpdatedBy, value.UpdatedAt = 7, "admin", timeNow()
	value.Development.ManagedServices = nil
	repository := &corruptRepository{value: value}
	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/workflow:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	selection, err := service.ResolveDevelopment(t.Context(), "", "")
	if err != nil || len(selection.ManagedServices) != 2 || selection.ManagedServices[0].ID != "workspace-api" {
		t.Fatalf("legacy selection = %#v, %v", selection, err)
	}
}

func TestCatalogJSONKeepsFlatAPIContract(t *testing.T) {
	value := sandboxsettings.DefaultCatalog("registry.example/workflow:v1", "registry.example/development:v1")
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &object); err != nil {
		t.Fatal(err)
	}
	if object["development"] == nil || object["workflow"] == nil || object["serverless"] == nil || object["agents"] == nil {
		t.Fatalf("catalog fields are not flat: %s", encoded)
	}
}

func TestSaveRejectsEmptyAgentsImageWithoutCopyingServerless(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	current, err := service.ResolveCatalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	originalAgents := current.Agents.Image
	cleared := current
	cleared.Agents.Image = "  "
	cleared.Serverless.Image = "registry.example/serverless-next:v2"
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: cleared, ExpectedRevision: current.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("empty agents image error = %v", err)
	}
	stored, err := repository.Get(t.Context())
	if err != nil || stored.Revision != current.Revision || stored.Agents.Image != originalAgents || stored.Serverless.Image == cleared.Serverless.Image {
		t.Fatalf("rejected save changed stored catalog = %#v, %v", stored, err)
	}
}

func TestTasksAndAgentsNewImagesMustBeDigestPinned(t *testing.T) {
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	current, err := service.ResolveCatalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	workflow, err := service.ResolveWorkflow(t.Context(), "")
	agents, agentsErr := service.ResolveAgents(t.Context(), "")
	if err != nil || agentsErr != nil || workflow.RunnerImage != "registry.example/runner:v1" || agents.RunnerImage != "registry.example/runner:v1" {
		t.Fatalf("historical tag remains readable: workflow %#v %v, agents %#v %v", workflow, err, agents, agentsErr)
	}
	taggedWorkflow := current
	taggedWorkflow.Workflow.Image = "registry.example/runner:v2"
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: taggedWorkflow, ExpectedRevision: current.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("new workflow tag error = %v", err)
	}
	taggedAgents := current
	taggedAgents.Agents.Image = "registry.example/agents:v2"
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: taggedAgents, ExpectedRevision: current.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("new agents tag error = %v", err)
	}
	development := current
	development.Development.Images[0].Image = "registry.example/development@sha256:" + repeat("c", 64)
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: development, ExpectedRevision: current.Revision})
	if err != nil || saved.Development.Images[0].Image != "registry.example/development@sha256:"+repeat("c", 64) || saved.Workflow.Image != "registry.example/runner:v1" || saved.Agents.Image != "registry.example/runner:v1" {
		t.Fatalf("bot tag save = %#v, %v", saved, err)
	}
	pinned := saved
	pinned.Workflow.Image = "registry.example/runner@sha256:" + repeat("a", 64)
	pinned.Agents.Image = "registry.example/agents@sha256:" + repeat("b", 64)
	saved, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: pinned, ExpectedRevision: saved.Revision})
	if err != nil || saved.Workflow.Image != pinned.Workflow.Image || saved.Agents.Image != pinned.Agents.Image {
		t.Fatalf("digest save = %#v, %v", saved, err)
	}
	rollback := saved
	rollback.Workflow.Image = "registry.example/runner:v3"
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: rollback, ExpectedRevision: saved.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("digest replaced by tag error = %v", err)
	}
}

func TestNewRuntimeImageMustBeDigestPinned(t *testing.T) {
	tag := "registry.example/tasks:v1"
	digest := "registry.example/tasks@sha256:" + repeat("a", 64)
	if sandboxsettings.PreserveOrPinRuntimeImage("", tag) || !sandboxsettings.PreserveOrPinRuntimeImage("", digest) || !sandboxsettings.PreserveOrPinRuntimeImage(tag, tag) {
		t.Fatal("empty previous image must be replaced by a digest, while an unchanged tag stays")
	}
}

func TestHistoricalDualTagsMigrateOneRuntimeAtATime(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	historical := sandboxsettings.DefaultCatalog("registry.example/tasks:v1", "registry.example/development:v1")
	historical.Agents.Image = "registry.example/agents:v1"
	historical.AgentsSectionPresent = true
	historical.UpdatedBy = "bootstrap"
	historical.UpdatedAt = timeNow()
	if _, err := repository.Save(t.Context(), historical, 0); err != nil {
		t.Fatal(err)
	}
	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/unused:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	current, err := service.ResolveCatalog(t.Context())
	if err != nil || current.Workflow.Image != "registry.example/tasks:v1" || current.Agents.Image != "registry.example/agents:v1" {
		t.Fatalf("historical dual tags = %#v, %v", current, err)
	}
	otherTab := current
	otherTab.Development.Images[0].Image = "registry.example/development@sha256:" + repeat("c", 64)
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: otherTab, ExpectedRevision: current.Revision})
	if err != nil || saved.Development.Images[0].Image != "registry.example/development@sha256:"+repeat("c", 64) || saved.Workflow.Image != "registry.example/tasks:v1" || saved.Agents.Image != "registry.example/agents:v1" {
		t.Fatalf("other tab save = %#v, %v", saved, err)
	}
	tasksOnly := saved
	tasksOnly.Workflow.Image = "registry.example/tasks@sha256:" + repeat("a", 64)
	saved, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: tasksOnly, ExpectedRevision: saved.Revision})
	if err != nil || saved.Workflow.Image != tasksOnly.Workflow.Image || saved.Agents.Image != "registry.example/agents:v1" {
		t.Fatalf("tasks pin = %#v, %v", saved, err)
	}
	workflow, err := service.ResolveWorkflow(t.Context(), "")
	agents, agentsErr := service.ResolveAgents(t.Context(), "")
	if err != nil || agentsErr != nil || workflow.RunnerImage != tasksOnly.Workflow.Image || agents.RunnerImage != "registry.example/agents:v1" {
		t.Fatalf("after tasks pin workflow %#v %v agents %#v %v", workflow, err, agents, agentsErr)
	}
	mixed := saved
	mixed.Workflow.Image = "registry.example/tasks:v2"
	mixed.Agents.Image = "registry.example/agents@sha256:" + repeat("b", 64)
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: mixed, ExpectedRevision: saved.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("replacing the remaining tasks tag error = %v", err)
	}
	stored, err := repository.Get(t.Context())
	if err != nil || stored.Revision != saved.Revision || stored.Workflow.Image != tasksOnly.Workflow.Image || stored.Agents.Image != "registry.example/agents:v1" {
		t.Fatalf("rejected mixed save changed catalog = %#v, %v", stored, err)
	}
	agentsOnly := saved
	agentsOnly.Agents.Image = "registry.example/agents@sha256:" + repeat("b", 64)
	saved, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: agentsOnly, ExpectedRevision: saved.Revision})
	if err != nil || saved.Workflow.Image != tasksOnly.Workflow.Image || saved.Agents.Image != agentsOnly.Agents.Image {
		t.Fatalf("agents pin = %#v, %v", saved, err)
	}
}

func TestHistoricalMissingAgentsSectionMigratesOnceAndStaysIndependent(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	historical := sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1")
	historical.Agents = sandboxsettings.FixedRuntimeTemplate{}
	historical.AgentsSectionPresent = false
	historical.UpdatedBy = "bootstrap"
	historical.UpdatedAt = timeNow()
	if _, err := repository.Save(t.Context(), historical, 0); err != nil {
		t.Fatal(err)
	}
	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/other:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	migrated, err := repository.Get(t.Context())
	if err != nil || !migrated.AgentsSectionPresent || migrated.Revision != 2 || migrated.UpdatedBy != "agents-migration" || migrated.Agents.Image != historical.Serverless.Image || migrated.Agents.Resources.ID != historical.Serverless.DefaultSizeID {
		t.Fatalf("migrated catalog = %#v, %v", migrated, err)
	}
	again, err := service.ResolveCatalog(t.Context())
	if err != nil || again.Revision != migrated.Revision || again.Agents.Image != migrated.Agents.Image {
		t.Fatalf("second read rewrote agents = %#v, %v", again, err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	updated := again
	updated.Serverless.Image = "registry.example/serverless-next:v2"
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: updated, ExpectedRevision: again.Revision})
	if err != nil {
		t.Fatal(err)
	}
	agents, err := service.ResolveAgents(t.Context(), "workspace-a")
	if err != nil || agents.RunnerImage != historical.Serverless.Image || agents.RunnerImage == saved.Serverless.Image {
		t.Fatalf("agents followed serverless = %#v, saved serverless %s, %v", agents, saved.Serverless.Image, err)
	}
	if _, err = service.ResolveCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	final, err := repository.Get(t.Context())
	if err != nil || final.Revision != saved.Revision {
		t.Fatalf("read after serverless save changed revision = %#v, %v", final, err)
	}
}

func TestStoredEmptyAgentsSectionIsCorruptAndNotBackfilled(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	stored := sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1")
	stored.Agents = sandboxsettings.FixedRuntimeTemplate{}
	stored.AgentsSectionPresent = true
	stored.UpdatedBy = "admin"
	stored.UpdatedAt = timeNow()
	if _, err := repository.Save(t.Context(), stored, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1")); !errors.Is(err, sandboxsettings.ErrCorruptCatalog) {
		t.Fatalf("present empty agents error = %v", err)
	}
	current, err := repository.Get(t.Context())
	if err != nil || current.Revision != 1 || current.Agents.Image != "" {
		t.Fatalf("corrupt agents section was rewritten = %#v, %v", current, err)
	}
}

func TestDevelopmentMembershipRequiresPersistentWorkspaceFact(t *testing.T) {
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	current, err := service.ResolveCatalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	claimed := usableCluster("bot-cluster")
	claimed.ProviderID = "fusion-agent-sandbox"
	e2bWorkflow := usableCluster("e2b-workflow")
	if err = service.SetRuntimeClusters(staticClusters{clusters: []sandboxsettings.RuntimeCluster{claimed, e2bWorkflow}}); err != nil {
		t.Fatal(err)
	}
	next := current
	next.Development.ClusterIDs = []string{"bot-cluster"}
	next.Development.ClusterID = "bot-cluster"
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: next, ExpectedRevision: current.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("claimed features and provider id error = %v", err)
	}
	// Task Flow 与 Automations 仅支持标准 e2b，拒绝 fusion-agent-sandbox。
	builtinWorkflow := current
	builtinWorkflow.Workflow.ClusterIDs = []string{"bot-cluster"}
	builtinWorkflow.Workflow.ClusterID = "bot-cluster"
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: builtinWorkflow, ExpectedRevision: current.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("workflow accepted agent-sandbox cluster: %v", err)
	}
	workflow := current
	workflow.Workflow.ClusterIDs = []string{"e2b-workflow"}
	workflow.Workflow.ClusterID = "e2b-workflow"
	savedWorkflow, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: workflow, ExpectedRevision: current.Revision})
	if err != nil || savedWorkflow.Workflow.ClusterID != "e2b-workflow" || savedWorkflow.Development.ClusterID != "" {
		t.Fatalf("workflow membership = %#v, %v", savedWorkflow, err)
	}
	claimed.SupportsPersistentWorkspace = true
	claimed.FeatureNames = append(claimed.FeatureNames, "secret-lease")
	if err = service.SetRuntimeClusters(staticClusters{clusters: []sandboxsettings.RuntimeCluster{claimed, e2bWorkflow}}); err != nil {
		t.Fatal(err)
	}
	development := savedWorkflow
	development.Development.ClusterIDs = []string{"bot-cluster"}
	development.Development.ClusterID = "bot-cluster"
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: development, ExpectedRevision: savedWorkflow.Revision})
	if err != nil || saved.Development.ClusterID != "bot-cluster" {
		t.Fatalf("persistent workspace membership = %#v, %v", saved.Development, err)
	}
}

func TestNewClusterMemberRequiresCatalogAndReadFailureIsNotSuccess(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	current, err := service.ResolveCatalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next := current
	next.Workflow.ClusterIDs = []string{"remote-cluster"}
	next.Workflow.ClusterID = "remote-cluster"
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: next, ExpectedRevision: current.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("unwired catalog error = %v", err)
	}
	readErr := errors.New("catalog unavailable")
	service.SetRuntimeClusters(staticClusters{err: readErr})
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: next, ExpectedRevision: current.Revision}); !errors.Is(err, readErr) {
		t.Fatalf("catalog read error = %v", err)
	}
	stored, err := repository.Get(t.Context())
	if err != nil || stored.Revision != current.Revision || len(stored.Workflow.ClusterIDs) != 0 {
		t.Fatalf("failed membership save persisted = %#v, %v", stored.Workflow, err)
	}
	if err = service.SetRuntimeClusters(staticClusters{clusters: []sandboxsettings.RuntimeCluster{usableCluster("remote-cluster")}}); err != nil {
		t.Fatal(err)
	}
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: next, ExpectedRevision: current.Revision})
	if err != nil || saved.Workflow.ClusterID != "remote-cluster" {
		t.Fatalf("catalog-backed save = %#v, %v", saved.Workflow, err)
	}
	service.SetRuntimeClusters(nil)
	imageOnly := saved
	imageOnly.Workflow.Image = "registry.example/runner-next@sha256:" + repeat("e", 64)
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: imageOnly, ExpectedRevision: saved.Revision}); err != nil {
		t.Fatalf("unchanged membership should save without catalog: %v", err)
	}
}

func TestUnchangedPlanSaveAllowsClusterThatCreationRejects(t *testing.T) {
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	current, err := service.ResolveCatalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	usable := usableCluster("remote-cluster")
	if err = service.SetRuntimeClusters(staticClusters{clusters: []sandboxsettings.RuntimeCluster{usable}}); err != nil {
		t.Fatal(err)
	}
	next := current
	next.Workflow.ClusterIDs = []string{"remote-cluster"}
	next.Workflow.ClusterID = "remote-cluster"
	next.Agents.ClusterIDs = []string{"remote-cluster"}
	next.Agents.ClusterID = "remote-cluster"
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: next, ExpectedRevision: current.Revision})
	if err != nil {
		t.Fatal(err)
	}
	disabled := usable
	disabled.State = "disabled"
	if err = service.SetRuntimeClusters(staticClusters{clusters: []sandboxsettings.RuntimeCluster{disabled}}); err != nil {
		t.Fatal(err)
	}
	imageOnly := saved
	imageOnly.Workflow.Image = "registry.example/runner-later@sha256:" + repeat("f", 64)
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: imageOnly, ExpectedRevision: saved.Revision}); err != nil {
		t.Fatalf("unchanged membership should save after the cluster is disabled: %v", err)
	}
	if err = service.RequireRunnableTaskCluster(t.Context(), "remote-cluster"); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("creation guard error = %v", err)
	}
}

func TestMountedClustersInitializeEmptyBindingsOnce(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	current, err := repository.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	current.Workflow.ClusterIDs = []string{"existing-workflow"}
	current.Workflow.ClusterID = "existing-workflow"
	if _, err = repository.Save(t.Context(), current, current.Revision); err != nil {
		t.Fatal(err)
	}
	unchanged, err := service.MaterializeMountedClusters(t.Context(), sandboxsettings.MountedClusterSeed{})
	if err != nil || unchanged.ClusterBootstrap != nil || unchanged.Revision != current.Revision+1 {
		t.Fatalf("empty seed wrote a bootstrap marker: %#v, %v", unchanged.ClusterBootstrap, err)
	}
	seeded, err := service.MaterializeMountedClusters(t.Context(), sandboxsettings.MountedClusterSeed{Development: "fusion-agent-sandbox-local", Workflow: "e2b-local", Agents: "e2b-local"})
	if err != nil || seeded.UpdatedBy != "mounted-cluster-migration" || seeded.Development.ClusterID != "fusion-agent-sandbox-local" || seeded.Workflow.ClusterID != "existing-workflow" || seeded.Agents.ClusterID != "e2b-local" {
		t.Fatalf("seed = %#v, %v", seeded, err)
	}
	again, err := service.MaterializeMountedClusters(t.Context(), sandboxsettings.MountedClusterSeed{Development: "other-cluster", Workflow: "other-cluster", Agents: "other-cluster"})
	if err != nil || again.Revision != seeded.Revision || again.Development.ClusterID != "fusion-agent-sandbox-local" {
		t.Fatalf("second seed changed bindings: %#v, %v", again, err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	cleared := again
	cleared.ClusterBootstrap = nil
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: cleared, ExpectedRevision: again.Revision})
	if err != nil || saved.ClusterBootstrap == nil || saved.Development.ClusterID != "fusion-agent-sandbox-local" {
		t.Fatalf("save cleared bootstrap = %#v, %v", saved.ClusterBootstrap, err)
	}
}

func TestMountedClustersRetireBuiltinTaskAndAgentsBindings(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	legacySeed := sandboxsettings.MountedClusterSeed{
		Development: sandboxsettings.RetiredTaskBuiltinClusterID,
		Workflow:    sandboxsettings.RetiredTaskBuiltinClusterID,
		Agents:      sandboxsettings.RetiredTaskBuiltinClusterID,
	}
	seeded, err := service.MaterializeMountedClusters(t.Context(), legacySeed)
	if err != nil || seeded.Workflow.ClusterID != sandboxsettings.RetiredTaskBuiltinClusterID || seeded.Agents.ClusterID != sandboxsettings.RetiredTaskBuiltinClusterID {
		t.Fatalf("legacy seed = %#v, %v", seeded, err)
	}
	// 管理员在存量目录里还保留了自定义 E2B 集群时，迁移只摘除 fusion-agent-sandbox-local，并保留其它 E2B 成员。
	seeded.Agents.ClusterIDs = []string{sandboxsettings.RetiredTaskBuiltinClusterID, "e2b-custom-pool"}
	savedLegacy, err := repository.Save(t.Context(), seeded, seeded.Revision)
	if err != nil {
		t.Fatal(err)
	}

	migrated, err := service.MaterializeMountedClusters(t.Context(), sandboxsettings.MountedClusterSeed{
		Development: sandboxsettings.RetiredTaskBuiltinClusterID,
		Workflow:    "e2b-task-pool",
		Agents:      "e2b-automation-pool",
	})
	if err != nil {
		t.Fatalf("migrate retired bindings: %v", err)
	}
	if migrated.UpdatedBy != "mounted-cluster-migration" || migrated.Revision != savedLegacy.Revision+1 {
		t.Fatalf("migrated metadata = %s rev=%d, want rev=%d", migrated.UpdatedBy, migrated.Revision, savedLegacy.Revision+1)
	}
	if migrated.Development.ClusterID != sandboxsettings.RetiredTaskBuiltinClusterID {
		t.Fatalf("development cluster changed = %#v", migrated.Development)
	}
	if migrated.Workflow.ClusterID != "e2b-task-pool" || !reflect.DeepEqual(migrated.Workflow.ClusterIDs, []string{"e2b-task-pool"}) {
		t.Fatalf("migrated workflow = %#v", migrated.Workflow)
	}
	if migrated.Agents.ClusterID != "e2b-automation-pool" || !reflect.DeepEqual(migrated.Agents.ClusterIDs, []string{"e2b-custom-pool", "e2b-automation-pool"}) {
		t.Fatalf("migrated agents = %#v", migrated.Agents)
	}
	if migrated.ClusterBootstrap.Workflow != "e2b-task-pool" || migrated.ClusterBootstrap.Agents != "e2b-automation-pool" {
		t.Fatalf("migrated bootstrap = %#v", migrated.ClusterBootstrap)
	}

	// 二次调用完全幂等，不修改配置或递增 revision。
	again, err := service.MaterializeMountedClusters(t.Context(), sandboxsettings.MountedClusterSeed{
		Development: sandboxsettings.RetiredTaskBuiltinClusterID,
		Workflow:    "e2b-other-pool",
		Agents:      "e2b-other-pool",
	})
	if err != nil || again.Revision != migrated.Revision || again.Workflow.ClusterID != "e2b-task-pool" {
		t.Fatalf("idempotent re-run changed catalog = %#v, %v", again, err)
	}
}

func TestE2BClusterAllowsTaskAndAgentsWithoutSecretLeaseAndRejectsDevelopment(t *testing.T) {
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	e2bCluster := sandboxsettings.RuntimeCluster{
		ID:               "e2b-task-pool",
		ProviderID:       "e2b",
		State:            "enabled",
		Capacity:         "available",
		ProtocolVersions: []string{"fusion.provider/v1"},
		FeatureNames:     []string{"bootstrap", "lifecycle", "runner-access"},
		ArtifactKinds:    []string{"oci-image"},
	}
	missingRunnerAccess := e2bCluster
	missingRunnerAccess.ID = "e2b-missing-feature"
	missingRunnerAccess.FeatureNames = []string{"bootstrap", "lifecycle"}
	nonE2BMissingLease := sandboxsettings.RuntimeCluster{
		ID:               "agent-sandbox-missing-lease",
		ProviderID:       "fusion-agent-sandbox",
		State:            "enabled",
		Capacity:         "available",
		ProtocolVersions: []string{"fusion.provider/v1"},
		FeatureNames:     []string{"bootstrap", "lifecycle", "runner-access"},
		ArtifactKinds:    []string{"oci-image"},
	}
	if err = service.SetRuntimeClusters(staticClusters{clusters: []sandboxsettings.RuntimeCluster{e2bCluster, missingRunnerAccess, nonE2BMissingLease}}); err != nil {
		t.Fatal(err)
	}
	if sandboxsettings.TaskClusterBlocked(e2bCluster) {
		t.Fatalf("expected standard e2b cluster without secret-lease to be runnable")
	}
	if err = service.RequireRunnableTaskCluster(t.Context(), e2bCluster.ID); err != nil {
		t.Fatalf("RequireRunnableTaskCluster(e2b) = %v, want nil", err)
	}
	if err = service.RequireRunnableDevelopmentCluster(t.Context(), e2bCluster.ID); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("RequireRunnableDevelopmentCluster(e2b) = %v, want ErrInvalid", err)
	}
	for _, blocked := range []sandboxsettings.RuntimeCluster{missingRunnerAccess, nonE2BMissingLease} {
		if !sandboxsettings.TaskClusterBlocked(blocked) {
			t.Fatalf("expected %s to be blocked", blocked.ID)
		}
		if err = service.RequireRunnableTaskCluster(t.Context(), blocked.ID); !errors.Is(err, sandboxsettings.ErrInvalid) {
			t.Fatalf("RequireRunnableTaskCluster(%s) = %v, want ErrInvalid", blocked.ID, err)
		}
	}

	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	current, err := service.ResolveCatalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next := current
	next.Workflow.ClusterIDs = []string{e2bCluster.ID}
	next.Workflow.ClusterID = e2bCluster.ID
	next.Agents.ClusterIDs = []string{e2bCluster.ID}
	next.Agents.ClusterID = e2bCluster.ID
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: next, ExpectedRevision: current.Revision})
	if err != nil || saved.Workflow.ClusterID != e2bCluster.ID || saved.Agents.ClusterID != e2bCluster.ID {
		t.Fatalf("Save with e2b cluster = %#v, %v", saved, err)
	}
	for _, state := range []string{"draining", "disabled"} {
		blocked := e2bCluster
		blocked.State = state
		if !sandboxsettings.TaskClusterBlocked(blocked) {
			t.Fatalf("expected e2b state %s to be blocked", state)
		}
	}
	exhausted := e2bCluster
	exhausted.Capacity = "exhausted"
	if !sandboxsettings.TaskClusterBlocked(exhausted) {
		t.Fatalf("expected exhausted e2b cluster to be blocked")
	}
}

func TestAgentsSectionPresenceReadsJSONKey(t *testing.T) {
	if sandboxsettings.AgentsSectionPresent([]byte(`{"development":{},"workflow":{},"serverless":{}}`)) {
		t.Fatal("historical JSON without agents was treated as present")
	}
	if !sandboxsettings.AgentsSectionPresent([]byte(`{"agents":{"image":""}}`)) {
		t.Fatal("empty agents section was treated as missing")
	}
	if sandboxsettings.AgentsSectionPresent([]byte(`{`)) {
		t.Fatal("invalid JSON was treated as an agents section")
	}
}

type staticClusters struct {
	clusters []sandboxsettings.RuntimeCluster
	err      error
}

func (catalog staticClusters) ListRuntimeClusters(context.Context) ([]sandboxsettings.RuntimeCluster, error) {
	if catalog.err != nil {
		return nil, catalog.err
	}
	return append([]sandboxsettings.RuntimeCluster(nil), catalog.clusters...), nil
}

func usableCluster(id string) sandboxsettings.RuntimeCluster {
	return sandboxsettings.RuntimeCluster{ID: id, ProviderID: "e2b", State: "enabled", Capacity: "available", ProtocolVersions: []string{"fusion.provider/v1"}, FeatureNames: []string{"bootstrap", "lifecycle", "runner-access"}, ArtifactKinds: []string{"oci-image"}}
}

func timeNow() time.Time { return time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC) }

func repeat(value string, count int) string {
	result := ""
	for range count {
		result += value
	}
	return result
}
