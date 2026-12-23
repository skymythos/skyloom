package capabilityprovisioner

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPrepareResolvesStageSkillsToExactSandboxLock(t *testing.T) {
	t.Parallel()
	provisioner, _ := newProvisioner(t, standardDefinitions())
	result, err := provisioner.Prepare(context.Background(), platformAdmin(), flowRequest(t, "task-123"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Lock.Version == "" || len(result.Lock.Skills) != 5 || len(result.Lock.StageProfiles) != 4 || result.DownloadToken == "" {
		t.Fatalf("result = %#v", result)
	}
	if err := sandbox.ValidateCapabilityLock(result.Lock); err != nil {
		t.Fatalf("resolved lock is not runnable: %v", err)
	}
	for _, skill := range result.Lock.Skills {
		if !strings.HasPrefix(skill.Digest, "sha256:") || skill.BlobRef == "" || skill.EntryPoint != "SKILL.md" || !strings.HasPrefix(skill.DownloadURL, "https://registry.example/internal/capabilities/") {
			t.Fatalf("skill lock = %#v", skill)
		}
	}
	if got := result.Lock.StageProfiles[1].Skills; result.Lock.StageProfiles[1].WorkNodeID != "worknode-2" || len(got) != 2 || got[0] != "public/codegraph" || got[1] != "public/tdd" {
		t.Fatalf("implement profile = %#v", got)
	}
}

func TestPrepareDoesNotInjectCapabilitiesAbsentFromFrozenWorkNodes(t *testing.T) {
	t.Parallel()
	provisioner, _ := newProvisioner(t, definitionsWith(stageregistry.Spec{}))
	result, err := provisioner.Prepare(context.Background(), platformAdmin(), flowRequest(t, "task-empty", stageregistry.Spec{}))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Lock.Empty() || result.DownloadToken != "" || len(result.MCPSecrets) != 0 {
		t.Fatalf("unexpected injected capability result = %#v", result)
	}
}

func TestPrepareRejectsCapabilityDigestChangedAfterAuthorizedPlanningQuery(t *testing.T) {
	t.Parallel()
	provisioner, _ := newProvisioner(t, definitionsWith(stageregistry.Spec{Skills: []string{"tdd"}}))
	request := authorizedFlowRequest(t, "task-cas", strings.Repeat("f", 64))
	if _, err := provisioner.Prepare(t.Context(), platformAdmin(), request); !errors.Is(err, ErrCapabilityDigest) {
		t.Fatalf("Prepare() error = %v, want ErrCapabilityDigest", err)
	}
}

func TestPrepareDoesNotReadBundleContent(t *testing.T) {
	t.Parallel()
	provisioner, blobs := newProvisioner(t, standardDefinitions())
	counting := &countingBlobStore{BlobStore: blobs}
	provisioner.blobs = counting
	if _, err := provisioner.Prepare(t.Context(), platformAdmin(), flowRequest(t, "task-no-prefetch")); err != nil {
		t.Fatal(err)
	}
	if counting.opens != 0 {
		t.Fatalf("Prepare opened %d blobs; Sandbox materializer owns downloads", counting.opens)
	}
}

type countingBlobStore struct {
	capabilityregistry.BlobStore
	opens int
}

func (store *countingBlobStore) Open(ctx context.Context, digest string) (io.ReadCloser, capabilityregistry.Blob, error) {
	store.opens++
	return store.BlobStore.Open(ctx, digest)
}

func TestPrepareResolvesGeneratedFlowStageProfiles(t *testing.T) {
	t.Parallel()
	provisioner, _ := newProvisioner(t, standardDefinitions())
	planner, _ := flowplanner.New(flowplanner.Config{Agent: capabilityPlannerAgent{proposal: flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "task-specific plan", Confidence: 0.95, Risk: flowplanner.RiskLow, WorkNodes: []flowspec.WorkNode{{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement", Model: "coding", Outputs: []string{"patch"}, Skills: []string{"tdd"}}}}}})
	snapshot, err := planner.Plan(t.Context(), flowplanner.Request{TaskID: "task-generated", WorkspaceID: "engineering", Intent: "implement", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"tdd"}}})
	if err != nil {
		t.Fatal(err)
	}
	request := flowRequest(t, "task-generated")
	request.FlowID, request.FlowVersion, request.FrozenFlow = "generated", "1", &snapshot
	result, err := provisioner.Prepare(t.Context(), platformAdmin(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Lock.StageProfiles) != 1 || result.Lock.StageProfiles[0].WorkNodeID != "implement" || len(result.Lock.StageProfiles[0].Skills) != 1 || result.Lock.StageProfiles[0].Skills[0] != "public/tdd" {
		t.Fatalf("generated capability profiles = %#v", result.Lock.StageProfiles)
	}
}

type capabilityPlannerAgent struct{ proposal flowplanner.Proposal }

func (agent capabilityPlannerAgent) Propose(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
	return agent.proposal, nil
}

func TestPrepareResolvesPublishedMCPToRunnableSandboxLock(t *testing.T) {
	t.Parallel()
	provisioner, _ := newProvisionerWithMCP(t, definitionsWith(stageregistry.Spec{MCP: []string{"jira", "local-tools@1.0.0"}}), map[string]string{
		"jira":        "spec:\n  type: remote\n  url: https://mcp.example.com/mcp\n  credentialHeaders:\n    Authorization: JIRA_AUTHORIZATION\n",
		"local-tools": "spec:\n  type: local\n  image: registry.example/mcp@sha256:" + strings.Repeat("a", 64) + "\n",
	})
	request := flowRequest(t, "task-mcp", stageregistry.Spec{MCP: []string{"jira", "local-tools@1.0.0"}})
	if err := flowplanner.VerifySnapshotDigest(*request.FrozenFlow); err != nil {
		t.Fatalf("test flow snapshot: %v", err)
	}
	result, err := provisioner.Prepare(context.Background(), platformAdmin(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := sandbox.ValidateCapabilityLock(result.Lock); err != nil {
		t.Fatalf("MCP lock is not runnable: %v", err)
	}
	if len(result.Lock.RemoteMCP) != 1 || result.Lock.RemoteMCP[0].URL != "https://mcp.example.com" || result.Lock.RemoteMCP[0].EndpointPath != "/mcp" || result.Lock.RemoteMCP[0].EgressProxyURL != "http://control-plane.internal:8082" || result.Lock.RemoteMCP[0].CredentialHeaders["Authorization"] != "JIRA_AUTHORIZATION" {
		t.Fatalf("remote MCP lock = %#v", result.Lock.RemoteMCP)
	}
	if len(result.Lock.LocalMCP) != 1 || !sandbox.DigestPinnedImage(result.Lock.LocalMCP[0].Image) {
		t.Fatalf("local MCP lock = %#v", result.Lock.LocalMCP)
	}
	if len(result.Lock.StageProfiles) != 1 || len(result.Lock.StageProfiles[0].MCP) != 2 {
		t.Fatalf("worknode MCP profiles = %#v", result.Lock.StageProfiles)
	}
	remoteID := result.Lock.RemoteMCP[0].ID
	if material, exists := result.MCPSecrets[remoteID]; !exists || len(material) != 0 {
		t.Fatalf("remote MCP secret lease material = %#v", result.MCPSecrets)
	}
}

func TestPrepareRejectsUnsafeMCPManifest(t *testing.T) {
	t.Parallel()
	for name, spec := range map[string]string{
		"floating local image": "spec:\n  type: local\n  image: registry.example/mcp:latest\n",
		"credential URL":       "spec:\n  type: remote\n  url: https://user:secret@mcp.example.com/mcp\n",
	} {
		t.Run(name, func(t *testing.T) {
			provisioner, _ := newProvisionerWithMCP(t, definitionsWith(stageregistry.Spec{MCP: []string{"unsafe"}}), map[string]string{"unsafe": spec})
			if _, err := provisioner.Prepare(context.Background(), platformAdmin(), flowRequest(t, "task-unsafe", stageregistry.Spec{MCP: []string{"unsafe@1.0.0"}})); !errors.Is(err, ErrInvalidMCP) {
				t.Fatalf("Prepare MCP error = %v, want invalid manifest", err)
			}
		})
	}
}

func TestDownloadHandlerStreamsOnlyTokenAuthorizedBlob(t *testing.T) {
	t.Parallel()
	provisioner, blobs := newProvisioner(t, standardDefinitions())
	result, err := provisioner.Prepare(context.Background(), platformAdmin(), flowRequest(t, "task-download"))
	if err != nil {
		t.Fatal(err)
	}
	skill := result.Lock.Skills[0]
	server := httptest.NewServer(provisioner.DownloadHandler())
	defer server.Close()
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/internal/capabilities/"+skill.BlobRef, nil)
	req.Header.Set("Authorization", "Bearer "+result.DownloadToken)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("ETag") != `"`+skill.Digest+`"` {
		t.Fatalf("download status=%d ETag=%q", response.StatusCode, response.Header.Get("ETag"))
	}
	got, _ := io.ReadAll(response.Body)
	opened, _, err := blobs.Open(context.Background(), skill.BlobRef)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	want, _ := io.ReadAll(opened)
	if !bytes.Equal(got, want) {
		t.Fatal("download content differs from registry blob")
	}
	forged, _ := http.NewRequest(http.MethodGet, server.URL+"/internal/capabilities/"+strings.Repeat("0", 64), nil)
	forged.Header.Set("Authorization", "Bearer "+result.DownloadToken)
	denied, err := http.DefaultClient.Do(forged)
	if err != nil {
		t.Fatal(err)
	}
	defer denied.Body.Close()
	if denied.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign digest status = %d", denied.StatusCode)
	}
}

func TestDownloadTokenExpiresAndRejectsTampering(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	provisioner, _ := newProvisionerAt(t, standardDefinitions(), func() time.Time { return now })
	result, err := provisioner.Prepare(context.Background(), platformAdmin(), flowRequest(t, "task-expired"))
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	if _, err := provisioner.verifyDownloadToken(result.DownloadToken); !errors.Is(err, ErrUnauthorizedDownload) {
		t.Fatalf("expired token error = %v", err)
	}
	if _, err := provisioner.verifyDownloadToken(result.DownloadToken + "a"); !errors.Is(err, ErrUnauthorizedDownload) {
		t.Fatalf("tampered token error = %v", err)
	}
}

func TestPrepareFrozenRenewsExpiredTokenWithoutChangingLock(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 13, 0, 0, 0, 0, time.UTC)
	provisioner, _ := newProvisionerAt(t, standardDefinitions(), func() time.Time { return now })
	prepared, err := provisioner.Prepare(t.Context(), platformAdmin(), flowRequest(t, "task-frozen"))
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	if _, err := provisioner.verifyDownloadToken(prepared.DownloadToken); !errors.Is(err, ErrUnauthorizedDownload) {
		t.Fatalf("old token error = %v, want expired", err)
	}

	refreshed, err := provisioner.PrepareFrozen(t.Context(), platformAdmin(), "engineering", "task-frozen", prepared.Lock)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(refreshed.Lock, prepared.Lock) {
		t.Fatalf("renewed lock changed:\n got %#v\nwant %#v", refreshed.Lock, prepared.Lock)
	}
	token, err := provisioner.verifyDownloadToken(refreshed.DownloadToken)
	if err != nil {
		t.Fatalf("renewed token: %v", err)
	}
	if token.TaskID != "task-frozen" || len(token.Digests) != len(prepared.Lock.Skills) {
		t.Fatalf("renewed token = %#v", token)
	}
	if refreshed.DownloadExpiresAt.Unix() != token.ExpiresAt || !refreshed.DownloadExpiresAt.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("download expiry = %v, token=%#v", refreshed.DownloadExpiresAt, token)
	}
}

func TestPrepareFrozenRejectsRevokedWorkspaceAccess(t *testing.T) {
	t.Parallel()
	provisioner, _ := newProvisioner(t, standardDefinitions())
	prepared, err := provisioner.Prepare(t.Context(), platformAdmin(), flowRequest(t, "task-frozen-denied"))
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "former-member"}
	if _, err := provisioner.PrepareFrozen(t.Context(), principal, "engineering", "task-frozen-denied", prepared.Lock); !errors.Is(err, capabilityregistry.ErrForbidden) {
		t.Fatalf("PrepareFrozen error = %v, want forbidden", err)
	}
}

func TestPrepareFrozenRejectsDigestAndVersionMismatch(t *testing.T) {
	t.Parallel()
	provisioner, _ := newProvisioner(t, standardDefinitions())
	prepared, err := provisioner.Prepare(t.Context(), platformAdmin(), flowRequest(t, "task-frozen-tampered"))
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*sandbox.CapabilityLock){
		"digest": func(lock *sandbox.CapabilityLock) {
			lock.Skills[0].Digest = "sha256:" + strings.Repeat("0", 64)
			lock.Skills[0].BlobRef = strings.Repeat("0", 64)
			lock.Skills[0].DownloadURL = "https://registry.example/internal/capabilities/" + strings.Repeat("0", 64)
		},
		"version": func(lock *sandbox.CapabilityLock) { lock.Skills[0].Version = "9.9.9" },
	} {
		t.Run(name, func(t *testing.T) {
			frozen := prepared.Lock
			frozen.Skills = append([]sandbox.SkillBundleLock(nil), prepared.Lock.Skills...)
			mutate(&frozen)
			if _, err := provisioner.PrepareFrozen(t.Context(), platformAdmin(), "engineering", "task-frozen-tampered", frozen); !errors.Is(err, ErrCapabilityDigest) {
				t.Fatalf("PrepareFrozen error = %v, want digest mismatch", err)
			}
		})
	}
}

func TestPrepareFrozenKeepsExactYankedReleaseForHistoricalTask(t *testing.T) {
	t.Parallel()
	provisioner, _ := newProvisioner(t, standardDefinitions())
	prepared, err := provisioner.Prepare(t.Context(), platformAdmin(), flowRequest(t, "task-frozen-yanked", stageregistry.Spec{Skills: []string{"tdd@1.0.0"}}))
	if err != nil {
		t.Fatal(err)
	}
	capabilities := provisioner.capabilities.(*capabilityregistry.Registry)
	managed, err := capabilities.GetManaged(t.Context(), platformAdmin(), capabilityregistry.ScopePublic, "", capabilityregistry.KindSkill, "tdd")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := capabilities.Yank(t.Context(), platformAdmin(), capabilityregistry.MutationRequest{Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindSkill, Name: "tdd", Version: "1.0.0", ExpectedTagRevision: managed.TagRevision}); err != nil {
		t.Fatal(err)
	}

	refreshed, err := provisioner.PrepareFrozen(t.Context(), platformAdmin(), "engineering", "task-frozen-yanked", prepared.Lock)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(refreshed.Lock, prepared.Lock) || refreshed.DownloadToken == "" {
		t.Fatalf("historical result = %#v", refreshed)
	}
}

func TestPrepareFrozenReparsesMCPAndRejectsChangedRuntimeLock(t *testing.T) {
	t.Parallel()
	provisioner, _ := newProvisionerWithMCP(t, definitionsWith(stageregistry.Spec{MCP: []string{"jira"}}), map[string]string{
		"jira": "spec:\n  type: remote\n  url: https://mcp.example.com/mcp\n  credentialHeaders:\n    Authorization: JIRA_AUTHORIZATION\n",
	})
	prepared, err := provisioner.Prepare(t.Context(), platformAdmin(), flowRequest(t, "task-frozen-mcp", stageregistry.Spec{MCP: []string{"jira@1.0.0"}}))
	if err != nil {
		t.Fatal(err)
	}
	refreshed, err := provisioner.PrepareFrozen(t.Context(), platformAdmin(), "engineering", "task-frozen-mcp", prepared.Lock)
	if err != nil {
		t.Fatal(err)
	}
	id := prepared.Lock.RemoteMCP[0].ID
	if !reflect.DeepEqual(refreshed.Lock, prepared.Lock) || refreshed.MCPSecrets[id] == nil {
		t.Fatalf("renewed MCP result = %#v", refreshed)
	}

	tampered := prepared.Lock
	tampered.RemoteMCP = append([]sandbox.RemoteMCPLock(nil), prepared.Lock.RemoteMCP...)
	tampered.RemoteMCP[0].URL = "https://attacker.example"
	if _, err := provisioner.PrepareFrozen(t.Context(), platformAdmin(), "engineering", "task-frozen-mcp", tampered); !errors.Is(err, ErrCapabilityDigest) {
		t.Fatalf("tampered MCP error = %v, want digest mismatch", err)
	}
}

type testStages struct{ definitions []stageregistry.Definition }

func (s testStages) List(context.Context, string) ([]stageregistry.Definition, error) {
	return append([]stageregistry.Definition(nil), s.definitions...), nil
}
func (testStages) SaveDraft(context.Context, stageregistry.SaveDraftRequest) (stageregistry.Definition, error) {
	return stageregistry.Definition{}, stageregistry.ErrInvalid
}
func (testStages) DiscardDraft(context.Context, string, string, uint64) error {
	return stageregistry.ErrInvalid
}
func (testStages) Delete(context.Context, stageregistry.DeleteRequest) error {
	return stageregistry.ErrInvalid
}
func (testStages) Publish(context.Context, stageregistry.PublishRequest) (stageregistry.Definition, error) {
	return stageregistry.Definition{}, stageregistry.ErrInvalid
}
func (testStages) MoveTag(context.Context, stageregistry.MoveTagRequest) (stageregistry.Definition, error) {
	return stageregistry.Definition{}, stageregistry.ErrInvalid
}

func newProvisioner(t *testing.T, definitions []stageregistry.Definition) (*Provisioner, capabilityregistry.BlobStore) {
	return newProvisionerWithMCPAt(t, definitions, nil, time.Now)
}
func newProvisionerAt(t *testing.T, definitions []stageregistry.Definition, now func() time.Time) (*Provisioner, capabilityregistry.BlobStore) {
	return newProvisionerWithMCPAt(t, definitions, nil, now)
}
func newProvisionerWithMCP(t *testing.T, definitions []stageregistry.Definition, manifests map[string]string) (*Provisioner, capabilityregistry.BlobStore) {
	return newProvisionerWithMCPAt(t, definitions, manifests, time.Now)
}
func newProvisionerWithMCPAt(t *testing.T, definitions []stageregistry.Definition, manifests map[string]string, now func() time.Time) (*Provisioner, capabilityregistry.BlobStore) {
	t.Helper()
	blobs, err := capabilityregistry.NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"product-spec", "codegraph", "codegraph-navigator", "tdd", "code-review", "mr-delivery", "knowledge-recall", "personal-memory"} {
		publishSkill(t, registry, name)
	}
	for name, spec := range manifests {
		publishMCP(t, registry, name, spec)
	}
	provisioner, err := New(Config{WorkNodes: testStages{definitions}, Capabilities: registry, Blobs: blobs, TokenKey: bytes.Repeat([]byte("k"), 32), RegistryBaseURL: "https://registry.example", EgressProxyURL: "http://control-plane.internal:8082", TokenTTL: 10 * time.Minute, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return provisioner, blobs
}

func publishMCP(t *testing.T, registry *capabilityregistry.Registry, name, spec string) {
	t.Helper()
	manifest := "apiVersion: fusion.io/v1alpha1\nkind: mcp\nmetadata:\n  name: " + name + "\n  owner: Platform Engineering\n  version: 1.0.0\n" + spec
	draft, err := registry.SaveDraft(context.Background(), platformAdmin(), capabilityregistry.SaveDraftRequest{Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindMCP, Name: name, DisplayName: name, Manifest: manifest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Publish(context.Background(), platformAdmin(), capabilityregistry.PublishRequest{Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindMCP, Name: name, Version: "1.0.0", ExpectedRevision: draft.Draft.Revision, ExpectedTagRevision: 0, UpdateLatest: true}); err != nil {
		t.Fatal(err)
	}
}
func platformAdmin() identity.Principal {
	return identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RolePlatformAdmin}, WorkspaceIDs: []string{"engineering"}}
}
func flowRequest(t *testing.T, taskID string, specs ...stageregistry.Spec) Request {
	t.Helper()
	if len(specs) == 0 {
		for _, definition := range standardDefinitions() {
			specs = append(specs, definition.Releases[0].Spec)
		}
	}
	worknodes := make([]flowspec.WorkNode, 0, len(specs))
	policy := flowplanner.CapabilityPolicy{Models: []string{"coding"}}
	for index, spec := range specs {
		workNodeID := fmt.Sprintf("worknode-%d", index+1)
		worknodes = append(worknodes, flowspec.WorkNode{ID: workNodeID, Title: workNodeID, Kind: flowspec.WorkNodeGenerated, Prompt: "Execute the selected WorkNode.", Model: "coding", Outputs: []string{"result"}, Skills: append([]string(nil), spec.Skills...), MCP: append([]string(nil), spec.MCP...)})
		policy.Skills = append(policy.Skills, spec.Skills...)
		policy.MCP = append(policy.MCP, spec.MCP...)
	}
	planner, err := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		return flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "test WorkNode plan", Confidence: 1, Risk: flowplanner.RiskLow, WorkNodes: worknodes}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := planner.Plan(t.Context(), flowplanner.Request{TaskID: taskID, WorkspaceID: "engineering", Intent: "test", Revision: 1, Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	return Request{TaskID: taskID, WorkspaceID: "engineering", FrozenFlow: &snapshot}
}

func authorizedFlowRequest(t *testing.T, taskID, digest string) Request {
	t.Helper()
	asset := flowplanner.PlanningAssetReference{Kind: flowplanner.PlanningAssetSkill, Name: "tdd", Version: "1.0.0", Digest: digest}
	service, err := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		return flowplanner.Proposal{
			Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "authorized test plan", Confidence: 1, Risk: flowplanner.RiskLow,
			WorkNodes:        []flowspec.WorkNode{{ID: "worknode", Title: "WorkNode", Kind: flowspec.WorkNodeGenerated, Prompt: "Execute.", Model: "coding", Outputs: []string{"result"}, Skills: []string{"tdd@1.0.0"}}},
			AuthorizedAssets: []flowplanner.PlanningAssetReference{asset},
		}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Plan(t.Context(), flowplanner.Request{TaskID: taskID, WorkspaceID: "engineering", Intent: "test", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"tdd@1.0.0"}}})
	if err != nil {
		t.Fatal(err)
	}
	return Request{TaskID: taskID, WorkspaceID: "engineering", FrozenFlow: &snapshot}
}
func publishSkill(t *testing.T, registry *capabilityregistry.Registry, name string) {
	t.Helper()
	version := "1.0.0"
	if name == "knowledge-recall" {
		version = "1.1.0"
	}
	if name == "codegraph-navigator" {
		version = "1.5.0"
	}
	manifest := skillManifest(name, version)
	draft, err := registry.SaveDraft(context.Background(), platformAdmin(), capabilityregistry.SaveDraftRequest{Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindSkill, Name: name, DisplayName: name, Manifest: manifest, BlobBase64: bundle(t, manifest, name, version)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = registry.Publish(context.Background(), platformAdmin(), capabilityregistry.PublishRequest{Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindSkill, Name: name, Version: version, ExpectedRevision: draft.Draft.Revision, ExpectedTagRevision: 0, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
}
func skillManifest(name, version string) string {
	return "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: " + name + "\n  owner: Platform Engineering\n  version: " + version + "\n"
}
func bundle(t *testing.T, manifest, name, version string) string {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for path, content := range map[string]string{"manifest.yaml": manifest, "SKILL.md": "---\nname: " + name + "\ndescription: Test Skill bundle for capability provisioning.\nversion: " + version + "\n---\n\n# Skill\n"} {
		file, err := archive.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buffer.Bytes())
}
func standardDefinitions() []stageregistry.Definition {
	return []stageregistry.Definition{
		worknode("understand-requirement", stageregistry.Spec{Skills: []string{"product-spec"}}),
		worknode("implement-change", stageregistry.Spec{Skills: []string{"codegraph@^1.0.0", "tdd"}}),
		worknode("independent-review", stageregistry.Spec{Skills: []string{"code-review"}}),
		worknode("prepare-delivery", stageregistry.Spec{Skills: []string{"mr-delivery"}}),
	}
}
func definitionsWith(spec stageregistry.Spec) []stageregistry.Definition {
	return []stageregistry.Definition{worknode("understand-requirement", spec), worknode("implement-change", spec), worknode("independent-review", spec), worknode("prepare-delivery", spec)}
}
func worknode(name string, spec stageregistry.Spec) stageregistry.Definition {
	return stageregistry.Definition{Name: name, Tags: map[string]string{"latest": "1.0.0"}, Releases: []stageregistry.Release{{Version: "1.0.0", Spec: spec}}}
}
