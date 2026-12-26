package application

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	capabilityhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/capability"
	httptaskruntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
)

type knowledgeRecallSearcherFixture struct {
	calls []knowledge.Principal
}

func (fixture *knowledgeRecallSearcherFixture) Search(_ context.Context, principal knowledge.Principal, _ string, _ int) ([]knowledge.SearchHit, error) {
	fixture.calls = append(fixture.calls, principal)
	if principal.CanAccessOrganization("org-a") && principal.CanAccessWorkspace("workspace-a") {
		return []knowledge.SearchHit{{KnowledgeBaseID: "knowledge-a", DocumentRevisionID: "revision-a", DocumentID: "document-a", ChunkID: "chunk-a", Title: "Runbook"}}, nil
	}
	return nil, nil
}

func TestKnowledgeRecallQueryExecutorMapsCurrentOrganizationWithoutExpandingWorkspace(t *testing.T) {
	t.Parallel()
	fixture := &knowledgeRecallSearcherFixture{}
	executor := appknowledge.NewRecallQueryExecutor(fixture)
	call := workspaceagent.QueryToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "knowledge_recall", Version: "v1", Arguments: json.RawMessage(`{"query":"deploy","limit":5}`)}
	member := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a", "workspace-b"}, Memberships: []iam.Membership{{UserID: "user-a", WorkspaceID: "workspace-a", OrganizationID: "org-a", Role: iam.WorkspaceMember}, {UserID: "user-a", WorkspaceID: "workspace-b", OrganizationID: "org-a", Role: iam.WorkspaceMember}}}

	output, err := executor.ExecuteQuery(iam.WithPrincipal(t.Context(), member), call)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Hits  []knowledge.SearchHit `json:"hits"`
		Count int                   `json:"count"`
	}
	if json.Unmarshal(output, &result) != nil || result.Count != 1 || len(result.Hits) != 1 {
		t.Fatalf("member recall output = %s", output)
	}
	if len(fixture.calls) != 1 || !fixture.calls[0].CanAccessOrganization("org-a") || !fixture.calls[0].CanAccessWorkspace("workspace-a") || fixture.calls[0].CanAccessWorkspace("workspace-b") {
		t.Fatalf("mapped knowledge principal = %#v", fixture.calls)
	}

	outsider := iam.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{UserID: "user-b", WorkspaceID: "workspace-a", OrganizationID: "org-b", Role: iam.WorkspaceMember}}}
	output, err = executor.ExecuteQuery(iam.WithPrincipal(t.Context(), outsider), call)
	if err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(output, &result) != nil || result.Count != 0 || len(result.Hits) != 0 {
		t.Fatalf("cross-organization recall output = %s", output)
	}
}

func TestMainMuxRegistersRepositoryReviewRouteThroughProtectedRuntimeHandler(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerTaskRuntimeRoutes(mux, httptaskruntime.New(httptaskruntime.Services{}), func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			principal := iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}}
			next.ServeHTTP(writer, request.WithContext(iam.WithPrincipal(request.Context(), principal)))
		})
	})
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/chat/session-repositories-list?workspaceId=workspace-1&conversationId=conversation-1", nil))
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "chat.unavailable") {
		t.Fatalf("repository review route did not reach protected taskruntime handler: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestMainMuxRegistersCapabilityRoutesThroughProtection(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	handler := capabilityhttp.New(capabilityhttp.Config{})
	registerCapabilityRoutes(mux, handler, func(http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(http.StatusTeapot)
		})
	})
	for _, path := range handler.Paths() {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path, nil))
			if response.Code != http.StatusTeapot {
				t.Fatalf("capability route bypassed protection: status = %d, want %d", response.Code, http.StatusTeapot)
			}
		})
	}
}

func TestExistingTaskFlowSnapshotMakesCreationRetryIdempotent(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		confidence float64
		risk       flowplanner.RiskLevel
	}{
		{"low-confidence", 0.4, flowplanner.RiskLow},
		{"high-risk", 0.95, flowplanner.RiskHigh},
		{"critical-risk", 0.95, flowplanner.RiskCritical},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := planningstore.NewMemory()
			if _, found, err := existingTaskFlowSnapshot(t.Context(), registry, "workspace-a", "task-a", 1); err != nil || found {
				t.Fatalf("missing generated Flow = found %v, error %v", found, err)
			}
			planner, err := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
				return flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "task-specific", Confidence: test.confidence, Risk: test.risk, WorkNodes: []flowspec.WorkNode{{ID: "design", Title: "Design", Kind: flowspec.WorkNodeGenerated, Prompt: "Write the design.", Model: "coding", Outputs: []string{"design"}}}}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := planner.Plan(t.Context(), flowplanner.Request{TaskID: "task-a", WorkspaceID: "workspace-a", Intent: "design", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = registry.SaveGenerated(t.Context(), snapshot); err != nil {
				t.Fatal(err)
			}
			got, found, err := existingTaskFlowSnapshot(t.Context(), registry, "workspace-a", "task-a", 1)
			if err != nil || !found || got.SHA256 != snapshot.SHA256 || !got.ApprovalRequired {
				t.Fatalf("existing generated Flow = %#v, found %v, error %v", got, found, err)
			}
			approved, err := autoApproveTaskFlowSnapshot(t.Context(), registry, snapshot)
			if err != nil || !approved {
				t.Fatalf("default approved generated Flow = %v, error %v", approved, err)
			}
			saved, err := registry.GetGenerated(t.Context(), snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision)
			if err != nil || !saved.Approved || saved.ApprovedBy != "system:flow-auto-approve" || saved.Snapshot.SHA256 != snapshot.SHA256 {
				t.Fatalf("persisted automatic approval = %#v, error %v", saved, err)
			}
			approved, err = autoApproveTaskFlowSnapshot(t.Context(), registry, snapshot)
			if err != nil || !approved {
				t.Fatalf("repeat approval = %v, error %v", approved, err)
			}
			stale := snapshot
			stale.SHA256 = strings.Repeat("0", 64)
			if approved, err = autoApproveTaskFlowSnapshot(t.Context(), registry, stale); err == nil && approved {
				t.Fatal("approved a different snapshot digest")
			}
		})
	}
}

type failingFlowApprovalRegistry struct {
	planningstore.GeneratedStore
	err error
}

func (r failingFlowApprovalRegistry) ApproveGenerated(context.Context, planningstore.ApproveRequest) (planningstore.GeneratedSnapshot, error) {
	return planningstore.GeneratedSnapshot{}, r.err
}

func TestAutomaticFlowApprovalRequiresPersistedSnapshot(t *testing.T) {
	t.Parallel()
	snapshot := flowplanner.Snapshot{WorkspaceID: "workspace-a", TaskID: "task-a", Revision: 1, SHA256: strings.Repeat("a", 64)}
	if approved, err := autoApproveTaskFlowSnapshot(t.Context(), planningstore.NewMemory(), snapshot); approved || !errors.Is(err, planningstore.ErrNotFound) {
		t.Fatalf("missing snapshot approval = %v, error %v", approved, err)
	}
	failure := errors.New("approval persistence failed")
	registry := failingFlowApprovalRegistry{err: failure}
	if approved, err := autoApproveTaskFlowSnapshot(t.Context(), registry, snapshot); approved || !errors.Is(err, failure) {
		t.Fatalf("failed persistence approval = %v, error %v", approved, err)
	}
}

func TestSPAHandlerUsesDeploymentSafeCachePolicy(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<main>console</main>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "index-AbC123.js"), []byte("console.log('ok')"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler := spaHandler(root)
	for _, test := range []struct{ path, cache string }{
		{path: "/", cache: "no-cache, no-store, must-revalidate"},
		{path: "/w/platform/tasks/task-1", cache: "no-cache, no-store, must-revalidate"},
		{path: "/assets/index-AbC123.js", cache: "public, max-age=31536000, immutable"},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
		if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != test.cache {
			t.Fatalf("GET %s = %d cache=%q", test.path, response.Code, response.Header().Get("Cache-Control"))
		}
	}
}

func TestSPAHandlerRejectsInvalidResourcePageScope(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<main>console</main>"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler := spaHandler(root)
	for _, test := range []struct {
		name   string
		method string
		url    string
		status int
	}{
		{"default", http.MethodGet, "/w/demo/marketplace?type=skill", http.StatusOK},
		{"workspace", http.MethodGet, "/w/demo/marketplace?scope=workspace", http.StatusOK},
		{"public", http.MethodGet, "/w/demo/marketplace/agents/agent-1?scope=public", http.StatusOK},
		{"unrelated search punctuation", http.MethodGet, "/w/demo/marketplace?scope=public&q=one;two", http.StatusOK},
		{"encoded scope key", http.MethodGet, "/w/demo/marketplace?%73cope=self", http.StatusBadRequest},
		{"self", http.MethodGet, "/w/demo/marketplace?scope=self", http.StatusBadRequest},
		{"unknown", http.MethodGet, "/w/demo/marketplace/?scope=personal", http.StatusBadRequest},
		{"empty", http.MethodGet, "/w/demo/marketplace?scope=", http.StatusBadRequest},
		{"repeated", http.MethodGet, "/w/demo/marketplace?scope=workspace&scope=public", http.StatusBadRequest},
		{"malformed", http.MethodGet, "/w/demo/marketplace?scope=%XX", http.StatusBadRequest},
		{"mixed-case detail", http.MethodGet, "/W/demo/Marketplace/skills/example/?scope=self", http.StatusBadRequest},
		{"HEAD", http.MethodHead, "/w/demo/marketplace?scope=self", http.StatusBadRequest},
		{"API", http.MethodGet, "/api/v1/unregistered?scope=self", http.StatusNotFound},
		{"internal root", http.MethodGet, "/internal", http.StatusNotFound},
		{"internal preview resolve", http.MethodGet, "/internal/preview/resolve?sandbox_id=forged", http.StatusNotFound},
		{"static", http.MethodGet, "/?scope=self", http.StatusOK},
		{"knowledge default", http.MethodGet, "/w/demo/knowledge?view=workspace&group=shared", http.StatusOK},
		{"knowledge workspace", http.MethodGet, "/w/demo/knowledge?scope=workspace", http.StatusOK},
		{"knowledge public", http.MethodGet, "/w/demo/knowledge/bases/base-1?scope=public", http.StatusOK},
		{"knowledge self", http.MethodGet, "/w/demo/knowledge?scope=self", http.StatusBadRequest},
		{"knowledge unknown", http.MethodGet, "/W/demo/Knowledge/bases/base-1/?scope=share", http.StatusBadRequest},
		{"knowledge empty", http.MethodGet, "/w/demo/knowledge?scope=", http.StatusBadRequest},
		{"knowledge repeated", http.MethodGet, "/w/demo/knowledge?scope=public&scope=public", http.StatusBadRequest},
		{"knowledge HEAD", http.MethodHead, "/w/demo/knowledge/bases/base-1?scope=self", http.StatusBadRequest},
		{"platform knowledge", http.MethodGet, "/platform/knowledge?scope=self", http.StatusOK},
		{"path prefix", http.MethodGet, "/w/demo/marketplace-tools?scope=self", http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(test.method, test.url, nil))
			if response.Code != test.status {
				t.Fatalf("%s %s returned %d, want %d", test.method, test.url, response.Code, test.status)
			}
			if test.status == http.StatusBadRequest {
				assertResourcePageScopeError(t, response, test.method)
			}
		})
	}
}

func assertResourcePageScopeError(t *testing.T, response *httptest.ResponseRecorder, method string) {
	t.Helper()
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("error response headers = %v", response.Header())
	}
	if method == http.MethodHead && response.Body.Len() != 0 {
		t.Fatal("HEAD error included a body")
	}
	if method == http.MethodGet && !strings.Contains(response.Body.String(), "<h1>无效的资源范围</h1>") {
		t.Fatalf("GET error body = %q", response.Body.String())
	}
}

type readinessCheck func(context.Context) error

func (check readinessCheck) Ready(ctx context.Context) error { return check(ctx) }

func TestRuntimeReadinessHandlerFailsClosed(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		check readinessChecker
		code  int
	}{
		"ready":   {check: readinessCheck(func(context.Context) error { return nil }), code: http.StatusOK},
		"corrupt": {check: readinessCheck(func(context.Context) error { return errors.New("corrupt") }), code: http.StatusServiceUnavailable},
		"missing": {check: nil, code: http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			response := httptest.NewRecorder()
			runtimeReadinessHandler(test.check).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/readyz", nil))
			if response.Code != test.code {
				t.Fatalf("status = %d, want %d", response.Code, test.code)
			}
		})
	}
}

func TestNewServerHandlerDoesNotProxyLegacySameOriginSandboxPaths(t *testing.T) {
	t.Parallel()
	fallback := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, "console:"+request.URL.Path)
	})
	handler, _, err := newServerHandler(fallback, "http://legacy-gateway.invalid:8083", nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/task/list", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "console:/api/v1/task/list" {
		t.Fatalf("GET /api/v1/task/list = %d %q", rec.Code, rec.Body.String())
	}
}

func TestValidateExecutionModeRejectsRemovedLocalRunners(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"fake", "opencode", "managed-opencode", ""} {
		if err := validateExecutionMode(mode); err == nil || !strings.Contains(err.Error(), "use kubernetes Runner V1") {
			t.Fatalf("validateExecutionMode(%q) = %v", mode, err)
		}
	}
	if err := validateExecutionMode("kubernetes"); err != nil {
		t.Fatalf("validateExecutionMode(kubernetes) = %v", err)
	}
}

func TestParseOptionalRequirementSources(t *testing.T) {
	t.Parallel()

	got, err := parseOptionalRequirementSources(" lark,slack,lark ")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "lark" || got[1] != "slack" {
		t.Fatalf("parseOptionalRequirementSources() = %#v", got)
	}
	if _, err = parseOptionalRequirementSources("teams"); err == nil {
		t.Fatal("parseOptionalRequirementSources() accepted unsupported source")
	}
}

func TestLarkBootstrapConfigurationUsesCredentialsAsTheEnableSignal(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		appID, appSecret, publicBaseURL string
		bootstrap                       bool
		wantErr                         bool
	}{
		"public URL without Lark credentials leaves bootstrap disabled": {
			publicBaseURL: "http://8.209.206.144:8080", bootstrap: false,
		},
		"app ID without secret fails closed": {
			appID: "cli_app", publicBaseURL: "https://fusion.example", bootstrap: true, wantErr: true,
		},
		"secret without app ID fails closed": {
			appSecret: "app-secret", publicBaseURL: "https://fusion.example", bootstrap: true, wantErr: true,
		},
		"credential pair without public URL fails closed": {
			appID: "cli_app", appSecret: "app-secret", bootstrap: true, wantErr: true,
		},
		"complete configuration enables bootstrap": {
			appID: "cli_app", appSecret: "app-secret", publicBaseURL: "https://fusion.example", bootstrap: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			bootstrap, err := larkBootstrapConfiguration(test.appID, test.appSecret, test.publicBaseURL)
			if bootstrap != test.bootstrap || (err != nil) != test.wantErr {
				t.Fatalf("larkBootstrapConfiguration() = (%v, %v), want (%v, error=%v)", bootstrap, err, test.bootstrap, test.wantErr)
			}
		})
	}
}

func TestDefaultToolchainBaselineIncludesJDK17_21_25AndDigestScopedReleases(t *testing.T) {
	t.Parallel()
	digest := "sha256:" + strings.Repeat("a", 64)
	releases, profile, err := defaultToolchainBaseline("registry.example/runner@"+digest, "linux/arm64")
	if err != nil {
		t.Fatal(err)
	}
	java := map[string]bool{}
	for _, release := range releases {
		if release.RunnerImageDigest != digest || !strings.HasSuffix(release.ID, strings.Repeat("a", 12)) {
			t.Fatalf("release=%+v", release)
		}
		if release.Kind == toolchain.Java {
			java[release.Version] = true
		}
	}
	for _, version := range []string{"17.0.19", "21.0.11", "25.0.3"} {
		if !java[version] {
			t.Fatalf("missing Java %s", version)
		}
	}
	if !profile.PublicFallback || profile.ID != "public-oss" {
		t.Fatalf("profile=%+v", profile)
	}
}

func TestBuiltinSandboxCatalogBaselineScopesImmutableTemplateToProviderAndDigest(t *testing.T) {
	t.Parallel()
	digestA := "sha256:" + strings.Repeat("a", 64)
	digestB := "sha256:" + strings.Repeat("b", 64)
	agentDefinition, agentInstance, agentTemplateA := builtinSandboxCatalogBaseline("registry.example/runner", digestA, "linux/arm64")
	_, _, agentTemplateB := builtinSandboxCatalogBaseline("registry.example/runner", digestB, "linux/arm64")

	if agentDefinition.ID != "fusion-agent-sandbox" || agentInstance.ProviderID != agentDefinition.ID || agentTemplateA.ProviderID != agentDefinition.ID {
		t.Fatalf("agent baseline = %#v, %#v, %#v", agentDefinition, agentInstance, agentTemplateA)
	}
	if agentTemplateA.ID != "fusion-agent-sandbox-runner" || agentDefinition.Name != "Kubernetes Agent Sandbox" || agentInstance.Endpoint != "builtin://agent-sandbox" {
		t.Fatalf("unexpected canonical baseline: %#v %#v %#v", agentDefinition, agentInstance, agentTemplateA)
	}
	if agentTemplateA.Version == agentTemplateB.Version || agentTemplateA.Artifact.Digest != digestA || agentTemplateB.Artifact.Digest != digestB {
		t.Fatalf("digest-scoped templates = %#v, %#v", agentTemplateA, agentTemplateB)
	}
	if agentTemplateA.Artifact.Kind != sandboxcatalog.ArtifactOCIImage {
		t.Fatalf("artifact kind = %q", agentTemplateA.Artifact.Kind)
	}
}

func TestSplitDigestPinnedImageRejectsVersionTags(t *testing.T) {
	t.Parallel()
	if _, _, err := splitDigestPinnedImage("registry.example/runner:v1"); err == nil || !strings.Contains(err.Error(), "sha256 digest") {
		t.Fatalf("tag error = %v", err)
	}
	reference, digest, err := splitDigestPinnedImage("registry.example/runner@sha256:" + strings.Repeat("ab", 32))
	if err != nil || reference != "registry.example/runner" || digest != "sha256:"+strings.Repeat("ab", 32) {
		t.Fatalf("digest image = %q %q %v", reference, digest, err)
	}
}

func TestIsTrustedLocalBind(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]bool{
		"127.0.0.1:8080": true,
		"[::1]:8080":     true,
		"localhost:8080": true,
		"0.0.0.0:8080":   false,
		":8080":          false,
		"invalid":        false,
	} {
		if got := isTrustedLocalBind(address); got != want {
			t.Errorf("isTrustedLocalBind(%q) = %v, want %v", address, got, want)
		}
	}
}
