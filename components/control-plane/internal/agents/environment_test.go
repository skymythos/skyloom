package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type fakeEnvironments struct {
	environment environmentconfig.Environment
	values      map[string]string
	rendered    json.RawMessage
	readErr     error
	useErr      error
	uses        []string
	missing     []string
	previews    []environmentconfig.ResolveRequest
}

func (f *fakeEnvironments) ResolveEnvironmentCapabilities(_ context.Context, _ iam.Principal, id string) (environmentconfig.Environment, error) {
	if f.readErr != nil {
		return environmentconfig.Environment{}, f.readErr
	}
	if id != f.environment.ID {
		return environmentconfig.Environment{}, environmentconfig.ErrNotFound
	}
	return f.environment, nil
}
func (f *fakeEnvironments) ResolveEnvironmentValues(_ context.Context, _ iam.Principal, id string, keys []string) (map[string]string, []string, error) {
	if f.readErr != nil {
		return nil, nil, f.readErr
	}
	if id != f.environment.ID {
		return nil, nil, environmentconfig.ErrNotFound
	}
	values := map[string]string{}
	missing := []string{}
	for _, key := range keys {
		if value, ok := f.values[key]; ok {
			values[key] = value
			continue
		}
		missing = append(missing, key)
	}
	return values, missing, nil
}
func (f *fakeEnvironments) ResolveRuntime(_ context.Context, _ iam.Principal, _, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	f.uses = append(f.uses, useID)
	if f.useErr != nil {
		return artifactruntime.Payload{}, f.useErr
	}
	return artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: selection.Artifacts[0], Content: f.rendered}}}, nil
}

func (f *fakeEnvironments) Preview(_ context.Context, _ iam.Principal, request environmentconfig.ResolveRequest) (environmentconfig.Preview, error) {
	f.previews = append(f.previews, request)
	return environmentconfig.Preview{Ready: len(f.missing) == 0, MissingKeys: f.missing}, f.readErr
}

type fixtureCatalog []environmentconfig.Capability

func (f fixtureCatalog) ResolveCapability(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (ResolvedCapability, error) {
	for _, capability := range f {
		if capability.Ref == ref.String() {
			return ResolvedCapability{Ref: ref, Name: capability.Name, Digest: capability.Digest, Platform: capability.Platform}, nil
		}
	}
	return ResolvedCapability{}, environmentconfig.ErrNotFound
}

// 测试用的 Marketplace 能力引用。
const (
	testSkill = "skill/0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e@1.0.0"
	testCLI   = "cli/1c7a3d2f-8b5e-4d2c-8a4f-3e6b7c8d9e0f@2.0.0"
	testMCP   = "mcp/2d8b4e3a-9c6f-4e3d-9b5a-4f7c8d9e0a1b@0.4.1"
)

var (
	digestA = strings.Repeat("a", 64)
	digestB = strings.Repeat("b", 64)
	digestC = strings.Repeat("c", 64)
)

// environment is a Workspace-owned Environment of Workspace "w": that is the
// ordinary case since Environments belong to a Workspace. A legacy platform
// Environment (empty WorkspaceID) is a separate, more restricted case and is
// built explicitly by the tests that cover it.
func environment() environmentconfig.Environment {
	return environmentconfig.Environment{ID: "env-a", WorkspaceID: "w", Revision: 7, Capabilities: []environmentconfig.Capability{
		{Kind: "skill", Name: "notes", Ref: testSkill, Digest: digestA, WorkspaceID: "w"},
		{Kind: "mcp", Name: "tickets", Ref: testMCP, Digest: digestB},
		{Kind: "cli", Name: "count", Ref: testCLI, Digest: digestC, Platform: "linux/arm64", WorkspaceID: "w"},
	}}
}

// fixtureLocks 返回定义中全部能力引用的锁，名称和摘要与 environment() 一致。
func fixtureLocks(def automation.Definition) []automation.Capability {
	known := map[string]automation.Capability{}
	for _, capability := range environment().Capabilities {
		known[capability.Ref] = automation.Capability{Kind: capability.Kind, Ref: capability.Ref, SHA256: capability.Digest, Name: capability.Name}
	}
	locks, seen := []automation.Capability{}, map[string]bool{}
	for _, node := range def.Graph.WorkNodes {
		for _, raw := range node.Capabilities {
			if !seen[raw] {
				seen[raw] = true
				locks = append(locks, known[raw])
			}
		}
	}
	return locks
}

// environmentDefinition 返回单节点定义。selects 为真时节点选择环境的 Skill 和 MCP；
// key 不为空时节点读取这个环境值。
func environmentDefinition(selects bool, key string) automation.Definition {
	def := definition()
	node := def.Graph.WorkNodes[0]
	if selects {
		node.Capabilities = []string{testSkill, testMCP}
	}
	if key != "" {
		node.Environment = []automation.EnvironmentVariable{{Name: "TICKET_TOKEN", ValueFromEnvironment: key}}
	}
	def.Graph.WorkNodes[0] = node
	def.Revision = 1
	return fixtureHubDefinition(def)
}

// fakeDownloads 记录每次签发的 Run 和摘要。
type fakeDownloads struct {
	runs    []string
	digests [][]string
	err     error
}

func (f *fakeDownloads) SignDownloads(runID string, digests []string) (*automation.CapabilityDownloads, error) {
	f.runs = append(f.runs, runID)
	f.digests = append(f.digests, digests)
	if f.err != nil {
		return nil, f.err
	}
	return &automation.CapabilityDownloads{BaseURL: "http://cp/internal/capabilities", Token: "download-token-" + runID}, nil
}

func environmentService(t *testing.T, def automation.Definition, environments *fakeEnvironments, worker Worker) (*Service, *memoryStore) {
	t.Helper()
	def = fixtureHubDefinition(def)
	store := &memoryStore{}
	frozen, err := automation.Freeze(def, fixtureLocks(def))
	if err != nil {
		t.Fatal(err)
	}
	store.definition, store.revision = def, frozen
	catalog := environment().Capabilities
	if environments != nil && len(environments.environment.Capabilities) > 0 {
		catalog = environments.environment.Capabilities
	}
	service := &Service{Capabilities: fixtureCatalog(catalog), Gate: fixtureGate(), Agents: fixtureHubAgents{}, Store: store, Workers: worker, Environments: environments, Downloads: &fakeDownloads{}, Credentials: newFakeCredentials(),
		Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
			return nil, nil
		},
		Principals: func(_ context.Context, subject string) (iam.Principal, error) {
			if subject != "member" {
				return iam.Principal{}, iam.ErrAuthenticationFailed
			}
			return principal(iam.WorkspaceMember), nil
		}}
	return service, store
}

func TestRunAdmissionRefusesNodesWithoutAnEnvironment(t *testing.T) {
	for name, def := range map[string]automation.Definition{"inherit": environmentDefinition(true, ""), "value": environmentDefinition(false, "TICKET_TOKEN")} {
		t.Run(name, func(t *testing.T) {
			service, _ := environmentService(t, def, &fakeEnvironments{environment: environment()}, &fakeWorker{})
			_, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
			var refusal *AdmissionError
			if !errors.As(err, &refusal) || refusal.Code != CodeEnvironmentRequired || !errors.Is(err, ErrInvalid) {
				t.Fatal(err)
			}
		})
	}
}

func TestRunAdmissionFreezesTheDefinitionEnvironmentSnapshot(t *testing.T) {
	def := environmentDefinition(true, "TICKET_TOKEN")
	def.EnvironmentID = "env-a"
	environments := &fakeEnvironments{environment: environment(), values: map[string]string{"TICKET_TOKEN": "secret"}}
	service, _ := environmentService(t, def, environments, &fakeWorker{})
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.Environment == nil {
		t.Fatal(run)
	}
	if run.Environment.EnvironmentID != "env-a" || run.Environment.Revision != 7 || len(run.Environment.Capabilities) != 2 {
		t.Fatal(run.Environment)
	}
	if run.Environment.Capabilities[0] != (automation.EnvironmentCapability{Kind: "skill", Name: "notes", Ref: testSkill, Digest: digestA, WorkspaceID: "w"}) {
		t.Fatal(run.Environment.Capabilities[0])
	}
	raw, _ := json.Marshal(run.Environment)
	if want := `{"environmentId":"env-a","revision":7,"capabilities":`; string(raw[:len(want)]) != want {
		t.Fatal(string(raw))
	}
}

func TestRunAdmissionRefusesAnEnvironmentOwnedByAnotherWorkspace(t *testing.T) {
	def := environmentDefinition(true, "")
	owned := environment()
	owned.WorkspaceID = "other-workspace"
	def.EnvironmentID = "env-a"
	service, _ := environmentService(t, def, &fakeEnvironments{environment: owned}, &fakeWorker{})
	_, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	var refusal *AdmissionError
	if !errors.As(err, &refusal) || refusal.Code != CodeEnvironmentScope {
		t.Fatal(err)
	}
}

func TestRunAdmissionAcceptsTheOwnWorkspaceEnvironment(t *testing.T) {
	def := environmentDefinition(true, "")
	owned := environment()
	owned.WorkspaceID = "w"
	def.EnvironmentID = "env-a"
	service, _ := environmentService(t, def, &fakeEnvironments{environment: owned}, &fakeWorker{})
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.Environment == nil || run.Environment.EnvironmentID != "env-a" {
		t.Fatal(run.Environment)
	}
}

func TestRunAdmissionRefusesMissingEnvironmentValue(t *testing.T) {
	def := environmentDefinition(false, "TICKET_TOKEN")
	environments := &fakeEnvironments{environment: environment()}
	def.EnvironmentID = "env-a"
	service, _ := environmentService(t, def, environments, &fakeWorker{})
	_, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	var refusal *AdmissionError
	if !errors.As(err, &refusal) || refusal.Code != CodeEnvironmentValueMissing || refusal.Detail != "TICKET_TOKEN" {
		t.Fatal(err)
	}
	inherit := environmentDefinition(true, "")
	inherit.EnvironmentID = "env-missing"
	service, _ = environmentService(t, inherit, &fakeEnvironments{environment: environment()}, &fakeWorker{})
	_, err = service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", inherit.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if !errors.As(err, &refusal) || refusal.Code != CodeEnvironmentNotFound {
		t.Fatal(err)
	}
}

// A Run whose nodes need no Environment stays admissible without one, and its
// idempotency digest must not change, so existing queued Runs keep their key.
func TestRunWithoutEnvironmentNeedsNoResolution(t *testing.T) {
	def := environmentDefinition(false, "")
	service, store := environmentService(t, def, &fakeEnvironments{readErr: errors.New("must not be read")}, &fakeWorker{})
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil || run.Environment != nil {
		t.Fatal(run, err)
	}
	if store.digest == "" {
		t.Fatal("run idempotency digest missing")
	}
}

// 派发时节点选择的 Skill 和 CLI 成为包，MCP 按环境渲染；下载凭据只覆盖这些包，
// 渲染结果和凭据都不写入 Run。
func TestDispatchBuildsPackagesAndRendersMCP(t *testing.T) {
	def := environmentDefinition(true, "TICKET_TOKEN")
	def.Graph.WorkNodes[0].Capabilities = []string{testSkill, testCLI, testMCP}
	environments := &fakeEnvironments{environment: environment(), values: map[string]string{"TICKET_TOKEN": "secret"},
		rendered: json.RawMessage(`{"mcpServers":{"internal":{"url":"https://tickets.example.com/mcp","headers":{"Authorization":"Bearer t"}}}}`)}
	worker := &fakeWorker{result: automation.Run{ID: "cowork-1", WorkspaceID: "w", Status: "running"}}
	def.EnvironmentID = "env-a"
	service, store := environmentService(t, def, environments, worker)
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil {
		t.Fatal(err)
	}
	worker.result.ID, worker.result.Digest = run.ID, run.Digest
	if err = service.reconcile(t.Context(), run); err != nil {
		t.Fatal(err, store.run.Failure)
	}
	if worker.request.Environment == nil || worker.request.Environment.EnvironmentID != "env-a" || len(worker.request.Nodes) != 1 {
		t.Fatal(worker.request)
	}
	node := worker.request.Nodes[0]
	want := []automation.CapabilityPackage{{Kind: "skill", Ref: testSkill, Name: "notes", Digest: digestA}, {Kind: "cli", Ref: testCLI, Name: "count", Digest: digestC}}
	if node.NodeID != "agent" || !reflect.DeepEqual(node.Packages, want) {
		t.Fatal(node)
	}
	if len(node.MCPEndpoints) != 1 || node.MCPEndpoints[0].URL != "https://tickets.example.com/mcp" || node.MCPEndpoints[0].Name != "tickets" || node.MCPEndpoints[0].Ref != testMCP {
		t.Fatal(node.MCPEndpoints)
	}
	if len(node.MCPEndpoints[0].Headers) != 1 || node.MCPEndpoints[0].Headers[0].Value != "Bearer t" {
		t.Fatal(node.MCPEndpoints[0].Headers)
	}
	if node.Values["TICKET_TOKEN"] != "secret" {
		t.Fatal(node.Values)
	}
	if len(environments.uses) != 1 || environments.uses[0] != "automation-run:"+run.ID+":env-a:"+testMCP {
		t.Fatal(environments.uses)
	}
	signer := service.Downloads.(*fakeDownloads)
	if worker.request.Downloads == nil || worker.request.Downloads.Token != "download-token-"+run.ID || !reflect.DeepEqual(signer.digests, [][]string{{digestA, digestC}}) {
		t.Fatal(worker.request.Downloads, signer.digests)
	}
	// Nothing rendered may reach the persisted Run.
	raw, _ := json.Marshal(store.run)
	for _, secret := range []string{"secret", "Bearer t", "tickets.example.com", "download-token"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("rendered value persisted on the Run")
		}
	}
}

func TestDispatchFailsRunWhenEnvironmentMCPCannotBeRendered(t *testing.T) {
	def := environmentDefinition(true, "")
	environments := &fakeEnvironments{environment: environment(), rendered: json.RawMessage(`{"mcpServers":{"internal":{"url":"http://tickets.example.com/mcp"}}}`)}
	def.EnvironmentID = "env-a"
	service, store := environmentService(t, def, environments, &fakeWorker{})
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.reconcile(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if store.run.Status != "failed" || !strings.Contains(store.run.Failure, CodeEnvironmentMCPUnavailable) {
		t.Fatal(store.run.Status, store.run.Failure)
	}
	environments.useErr = environmentconfig.ErrMissingKeys
	store.run.Status = "queued"
	if err = service.reconcile(t.Context(), store.run); err != nil {
		t.Fatal(err)
	}
	if store.run.Status != "failed" || !strings.Contains(store.run.Failure, CodeEnvironmentMCPValues) {
		t.Fatal(store.run.Failure)
	}
}

// platformEnvironment is a legacy platform-level Environment: no WorkspaceID, so
// every authenticated principal may *read* it.
func platformEnvironment() environmentconfig.Environment {
	value := environment()
	value.WorkspaceID = ""
	for i := range value.Capabilities {
		value.Capabilities[i].WorkspaceID = ""
	}
	return value
}

// 工作区流程始终使用工作区环境，平台运维身份也不能越过作用域边界。
func TestRunAdmissionRefusesPlatformEnvironments(t *testing.T) {
	operator := principal(iam.WorkspaceMember)
	operator.PlatformRole = iam.PlatformRoleOperations
	for _, actor := range []iam.Principal{principal(iam.WorkspaceMember), principal(iam.WorkspaceAdmin), operator} {
		def := environmentDefinition(true, "")
		def.EnvironmentID = "env-a"
		service, _ := environmentService(t, def, &fakeEnvironments{environment: platformEnvironment()}, &fakeWorker{})
		_, err := service.invokeDirect(t.Context(), actor, "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
		if refusalCode(err) != CodeEnvironmentScope {
			t.Fatal(err)
		}
	}
}

func TestMCPReleaseReadsBothReferenceFormats(t *testing.T) {
	asset := "2d8b4e3a-9c6f-4e3d-9b5a-4f7c8d9e0a1b"
	for raw, want := range map[string][3]string{
		"mcp/" + asset + "@0.4.1":   {asset, "0.4.1", "true"},
		"skill/" + asset + "@0.4.1": {asset, "0.4.1", "false"},
		"asset-1@0.4.1":             {"asset-1", "0.4.1", "true"},
		"asset-1":                   {"asset-1", "", "false"},
	} {
		id, version, ok := mcpRelease(raw)
		if id != want[0] || version != want[1] || fmt.Sprint(ok) != want[2] {
			t.Fatalf("%s: %s %s %v", raw, id, version, ok)
		}
	}
}
