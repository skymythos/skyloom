package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type employeeProfileFixture struct {
	pool      *pgxpool.Pool
	automatic *roleAutoRuntime
	directory *employee.Service
	principal identity.Principal
	request   employee.HireRequest
	readiness employeeReadinessResolver
	assets    *employeeAssetsFixture
	roles     *employeeRolesFixture
	caps      *employeeProfileCapabilities
	runtime   *employee.Readiness
}

// 发布查询不更新计数器，允许首用并发测试检查真实 Profile CAS。
type employeeProfilePublished struct {
	profilePreparer
	directory *employee.Service
}

func (r *employeeProfilePublished) PublishedManagedRelease(ctx context.Context, principal identity.Principal, ws, id, snapshot string) (collaboration.AgentLock, error) {
	value, err := r.directory.Snapshot(ctx, principal, id, employee.ExecutionScope{WorkspaceID: ws})
	if err != nil {
		return collaboration.AgentLock{}, err
	}
	lock := employeeRuntimeLock(value, ws)
	if lock.ReleaseID != snapshot {
		return collaboration.AgentLock{}, collaboration.ErrConflict
	}
	return lock, nil
}

type employeeProfileCapabilities struct {
	refs  []assetlibrary.ManagedCapabilityReference
	scope capabilityregistry.Scope
}

func (c *employeeProfileCapabilities) Resolve(_ context.Context, _ identity.Principal, request capabilityregistry.ResolveRequest) (capabilityregistry.ResolveResult, error) {
	result := capabilityregistry.ResolveResult{}
	for _, requested := range request.References {
		found := false
		for _, ref := range c.refs {
			if ref.Kind == string(requested.Kind) && ref.Name == requested.Name && ref.Version == requested.Version {
				result.Locks = append(result.Locks, capabilityregistry.CapabilityLock{Kind: requested.Kind, Name: ref.Name, Version: ref.Version, SHA256: strings.TrimPrefix(ref.Digest, "sha256:"), Scope: c.scope})
				found = true
				break
			}
		}
		if !found {
			return capabilityregistry.ResolveResult{}, capabilityregistry.ErrNotFound
		}
	}
	return result, nil
}

func (c *employeeProfileCapabilities) List(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
	var result []capabilityregistry.Capability
	for _, ref := range c.refs {
		if ref.Kind == "mcp" {
			result = append(result, capabilityregistry.Capability{Kind: capabilityregistry.KindMCP, Name: ref.Name, Scope: c.scope, Releases: []capabilityregistry.Release{{Version: ref.Version, SHA256: strings.TrimPrefix(ref.Digest, "sha256:"), Manifest: capabilityregistry.Manifest{Raw: "spec:\n  type: remote\n"}}}})
		}
	}
	return result, nil
}

func newEmployeeProfileFixture(t *testing.T) employeeProfileFixture {
	t.Helper()
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, employee.SchemaSQL); err != nil {
		t.Fatal(err)
	}
	p := profilePrincipal("alice")
	p.WorkspaceIDs = append(p.WorkspaceIDs, "ws-next")
	ref := employee.ExecutionReference{AssetID: "role", ReleaseID: "release", Version: "1.0.0", Digest: "digest"}
	lock := collaboration.AgentLock{AssetID: ref.AssetID, ReleaseID: ref.ReleaseID, ReleaseVersion: ref.Version, ReleaseDigest: ref.Digest, DisplayName: "开发工程师", ManagedRole: &assetlibrary.ManagedRoleSpec{AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Name: "开发工程师", Version: "1.0.0", Instructions: "实现并验证"}}
	assets := &employeeAssetsFixture{asset: assetlibrary.Asset{ID: ref.AssetID, Kind: assetlibrary.KindAgent, Status: assetlibrary.StatusActive, AuthorUserID: "alice", LatestVersion: "1.0.0", Releases: []assetlibrary.Release{{ID: ref.ReleaseID, AssetID: ref.AssetID, Version: ref.Version, Digest: ref.Digest, Scope: assetlibrary.ScopePublic, Content: json.RawMessage(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"开发工程师","description":"开发","version":"1.0.0","instructions":"实现并验证"}`)}}}}
	roleAccess := &employeeRolesFixture{lock: lock}
	roles := employeeRoleResolver{assets: assets, roles: roleAccess}
	authority := roleAutoAuthority{principals: profilePrincipals{byID: map[string]identity.Principal{p.SubjectID: p}}, users: &autoUsers{user: identity.User{Status: identity.UserActive}}, roles: ownerTarget{lock: lock}, scopes: ownerScope{}, chat: profileChat{}, now: repo.Now}
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: authority, Targets: authority, Checker: authority, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "employee-profile-test"})
	if err != nil {
		t.Fatal(err)
	}
	published := &employeeProfilePublished{profilePreparer: profilePreparer{ensurePreparer: &ensurePreparer{lock: lock}}}
	automatic := &roleAutoRuntime{repo: repo, service: service, authority: authority, roles: published, control: roleAutoExecution{connectors: &capabilityConnectors{}}}
	caps := &employeeProfileCapabilities{scope: capabilityregistry.ScopePublic}
	runtime := &employee.Readiness{State: employee.Ready, Reasons: []string{}}
	readiness := employeeReadinessResolver{current: func() *roleAutoRuntime { return automatic }, capabilities: managedRoleCapabilities{registry: caps}, execution: func(context.Context, identity.Principal, employee.Instance, employee.ExecutionScope) (employee.Readiness, error) {
		return *runtime, nil
	}}
	directory := employee.New(employee.Config{Store: employee.NewPostgresStore(pool), Roles: roles, Readiness: readiness, Preparer: employeeProfilePreparer{current: func() *roleAutoRuntime { return automatic }, readiness: readiness}})
	automatic.employees = directory
	published.directory = directory
	return employeeProfileFixture{pool: pool, automatic: automatic, directory: directory, principal: p, readiness: readiness, assets: assets, roles: roleAccess, caps: caps, runtime: runtime, request: employee.HireRequest{TemplateID: ref.AssetID, ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws"}}}
}

func TestPostgresEmployeeCopiesTemplateAndPreparesCurrentConfiguration(t *testing.T) {
	t.Parallel()
	f := newEmployeeProfileFixture(t)
	hired, err := f.directory.Hire(t.Context(), f.principal, "hire", f.request)
	if err != nil || hired.Configuration == nil || hired.CanTrain || !hired.ReadOnly {
		t.Fatalf("hire: %#v %v", hired, err)
	}
	f.roles.lock.ManagedRole.Instructions = "changed template"
	saved, err := f.directory.Definition(t.Context(), f.principal, hired.EmployeeID, f.request.ExecutionScope)
	if err != nil || saved.Configuration.Instructions != "实现并验证" {
		t.Fatalf("independent configuration: %#v %v", saved, err)
	}
	ready, err := f.directory.PrepareExecution(t.Context(), f.principal, hired.EmployeeID, f.request.ExecutionScope)
	if err != nil || ready.Readiness.State != employee.Ready {
		t.Fatalf("prepare: %#v %v", ready, err)
	}
	profile, err := f.automatic.repo.ResolveRoleProfile(t.Context(), collaborationrun.ProfileQuery{EmployeeID: hired.EmployeeID, OwnerUserID: f.principal.SubjectID, WorkspaceID: "ws", AgentID: hired.EmployeeID})
	if err != nil || profile.Profile.ReleaseID != hired.ExecutionReference().ReleaseID {
		t.Fatalf("execution snapshot: %#v %v", profile, err)
	}
	config := *hired.Configuration
	config.Instructions = "updated employee prompt"
	if _, err = f.directory.Save(t.Context(), f.principal, "edit", employee.SaveRequest{EmployeeID: hired.EmployeeID, ExpectedRevision: hired.Revision, DisplayName: hired.DisplayName, Configuration: config, ExecutionScope: f.request.ExecutionScope}); !errors.Is(err, employee.ErrReadOnly) {
		t.Fatalf("direct hire edit = %v", err)
	}
}

func TestPostgresEmployeeConfigurationRejectsOtherOwnerAndStoppedEmployee(t *testing.T) {
	t.Parallel()
	f := newEmployeeProfileFixture(t)
	hired, err := f.directory.Hire(t.Context(), f.principal, "hire", f.request)
	if err != nil {
		t.Fatal(err)
	}
	other := profilePrincipal("bob")
	if _, err := f.directory.Snapshot(t.Context(), other, hired.EmployeeID, f.request.ExecutionScope); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("other owner: %v", err)
	}
	if _, err := f.directory.Retire(t.Context(), f.principal, "stop", employee.LifecycleRequest{EmployeeID: hired.EmployeeID, ExpectedRevision: hired.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.directory.Snapshot(t.Context(), f.principal, hired.EmployeeID, f.request.ExecutionScope); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("stopped employee: %v", err)
	}
}
