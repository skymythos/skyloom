package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type artifactRoundTripper func(*http.Request) (*http.Response, error)

func (fn artifactRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestDynamicArtifactInstallTargetsExistingOwnedSandboxWithDefaultConfiguration(t *testing.T) {
	now := time.Now()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8", ObservedGeneration: 3}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "existing"})
	if err != nil {
		t.Fatal(err)
	}
	var uses []string
	binding := artifactruntime.Binding{Kind: "mcp", ID: "mcp-one", Version: "1.0.0", TemplateVersion: "1.0.0"}
	service.resolveArtifactConfiguration = func(_ context.Context, p identity.Principal, workspace, use string, s *artifactruntime.Selection) (artifactruntime.Payload, error) {
		if p.SubjectID != principal.SubjectID || workspace != "workspace-a" || s.EnvironmentID != "default" {
			t.Fatalf("wrong authorization context")
		}
		uses = append(uses, use)
		return artifactruntime.Payload{EnvironmentID: s.EnvironmentID, Configurations: []artifactruntime.Configuration{{Binding: binding, SnapshotID: "snapshot-one", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{"mcpServers":{"docs":{"url":"https://mcp.example","headers":{"Authorization":"never-return-secret"}}}}`)}}}, nil
	}
	calls := 0
	service.artifactInstallationClient = &http.Client{Transport: artifactRoundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "10.0.0.8:8081" || r.Header.Get("X-Forwarded-User") != "user-a" || r.Header.Get("X-Fusion-Runtime-Generation") != "3" {
			t.Fatal("wrong private runtime target")
		}
		result := artifactruntime.Installation{OperationID: "install-one", Status: "installed", Artifacts: []artifactruntime.Binding{binding}, UpdatedAt: now}
		var body []byte
		if r.Method == http.MethodPost {
			var request artifactruntime.InstallationRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			if request.OperationID != "install-one" || !strings.Contains(string(request.Payload.Configurations[0].Content), "never-return-secret") {
				t.Fatal("runtime did not receive rendered install")
			}
			body, _ = json.Marshal(result)
		} else {
			body, _ = json.Marshal(artifactruntime.InstallationList{Installations: []artifactruntime.Installation{result}})
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body))), Header: make(http.Header)}, nil
	})}
	request := InstallArtifactsRequest{ID: created.ID, WorkspaceID: "workspace-a", OperationID: "install-one", Artifacts: []artifactruntime.Binding{binding}}
	for i := 0; i < 2; i++ {
		result, err := service.InstallArtifacts(t.Context(), principal, request)
		if err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(result)
		if strings.Contains(string(encoded), "never-return-secret") {
			t.Fatal("public install result leaked secret")
		}
	}
	if len(uses) != 2 || uses[0] != uses[1] || uses[0] != "personal-install:"+created.ID+":install-one" {
		t.Fatalf("retry use IDs = %v", uses)
	}
	results, err := service.ListArtifactInstallations(t.Context(), principal, created.ID)
	if err != nil || len(results) != 1 {
		t.Fatalf("list result = %v, %v", results, err)
	}
	stored, err := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.WorkspaceReference != created.WorkspaceReference {
		t.Fatal("install changed PVC")
	}
	if calls != 3 {
		t.Fatalf("calls=%d", calls)
	}
	if _, err := service.InstallArtifacts(t.Context(), identity.Principal{SubjectID: "user-b"}, request); err == nil {
		t.Fatal("foreign owner could install")
	}
	if calls != 3 {
		t.Fatal("foreign request reached runtime")
	}
	provider.status.Ready = false
	if _, err := service.InstallArtifacts(t.Context(), principal, request); !errors.Is(err, ErrLifecycle) {
		t.Fatalf("stopped install = %v", err)
	}
	if calls != 3 {
		t.Fatal("stopped request reached runtime")
	}
}

func TestArtifactRuntimeFailureDoesNotEchoResponseSecrets(t *testing.T) {
	for code, want := range map[int]error{404: ErrArtifactInstallationUnsupported, 409: ErrArtifactInstallationConflict, 500: ErrArtifactInstallationUnavailable} {
		service := &Service{artifactInstallationClient: &http.Client{Transport: artifactRoundTripper(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader("secret-file-content"))}, nil
		})}}
		var result artifactruntime.Installation
		err := service.requestOwnedRuntimeJSON(t.Context(), identity.Principal{SubjectID: "user-a"}, "http://10.0.0.8:8081", 1, http.MethodGet, "/internal/v1/artifact-installations", nil, &result)
		if !errors.Is(err, want) || strings.Contains(err.Error(), "secret-file-content") {
			t.Fatalf("status %d error %v", code, err)
		}
	}
}

func TestReconcileArtifactsDoesNotWakeStoppedSandboxAndSyncsReadySandbox(t *testing.T) {
	now := time.Now()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.9", ObservedGeneration: 2}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	if _, syncState, err := service.ReconcileStatus(t.Context(), principal); err != nil || syncState != "no_sandbox" {
		t.Fatalf("no sandbox status = %s, err=%v", syncState, err)
	}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "stopped-env"})
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	req := artifactruntime.ReconcileRequest{Revision: 1, DesiredDigest: digest, Payload: artifactruntime.Payload{EnvironmentID: artifactruntime.DefaultEnvironmentID}}
	if _, err := service.Stop(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	provider.status.Ready = false
	ensuresBefore := provider.ensureCount
	if _, syncState, err := service.ReconcileArtifacts(t.Context(), principal, req); err != nil || syncState != "pending_sandbox" {
		t.Fatalf("stopped reconcile = %s, err=%v", syncState, err)
	}
	if provider.ensureCount != ensuresBefore {
		t.Fatalf("ReconcileArtifacts woke stopped sandbox: ensures %d -> %d", ensuresBefore, provider.ensureCount)
	}
	provider.status.Ready = true
	if _, err := service.Start(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	service.artifactInstallationClient = &http.Client{Transport: artifactRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/internal/v1/artifact-installations/reconcile" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		body, _ := json.Marshal(artifactruntime.ReconcileStatus{Revision: 1, AppliedDigest: digest, Status: artifactruntime.InstallationInstalled, UpdatedAt: now})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body))), Header: make(http.Header)}, nil
	})}
	status, syncState, err := service.ReconcileArtifacts(t.Context(), principal, req)
	if err != nil || syncState != "synced" || status.AppliedDigest != digest {
		t.Fatalf("ready reconcile = %+v state=%s err=%v", status, syncState, err)
	}
}
