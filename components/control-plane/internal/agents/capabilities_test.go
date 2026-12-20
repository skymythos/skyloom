package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// platformWorker 是能报告平台的 Worker。
type platformWorker struct {
	fakeWorker
	platform string
	err      error
	calls    int
}

func (w *platformWorker) Info(context.Context, string) (automation.WorkerInfo, error) {
	w.calls++
	return automation.WorkerInfo{Platform: w.platform}, w.err
}

// capabilityDefinition 返回在 env-a 中选择 refs 的单节点定义。
func capabilityDefinition(refs ...string) automation.Definition {
	def := environmentDefinition(false, "")
	def.EnvironmentID = "env-a"
	def.Graph.WorkNodes[0].Capabilities = refs
	return fixtureHubDefinition(def)
}

func refusalCode(err error) string {
	if refusal, ok := errors.AsType[*AdmissionError](err); ok {
		return refusal.Code
	}
	return ""
}

// 发布锁定步骤选择的能力：摘要和名称取自 Marketplace。
func TestCheckLocksSelectedCapabilitiesFromMarketplace(t *testing.T) {
	def := capabilityDefinition(testSkill, testMCP)
	worker := &platformWorker{platform: "linux/arm64"}
	service, _ := environmentService(t, def, &fakeEnvironments{environment: environment()}, worker)
	revision, err := service.Check(t.Context(), principal(iam.WorkspaceAdmin), def)
	if err != nil {
		t.Fatal(err)
	}
	want := []automation.Capability{{Kind: "mcp", Ref: testMCP, SHA256: digestB, Name: "tickets"}, {Kind: "skill", Ref: testSkill, SHA256: digestA, Name: "notes"}}
	if !reflect.DeepEqual(revision.Capabilities, want) || automation.Verify(revision) != nil || worker.calls != 0 {
		t.Fatal(revision.Capabilities, worker.calls)
	}
}

func TestCheckDoesNotRequireAnEnvironmentCapabilityList(t *testing.T) {
	def := capabilityDefinition(testSkill)
	env := environment()
	env.Capabilities = nil
	service, _ := environmentService(t, def, &fakeEnvironments{environment: env}, &fakeWorker{})
	if _, err := service.Check(t.Context(), principal(iam.WorkspaceAdmin), def); err != nil {
		t.Fatal(err)
	}
	def.EnvironmentID = ""
	if _, err := service.Check(t.Context(), principal(iam.WorkspaceAdmin), def); refusalCode(err) != CodeEnvironmentRequired {
		t.Fatal(err)
	}
	def.EnvironmentID = "env-a"
	service.Capabilities = nil
	if _, err := service.Check(t.Context(), principal(iam.WorkspaceAdmin), def); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestCheckAndAdmissionReportMCPMissingKeys(t *testing.T) {
	def := capabilityDefinition(testMCP)
	env := &fakeEnvironments{environment: environment(), missing: []string{"platform.GITHUB_TOKEN", "artifact.URL"}}
	service, _ := environmentService(t, def, env, &fakeWorker{})
	_, err := service.Check(t.Context(), principal(iam.WorkspaceAdmin), def)
	refusal, ok := errors.AsType[*AdmissionError](err)
	if !ok || refusal.Code != CodeEnvironmentMCPValues || refusal.NodeID != def.Graph.WorkNodes[0].ID || !strings.Contains(refusal.Detail, "GITHUB_TOKEN") {
		t.Fatal(err)
	}
	if env.previews[0].TemplateVersion != "0.4.1" || env.previews[0].WorkspaceID != "w" {
		t.Fatal(env.previews)
	}
	if _, _, err = service.admitEnvironments(t.Context(), principal(iam.WorkspaceAdmin), def); refusalCode(err) != CodeEnvironmentMCPValues {
		t.Fatal(err)
	}
	env.missing = nil
	if _, err = service.Check(t.Context(), principal(iam.WorkspaceAdmin), def); err != nil {
		t.Fatal(err)
	}
}

type catalogFunc func(context.Context, iam.Principal, string, automation.CapabilityRef) (ResolvedCapability, error)

func (f catalogFunc) ResolveCapability(ctx context.Context, p iam.Principal, workspace string, ref automation.CapabilityRef) (ResolvedCapability, error) {
	return f(ctx, p, workspace, ref)
}

func TestCapabilityLookupPreservesWorkspaceAndFailureBoundaries(t *testing.T) {
	def := capabilityDefinition(testSkill)
	for _, cause := range []error{environmentconfig.ErrForbidden, environmentconfig.ErrNotFound, fmt.Errorf("catalog: %w", environmentconfig.ErrForbidden), fmt.Errorf("catalog: %w", environmentconfig.ErrNotFound), errors.New("offline")} {
		service, _ := environmentService(t, def, &fakeEnvironments{environment: environment()}, &fakeWorker{})
		service.Capabilities = catalogFunc(func(_ context.Context, p iam.Principal, workspace string, ref automation.CapabilityRef) (ResolvedCapability, error) {
			if workspace != def.WorkspaceID || p.SubjectID != "member" || ref.String() != testSkill {
				t.Fatal(workspace, p.SubjectID, ref)
			}
			return ResolvedCapability{}, cause
		})
		_, err := service.Check(t.Context(), principal(iam.WorkspaceAdmin), def)
		switch {
		case errors.Is(cause, environmentconfig.ErrForbidden):
			if !errors.Is(err, ErrForbidden) {
				t.Fatal(err)
			}
		case errors.Is(cause, environmentconfig.ErrNotFound):
			if refusalCode(err) != CodeCapabilityUnresolved {
				t.Fatal(err)
			}
		default:
			if !errors.Is(err, ErrUnavailable) {
				t.Fatal(err)
			}
		}
	}
}

func TestAdmissionIgnoresUnrelatedEnvironmentCapabilities(t *testing.T) {
	def := capabilityDefinition(testSkill)
	env := environment()
	env.Capabilities = []environmentconfig.Capability{environment().Capabilities[0], environment().Capabilities[1]}
	service, _ := environmentService(t, def, &fakeEnvironments{environment: env}, &fakeWorker{})
	snapshot, _, err := service.admitEnvironments(t.Context(), principal(iam.WorkspaceAdmin), def)
	if err != nil || len(snapshot.Capabilities) != 1 || snapshot.Capabilities[0].Ref != testSkill {
		t.Fatal(snapshot, err)
	}
}

// 一个步骤不能选择两个同名的 Skill 包或两个同名的 CLI 包；不同步骤和不同类型可以同名。
func TestCheckRejectsDuplicateInstallNames(t *testing.T) {
	otherSkill := "skill/9e8d7c6b-5a4f-4e3d-8c2b-1a0f9e8d7c6b@1.0.0"
	otherCLI := "cli/8d7c6b5a-4f3e-4d2c-8b1a-0f9e8d7c6b5a@1.0.0"
	listed := environment()
	listed.Capabilities = append(listed.Capabilities,
		environmentconfig.Capability{Kind: "skill", Name: "notes", Ref: otherSkill, Digest: digestB},
		environmentconfig.Capability{Kind: "cli", Name: "count", Ref: otherCLI, Digest: digestA, Platform: "any"},
		environmentconfig.Capability{Kind: "cli", Name: "notes", Ref: "cli/7c6b5a4f-3e2d-4c1b-8a0f-9e8d7c6b5a4f@1.0.0", Digest: digestC, Platform: "any"})
	worker := &platformWorker{platform: "linux/arm64"}
	for name, refs := range map[string][]string{"skill": {testSkill, otherSkill}, "cli": {testCLI, otherCLI}} {
		def := capabilityDefinition(refs...)
		service, _ := environmentService(t, capabilityDefinition(), &fakeEnvironments{environment: listed}, worker)
		_, err := service.Check(t.Context(), principal(iam.WorkspaceAdmin), def)
		if refusalCode(err) != CodeCapabilityDuplicateName || !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	def := capabilityDefinition(testSkill, "cli/7c6b5a4f-3e2d-4c1b-8a0f-9e8d7c6b5a4f@1.0.0")
	second := def.Graph.WorkNodes[0]
	second.ID = "second"
	second.Capabilities = []string{otherSkill}
	def.Graph.WorkNodes = append(def.Graph.WorkNodes, second)
	def = fixtureHubDefinition(def)
	service, _ := environmentService(t, capabilityDefinition(), &fakeEnvironments{environment: listed}, worker)
	if _, err := service.Check(t.Context(), principal(iam.WorkspaceAdmin), def); err != nil {
		t.Fatal(err)
	}
}

// CLI 包的平台必须是 any 或与 Worker 平台相同。Worker 平台在一次检查中只读取一次。
func TestCheckComparesCLIPlatformWithTheWorker(t *testing.T) {
	def := capabilityDefinition(testCLI)
	second := def.Graph.WorkNodes[0]
	second.ID = "second"
	def.Graph.WorkNodes = append(def.Graph.WorkNodes, second)
	worker := &platformWorker{platform: "linux/arm64"}
	service, _ := environmentService(t, def, &fakeEnvironments{environment: environment()}, worker)
	revision, err := service.Check(t.Context(), principal(iam.WorkspaceAdmin), def)
	if err != nil || worker.calls != 1 || len(revision.Capabilities) != 1 || revision.Capabilities[0].Name != "count" {
		t.Fatal(revision.Capabilities, worker.calls, err)
	}
	worker.platform = "linux/amd64"
	_, err = service.Check(t.Context(), principal(iam.WorkspaceAdmin), def)
	if refusalCode(err) != CodeCapabilityPlatformMismatch || !strings.Contains(err.Error(), "linux/amd64") {
		t.Fatal(err)
	}
	any := environment()
	any.Capabilities[2].Platform = "any"
	service.Capabilities = fixtureCatalog(any.Capabilities)
	if _, err = service.Check(t.Context(), principal(iam.WorkspaceAdmin), def); err != nil {
		t.Fatal(err)
	}
	service.Capabilities = fixtureCatalog(environment().Capabilities)
	worker.err = ErrUnavailable
	if _, err = service.Check(t.Context(), principal(iam.WorkspaceAdmin), def); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	service.Workers = &fakeWorker{}
	if _, err = service.Check(t.Context(), principal(iam.WorkspaceAdmin), def); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

// 环境可以新增版本，既有选择仍锁定原发布摘要。
func TestPublishedFlowKeepsFrozenDigestsAfterEnvironmentUpgrade(t *testing.T) {
	def := capabilityDefinition(testSkill)
	environments := &fakeEnvironments{environment: environment()}
	worker := &fakeWorker{result: automation.Run{WorkspaceID: "w", Status: "running"}}
	service, store := environmentService(t, def, environments, worker)
	if _, err := service.Publish(t.Context(), principal(iam.WorkspaceAdmin), "w", def.ID, 1); err != nil {
		t.Fatal(err)
	}
	upgraded := environment()
	next := upgraded.Capabilities[0]
	next.Ref = strings.Replace(testSkill, "1.0.0", "1.1.0", 1)
	next.Digest = strings.Repeat("d", 64)
	upgraded.Capabilities = append(upgraded.Capabilities, next)
	environments.environment = upgraded
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil {
		t.Fatal(err)
	}
	worker.result.ID, worker.result.Digest = run.ID, run.Digest
	if err = service.reconcile(t.Context(), run); err != nil {
		t.Fatal(err, store.run.Failure)
	}
	packages := worker.request.Nodes[0].Packages
	if len(packages) != 1 || packages[0].Digest != digestA || packages[0].Ref != testSkill {
		t.Fatal(packages)
	}
	// 保留原版本的环境仍允许发布与执行，实际快照不带未选的新版本。
	if _, err = service.Check(t.Context(), principal(iam.WorkspaceAdmin), def); err != nil {
		t.Fatal(err)
	}
}

func TestMaterializeRefusesAnUnlockedCapability(t *testing.T) {
	def := capabilityDefinition(testSkill)
	service, _ := environmentService(t, def, &fakeEnvironments{environment: environment()}, &fakeWorker{})
	run := automation.Run{ID: "run", WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Environments: map[string]automation.RunEnvironment{"env-a": {EnvironmentID: "env-a"}}}
	_, err := service.Materialize(t.Context(), run, automation.Revision{Definition: def})
	if refusal, ok := errors.AsType[*AdmissionError](err); !ok || refusal.Code != CodeCapabilityUnresolved || refusal.Detail != testSkill {
		t.Fatal(err)
	}
}

// 有包的 Run 必须能签发下载凭据：没有签名器时 Run 以结构化原因失败，签名器故障时稍后重试。
func TestDispatchNeedsADownloadSigner(t *testing.T) {
	def := capabilityDefinition(testSkill)
	worker := &fakeWorker{}
	service, store := environmentService(t, def, &fakeEnvironments{environment: environment()}, worker)
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil {
		t.Fatal(err)
	}
	service.Downloads = &fakeDownloads{err: errors.New("down")}
	if err = service.reconcile(t.Context(), run); !errors.Is(err, ErrUnavailable) || worker.starts != 0 {
		t.Fatal(err, worker.starts)
	}
	service.Downloads = nil
	if err = service.reconcile(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if store.run.Status != "failed" || !strings.Contains(store.run.Failure, CodeCapabilityDownloads) || worker.starts != 0 {
		t.Fatal(store.run.Status, store.run.Failure)
	}
}

func TestPackageDigestsAreUniqueAndSorted(t *testing.T) {
	nodes := []automation.NodeMaterialization{
		{Packages: []automation.CapabilityPackage{{Digest: digestC}, {Digest: digestA}}},
		{Packages: []automation.CapabilityPackage{{Digest: digestA}}},
		{},
	}
	if got := packageDigests(nodes); !reflect.DeepEqual(got, []string{digestA, digestC}) {
		t.Fatal(got)
	}
	if got := packageDigests(nil); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestFrozenCapabilityLocksKeepOnlyStepReferences(t *testing.T) {
	def := capabilityDefinition(testSkill, "not-a-ref")
	revision := automation.Revision{Definition: def, Capabilities: []automation.Capability{
		{Kind: "skill", Ref: testSkill, SHA256: digestA},
		{Kind: "skill", Ref: "notes@1.0.0", SHA256: digestA},
		{Kind: "mcp", Ref: testSkill, SHA256: digestA},
	}}
	if got := frozenCapabilityLocks(revision); len(got) != 1 || got[0].Kind != "skill" || got[0].Ref != testSkill {
		t.Fatal(got)
	}
}

// 恢复（例如审批后继续）复核冻结的能力锁，并为同样的包重新签发下载凭据。
func TestRecoveryResignsPackageDownloads(t *testing.T) {
	service, store, worker := recoveryFixture(t)
	def := capabilityDefinition(testSkill)
	revision, err := automation.Freeze(def, fixtureLocks(def))
	if err != nil {
		t.Fatal(err)
	}
	store.definition, store.revision = def, revision
	store.run.Digest, store.run.Environments = revision.Digest, map[string]automation.RunEnvironment{"env-a": {EnvironmentID: "env-a"}}
	service.Environments = &fakeEnvironments{environment: environment()}
	service.Capabilities = fixtureCatalog(environment().Capabilities)
	signer := &fakeDownloads{}
	service.Downloads = signer
	var got automation.ExecuteRequest
	worker.recover = func(_ context.Context, request automation.ExecuteRequest) (automation.Run, error) {
		got = request
		return automation.Run{}, ErrUnavailable
	}
	command := recovery.Command{Key: recovery.Key{WorkspaceID: "w", Kind: agentsRecoveryKind, RunID: store.run.ID, CommandID: "cmd"}, ActorID: "member", ExpectedGeneration: 1}
	if _, err = service.recoverRun(t.Context(), command); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if got.Downloads == nil || got.Downloads.Token != "download-token-"+store.run.ID || !reflect.DeepEqual(signer.digests, [][]string{{digestA}}) {
		t.Fatal(got.Downloads, signer.digests)
	}
	if len(got.Nodes) != 1 || len(got.Nodes[0].Packages) != 1 || got.Nodes[0].Packages[0].Name != "notes" {
		t.Fatal(got.Nodes)
	}
}

func TestRemoteWorkerReportsItsPlatform(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != automation.WorkerInfoPath {
			t.Error("wrong info request", r.Method, r.URL)
		}
		_ = json.NewEncoder(w).Encode(automation.WorkerInfo{Platform: "linux/arm64"})
	}))
	defer server.Close()
	worker, err := newTestRemoteWorker(map[string]WorkerEndpoint{"w": {URL: server.URL, Token: strings.Repeat("t", 32)}})
	if err != nil {
		t.Fatal(err)
	}
	info, err := worker.Info(t.Context(), "w")
	if err != nil || info.Platform != "linux/arm64" {
		t.Fatal(info, err)
	}
	if _, err = worker.Info(t.Context(), "other"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
