package agentsandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestCreateBuildsAgentSandboxWithGVisorTemplateWithoutService(t *testing.T) {
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		requests = append(requests, recordedRequest{method: request.Method, path: request.URL.Path, body: body})
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)

	adapter := newAdapter(t, server.URL)
	handle, err := adapter.createTestTask(context.Background(), kubeworkload.Task{
		ID:              "sandbox-42",
		Image:           "registry.example/fusion-runner:v1",
		RepositoryURL:   "https://github.com/SkyMythos-ai/fusion-harness.git",
		BaseBranch:      "main",
		GitProxyAddress: "control-plane.fusion.svc:8082",
		GitProxyTaskID:  "task-42",
		Env:             []sandbox.EnvVar{{Name: "LOG_LEVEL", Value: "info"}},
		SecretData:      map[string]string{"gateway-api-key": "actual-model-key"},
		SecretEnv:       []kubeworkload.SecretEnvVar{{Name: "FUSION_LLM_GATEWAY_API_KEY", SecretKey: "gateway-api-key"}},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if handle.ID != "agentsandbox:fusion/fusion-task-sandbox-42" || handle.TaskID != "sandbox-42" {
		t.Fatalf("handle = %#v", handle)
	}
	if handle.Endpoint != "" || handle.RunnerAccess.Endpoint != "" {
		t.Fatalf("endpoint = %q", handle.Endpoint)
	}
	if handle.Properties["installation"] != "fusion-local" {
		t.Fatalf("handle installation = %q", handle.Properties["installation"])
	}
	if len(requests) != 2 {
		t.Fatalf("request count = %d, want 2", len(requests))
	}
	if requests[0].method != http.MethodPost || requests[0].path != "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes" {
		t.Fatalf("sandbox request = %#v", requests[0])
	}
	if requests[1].method != http.MethodPost || requests[1].path != "/api/v1/namespaces/fusion/secrets" {
		t.Fatalf("secret request = %#v", requests[1])
	}
	if strings.Contains(string(requests[0].body), "actual-model-key") {
		t.Fatalf("Sandbox CR must contain Secret references only: %s", requests[0].body)
	}
	var secret map[string]any
	if err := json.Unmarshal(requests[1].body, &secret); err != nil {
		t.Fatal(err)
	}
	if secret["metadata"].(map[string]any)["labels"].(map[string]any)["fusion.io/installation-id"] != "fusion-local" {
		t.Fatalf("secret labels = %#v", secret["metadata"])
	}
	var value map[string]any
	if err := json.Unmarshal(requests[0].body, &value); err != nil {
		t.Fatal(err)
	}
	if value["apiVersion"] != "agents.x-k8s.io/v1beta1" || value["kind"] != "Sandbox" {
		t.Fatalf("type meta = %#v", value)
	}
	if value["metadata"].(map[string]any)["labels"].(map[string]any)["fusion.io/installation-id"] != "fusion-local" {
		t.Fatalf("Sandbox labels = %#v", value["metadata"])
	}
	spec := value["spec"].(map[string]any)
	if _, exists := spec["service"]; exists {
		t.Fatalf("per-Sandbox Service must remain disabled: %#v", spec)
	}
	podTemplate := spec["podTemplate"].(map[string]any)
	podSpec := podTemplate["spec"].(map[string]any)
	if podSpec["runtimeClassName"] != "gvisor" || podSpec["automountServiceAccountToken"] != false {
		t.Fatalf("pod spec isolation = %#v", podSpec)
	}
	containers := podSpec["containers"].([]any)
	if containers[0].(map[string]any)["name"] != "runner" {
		t.Fatalf("containers = %#v", containers)
	}
}

func TestCreateCanUseNodeDefaultRuntime(t *testing.T) {
	adapter, err := New(Config{
		APIURL:           "https://kubernetes.example",
		Namespace:        "fusion",
		InstallationID:   "fusion-local",
		DefaultImage:     "registry.example/fusion-runner:v1",
		RuntimeClassName: "default",
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	object := adapter.sandboxObject("fusion-task-default", map[string]string{"fusion.io/task-id": "task-default"}, kubeworkload.Task{ID: "sandbox-default"})
	podSpec := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
	if _, exists := podSpec["runtimeClassName"]; exists {
		t.Fatalf("node default runtime must omit runtimeClassName: %#v", podSpec)
	}
}

func TestSandboxObjectMountsPersistentDevelopmentWorkspace(t *testing.T) {
	adapter, err := New(Config{
		APIURL:         "https://kubernetes.example",
		Namespace:      "fusion",
		InstallationID: "fusion-local",
		DefaultImage:   "registry.example/fusion-runner:v1",
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	object := adapter.sandboxObject("fusion-development-user-a", map[string]string{"fusion.io/task-id": "development-user-a"}, kubeworkload.Task{ID: "development-user-a", Purpose: sandbox.PurposeDevelopment, PersistentWorkspace: &sandbox.PersistentWorkspace{Reference: "dev-user-a"}})
	podSpec := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
	securityContext := podSpec["securityContext"].(map[string]any)
	if securityContext["fsGroup"] != int64(10001) || securityContext["fsGroupChangePolicy"] != "OnRootMismatch" {
		t.Fatalf("persistent development workspace must preserve the Fusion group and avoid repeated recursive ownership changes: %#v", securityContext)
	}
	claims := 0
	for _, raw := range podSpec["volumes"].([]any) {
		volume := raw.(map[string]any)
		if volume["name"] == "workspace" || volume["name"] == "home" {
			claim, ok := volume["persistentVolumeClaim"].(map[string]any)
			if !ok || claim["claimName"] != "dev-user-a" {
				t.Fatalf("persistent volume = %#v", volume)
			}
			claims++
		}
	}
	if claims != 1 {
		t.Fatalf("persistent volume count = %d", claims)
	}
}

func TestEnsurePersistentWorkspaceCreatesLabeledPVCAndReadsItsState(t *testing.T) {
	var requests []recordedRequest
	gets := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		requests = append(requests, recordedRequest{method: request.Method, path: request.URL.Path, body: body})
		writer.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case http.MethodGet:
			gets++
			if gets == 1 {
				http.NotFound(writer, request)
				return
			}
			_, _ = writer.Write([]byte(`{"metadata":{"name":"dev-user-a","uid":"pvc-uid-a","resourceVersion":"1","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local"}},"spec":{"storageClassName":"local-path","resources":{"requests":{"storage":"50Gi"}}},"status":{"phase":"Bound"}}`))
		case http.MethodPost:
			_, _ = writer.Write([]byte(`{}`))
		default:
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	adapter, err := New(Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: "registry.example/fusion-runner:v1", PersistentWorkspaceStorageClassName: "local-path"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	status, err := adapter.EnsurePersistentWorkspace(t.Context(), sandbox.PersistentWorkspace{Reference: "dev-user-a"})
	if err != nil {
		t.Fatalf("EnsurePersistentWorkspace() error = %v", err)
	}
	if status.Reference != "dev-user-a" || status.Identity != "pvc-uid-a" || !status.Ready || status.SizeGiB != 50 || status.StorageProfile != "local-path" {
		t.Fatalf("status = %#v", status)
	}
	if len(requests) != 3 || requests[0].method != http.MethodGet || requests[0].path != "/api/v1/namespaces/fusion/persistentvolumeclaims/dev-user-a" || requests[1].method != http.MethodPost || requests[1].path != "/api/v1/namespaces/fusion/persistentvolumeclaims" || requests[2].method != http.MethodGet {
		t.Fatalf("requests = %#v", requests)
	}
	var pvc map[string]any
	if err := json.Unmarshal(requests[1].body, &pvc); err != nil {
		t.Fatal(err)
	}
	if pvc["apiVersion"] != "v1" || pvc["kind"] != "PersistentVolumeClaim" {
		t.Fatalf("PVC type meta = %#v", pvc)
	}
	metadata := pvc["metadata"].(map[string]any)
	if metadata["name"] != "dev-user-a" || metadata["labels"].(map[string]any)["fusion.io/installation-id"] != "fusion-local" {
		t.Fatalf("PVC metadata = %#v", metadata)
	}
	spec := pvc["spec"].(map[string]any)
	if spec["storageClassName"] != "local-path" || !containsString(spec["accessModes"].([]any), "ReadWriteOnce") || spec["resources"].(map[string]any)["requests"].(map[string]any)["storage"] != "50Gi" {
		t.Fatalf("PVC spec = %#v", spec)
	}
}

func TestEnsurePersistentWorkspaceFailsClosedForUnmanagedClaim(t *testing.T) {
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.Method == http.MethodPost {
			posts++
		}
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/namespaces/fusion/persistentvolumeclaims/dev-user-a" {
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
		_, _ = writer.Write([]byte(`{"metadata":{"name":"dev-user-a","labels":{"app.kubernetes.io/managed-by":"other","fusion.io/installation-id":"other"}},"status":{"phase":"Bound"}}`))
	}))
	t.Cleanup(server.Close)
	adapter, err := New(Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: "registry.example/fusion-runner:v1"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, err := adapter.EnsurePersistentWorkspace(t.Context(), sandbox.PersistentWorkspace{Reference: "dev-user-a"}); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Fatalf("EnsurePersistentWorkspace() error = %v", err)
	}
	if posts != 0 {
		t.Fatalf("unmanaged PVC must not be overwritten: posts = %d", posts)
	}
}

func TestEnsurePersistentWorkspaceReturnsEmptyDefaultStorageClassFromPVC(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/namespaces/fusion/persistentvolumeclaims/dev-user-a" {
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"metadata":{"name":"dev-user-a","uid":"pvc-uid-a","resourceVersion":"1","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local"}},"spec":{"resources":{"requests":{"storage":"50Gi"}}},"status":{"phase":"Pending"}}`))
	}))
	t.Cleanup(server.Close)
	adapter, err := New(Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: "registry.example/fusion-runner:v1"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	status, err := adapter.EnsurePersistentWorkspace(t.Context(), sandbox.PersistentWorkspace{Reference: "dev-user-a"})
	if err != nil {
		t.Fatalf("EnsurePersistentWorkspace() error = %v", err)
	}
	if status.SizeGiB != 50 || status.StorageProfile != "" || status.Ready {
		t.Fatalf("status = %#v", status)
	}
}

func TestGetPersistentWorkspaceFailsClosedForNonGiBStorageRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/namespaces/fusion/persistentvolumeclaims/dev-user-a" {
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"metadata":{"name":"dev-user-a","uid":"pvc-uid-a","resourceVersion":"1","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local"}},"spec":{"resources":{"requests":{"storage":"50G"}}},"status":{"phase":"Bound"}}`))
	}))
	t.Cleanup(server.Close)
	adapter, err := New(Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: "registry.example/fusion-runner:v1"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, err := adapter.GetPersistentWorkspace(t.Context(), "dev-user-a"); err == nil || !strings.Contains(err.Error(), "whole GiB") {
		t.Fatalf("GetPersistentWorkspace() error = %v", err)
	}
}

func TestGetPersistentWorkspaceFailsClosedWithoutKubernetesUID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"metadata":{"name":"dev-user-a","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local"}},"spec":{"storageClassName":"local-path","resources":{"requests":{"storage":"50Gi"}}},"status":{"phase":"Bound"}}`))
	}))
	t.Cleanup(server.Close)
	adapter, err := New(Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: "registry.example/fusion-runner:v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = adapter.GetPersistentWorkspace(t.Context(), "dev-user-a"); err == nil || !strings.Contains(err.Error(), "UID") {
		t.Fatalf("GetPersistentWorkspace() error = %v", err)
	}
}

func TestDeletePersistentWorkspaceIsExplicitAndDoesNotUseSandboxStop(t *testing.T) {
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		requests = append(requests, recordedRequest{method: request.Method, path: request.URL.Path, body: body})
		writer.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case http.MethodGet:
			_, _ = writer.Write([]byte(`{"metadata":{"name":"dev-user-a","uid":"pvc-uid-a","resourceVersion":"1","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local"}},"spec":{"resources":{"requests":{"storage":"50Gi"}}},"status":{"phase":"Bound"}}`))
		case http.MethodDelete:
			writer.WriteHeader(http.StatusOK)
		default:
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	adapter, err := New(Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: "registry.example/fusion-runner:v1"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := adapter.DeletePersistentWorkspace(t.Context(), "dev-user-a", "pvc-uid-a"); err != nil {
		t.Fatalf("DeletePersistentWorkspace() error = %v", err)
	}
	if len(requests) != 2 || requests[0].method != http.MethodGet || requests[1].method != http.MethodDelete || requests[1].path != "/api/v1/namespaces/fusion/persistentvolumeclaims/dev-user-a" {
		t.Fatalf("requests = %#v", requests)
	}
}

func containsString(values []any, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestProviderCreateReturnsExistingSandboxWithoutReplayingLease(t *testing.T) {
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	runner, _ := broker.Issue(t.Context(), "runner:sandbox-42", time.Minute, true, sandbox.SecretMaterial{"FUSION_RUNNER_TOKEN": []byte("runner-secret")})
	git, _ := broker.Issue(t.Context(), "git:sandbox-42", time.Minute, true, sandbox.SecretMaterial{"FUSION_GIT_TOKEN": []byte("git-secret")})
	digest := "sha256:" + strings.Repeat("a", 64)
	spec := sandbox.SandboxSpec{
		InstallationID: "fusion-local", SandboxID: "sandbox-42", TaskID: "task-42", WorkspaceID: "workspace-a", RuntimeRevision: 1, TemplateRef: "pod-template-v1",
		Bootstrap: sandbox.BootstrapPlan{
			Runtime:    sandbox.RuntimePlan{Image: "registry.example/runner@" + digest, Env: []sandbox.EnvVar{{Name: "FUSION_TASK_EGRESS_PROXY_ADDRESS", Value: "control-plane.fusion.svc:8082"}}},
			Repository: sandbox.RepositoryPlan{BaseBranch: "main", URL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseRevision: strings.Repeat("b", 40), GitLease: &git}, SecretLeases: []sandbox.SecretLeaseRef{runner, git},
			Network: sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowList, AllowedHosts: []string{"github.com:443"}}, Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: time.Minute},
		}, RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap, sandbox.FeatureRunnerAccess, sandbox.FeatureSecretLease},
	}
	objects := make(map[string][]byte)
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "/pods") {
			t.Errorf("Create must not probe or create direct Pods: %s %s", request.Method, request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case http.MethodGet:
			body, exists := objects[request.URL.Path]
			if !exists {
				http.NotFound(writer, request)
				return
			}
			_, _ = writer.Write(body)
		case http.MethodPost:
			posts++
			body, _ := io.ReadAll(request.Body)
			var object map[string]any
			_ = json.Unmarshal(body, &object)
			name := object["metadata"].(map[string]any)["name"].(string)
			objects[request.URL.Path+"/"+name] = body
			_, _ = writer.Write([]byte(`{}`))
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	adapter, err := New(Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: spec.Bootstrap.Runtime.Image, RuntimeClassName: "gvisor", SecretLeases: broker})
	if err != nil {
		t.Fatal(err)
	}
	first, err := adapter.Create(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	second, err := adapter.Create(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if first.ProviderID != "agent-sandbox" || objects["/api/v1/namespaces/fusion/pods/fusion-task-sandbox-42"] != nil {
		t.Fatal("unified provider created a direct Pod")
	}
	if posts != 4 || first.SpecDigest == "" || second.SpecDigest != first.SpecDigest {
		t.Fatalf("posts=%d handles=%#v/%#v", posts, first, second)
	}
}

func TestCreateIsIdempotentForSameTaskAndConflictsOnDifferentSpec(t *testing.T) {
	var secretCreated, sandboxCreated bool
	var stored map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/secrets"):
			if secretCreated {
				http.Error(writer, "already exists", http.StatusConflict)
				return
			}
			secretCreated = true
			_, _ = writer.Write([]byte(`{}`))
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/sandboxes"):
			if sandboxCreated {
				http.Error(writer, "already exists", http.StatusConflict)
				return
			}
			sandboxCreated = true
			if err := json.NewDecoder(request.Body).Decode(&stored); err != nil {
				t.Fatal(err)
			}
			_, _ = writer.Write([]byte(`{}`))
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/fusion-task-sandbox-42"):
			_ = json.NewEncoder(writer).Encode(stored)
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	adapter := newAdapter(t, server.URL)
	task := kubeworkload.Task{ID: "sandbox-42", Image: "runner:v1", RepositoryURL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: "main", GitProxyAddress: "control-plane.fusion.svc:8082", GitProxyTaskID: "task-42", Env: []sandbox.EnvVar{{Name: "LOG_LEVEL", Value: "info"}}}
	first, err := adapter.createTestTask(t.Context(), task)
	if err != nil {
		t.Fatalf("first Create() error = %v", err)
	}
	second, err := adapter.createTestTask(t.Context(), task)
	if err != nil {
		t.Fatalf("repeated Create() error = %v", err)
	}
	if first.Properties["specDigest"] == "" || second.Properties["specDigest"] != first.Properties["specDigest"] {
		t.Fatalf("idempotent handles = %#v / %#v", first, second)
	}
	task.Env[0].Value = "debug"
	if _, err := adapter.createTestTask(t.Context(), task); err == nil || !strings.Contains(err.Error(), "different spec") {
		t.Fatalf("conflicting Create() error = %v", err)
	}
}

func TestCreateRepairsSecretOnlyPartialCreation(t *testing.T) {
	task := kubeworkload.Task{ID: "sandbox-42", Image: "runner:v1", RepositoryURL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: "main", GitProxyAddress: "control-plane.fusion.svc:8082", GitProxyTaskID: "task-42"}
	digest, _ := taskSpecDigest(task)
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests = append(requests, request.Method+" "+request.URL.Path)
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/secrets"):
			http.Error(writer, "already exists", http.StatusConflict)
		case request.Method == http.MethodGet && strings.Contains(request.URL.Path, "/secrets/"):
			_, _ = writer.Write([]byte(`{"metadata":{"labels":{"fusion.io/installation-id":"fusion-local"},"annotations":{"fusion.io/spec-digest":"` + digest + `"}}}`))
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/sandboxes"):
			_, _ = writer.Write([]byte(`{}`))
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	if _, err := newAdapter(t, server.URL).createTestTask(t.Context(), task); err != nil {
		t.Fatalf("Create() error = %v, requests=%#v", err, requests)
	}
}

func TestCreateConflictRetainsDigestFencedSecretForConcurrentOwner(t *testing.T) {
	secretDeleted := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/secrets"):
			_, _ = writer.Write([]byte(`{}`))
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/sandboxes"):
			http.Error(writer, "already exists", http.StatusConflict)
		case request.Method == http.MethodGet:
			_, _ = writer.Write([]byte(`{"metadata":{"labels":{"fusion.io/installation-id":"fusion-local"},"annotations":{"fusion.io/spec-digest":"sha256:different"}}}`))
		case request.Method == http.MethodDelete && strings.Contains(request.URL.Path, "/secrets/"):
			secretDeleted = true
			_, _ = writer.Write([]byte(`{}`))
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	task := kubeworkload.Task{ID: "sandbox-42", Image: "runner:v1", RepositoryURL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: "main", GitProxyAddress: "control-plane.fusion.svc:8082", GitProxyTaskID: "task-42"}
	if _, err := newAdapter(t, server.URL).createTestTask(t.Context(), task); err == nil || secretDeleted {
		t.Fatalf("Create() error = %v, secretDeleted=%t", err, secretDeleted)
	}
}

func TestGetMapsAgentSandboxConditionsAndPodIP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42" {
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"status":{"podIPs":["10.244.2.37"],"conditions":[{"type":"Ready","status":"True"}]}}`))
	}))
	t.Cleanup(server.Close)

	status, err := newAdapter(t, server.URL).Get(t.Context(), testHandle())
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if status.Phase != sandbox.PhaseRunning || !status.Ready || status.Endpoint != "http://10.244.2.37:8081" || status.RunnerAccess.WebEndpoint != "http://10.244.2.37:8082" {
		t.Fatalf("status = %#v", status)
	}
}

func TestStopAndStartPatchPersistentOperatingMode(t *testing.T) {
	var modes []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPatch || request.URL.Path != "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42" {
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
		var patch struct {
			Spec struct {
				OperatingMode string `json:"operatingMode"`
			} `json:"spec"`
		}
		if err := json.NewDecoder(request.Body).Decode(&patch); err != nil {
			t.Fatal(err)
		}
		modes = append(modes, patch.Spec.OperatingMode)
		writer.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	adapter := newAdapter(t, server.URL)
	if err := adapter.Stop(t.Context(), testHandle()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if err := adapter.Start(t.Context(), testHandle()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if got, want := strings.Join(modes, ","), "Suspended,Running"; got != want {
		t.Fatalf("operating modes = %q, want %q", got, want)
	}
}

func TestRetireRuntimeWaitsForControllerOwnedPodWithoutDeletingIt(t *testing.T) {
	podReads, deletes, creates := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42":
			_, _ = writer.Write([]byte(`{"metadata":{"name":"fusion-task-sandbox-42","uid":"sandbox-uid","resourceVersion":"7","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"sandbox-42"}}}`))
		case request.Method == http.MethodPatch && request.URL.Path == "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42":
			var patch map[string]any
			if err := json.NewDecoder(request.Body).Decode(&patch); err != nil || patch["spec"].(map[string]any)["operatingMode"] != "Suspended" || patch["metadata"].(map[string]any)["resourceVersion"] != "7" {
				t.Fatalf("retirement patch=%#v err=%v", patch, err)
			}
			writer.WriteHeader(http.StatusOK)
		case request.Method == http.MethodGet && request.URL.Path == "/api/v1/namespaces/fusion/pods":
			podReads++
			if podReads == 1 {
				_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"old-runner","uid":"pod-uid","resourceVersion":"3","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"sandbox-42"},"ownerReferences":[{"uid":"sandbox-uid","controller":true}]},"status":{"phase":"Running"}}]}`))
				return
			}
			_, _ = writer.Write([]byte(`{"items":[]}`))
		case request.Method == http.MethodDelete:
			deletes++
			writer.WriteHeader(http.StatusOK)
		case request.Method == http.MethodPost:
			creates++
			writer.WriteHeader(http.StatusCreated)
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := newAdapter(t, server.URL).RetireRuntime(ctx, testHandle()); err != nil {
		t.Fatalf("RetireRuntime() error = %v", err)
	}
	if podReads < 2 || deletes != 0 || creates != 0 {
		t.Fatalf("podReads=%d deletes=%d creates=%d", podReads, deletes, creates)
	}
}

func TestRetireRuntimeIgnoresPodWithoutMatchingControllerOwner(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && strings.Contains(request.URL.Path, "/sandboxes/"):
			_, _ = writer.Write([]byte(`{"metadata":{"name":"fusion-task-sandbox-42","uid":"sandbox-uid","resourceVersion":"7","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"sandbox-42"}}}`))
		case request.Method == http.MethodPatch:
			writer.WriteHeader(http.StatusOK)
		case request.Method == http.MethodGet && request.URL.Path == "/api/v1/namespaces/fusion/pods":
			_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"unrelated","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"sandbox-42"},"ownerReferences":[{"uid":"other-sandbox","controller":true}]},"status":{"phase":"Running"}}]}`))
		case request.Method == http.MethodDelete || request.Method == http.MethodPost:
			t.Fatalf("retirement must not mutate Pods: %s", request.Method)
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := newAdapter(t, server.URL).RetireRuntime(ctx, testHandle()); err != nil {
		t.Fatalf("RetireRuntime() error = %v", err)
	}
}

func TestRetireRuntimeRequiresBoundedContext(t *testing.T) {
	if err := newAdapter(t, "https://kubernetes.example").RetireRuntime(t.Context(), testHandle()); err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("RetireRuntime() error = %v, want deadline rejection", err)
	}
}

func TestRetireRuntimeWaitsForLabeledPodWhenSandboxCRIsMissing(t *testing.T) {
	podReads := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && strings.Contains(request.URL.Path, "/sandboxes/"):
			http.NotFound(writer, request)
		case request.Method == http.MethodGet && request.URL.Path == "/api/v1/namespaces/fusion/pods":
			podReads++
			if podReads == 1 {
				_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"orphaned-old-runner","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"sandbox-42"}},"status":{"phase":"Running"}}]}`))
				return
			}
			_, _ = writer.Write([]byte(`{"items":[]}`))
		case request.Method == http.MethodPatch || request.Method == http.MethodDelete || request.Method == http.MethodPost:
			t.Fatalf("missing-CR retirement must not mutate resources: %s", request.Method)
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := newAdapter(t, server.URL).RetireRuntime(ctx, testHandle()); err != nil {
		t.Fatalf("RetireRuntime() missing CR error = %v", err)
	}
	if podReads < 2 {
		t.Fatalf("missing-CR retirement did not wait for active Pod: reads=%d", podReads)
	}
}

func TestRetireRuntimeMissingSandboxCRHonorsDeadlineWhileLabeledPodRuns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && strings.Contains(request.URL.Path, "/sandboxes/"):
			http.NotFound(writer, request)
		case request.Method == http.MethodGet && request.URL.Path == "/api/v1/namespaces/fusion/pods":
			_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"orphaned-old-runner","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"sandbox-42"}},"status":{"phase":"Running"}}]}`))
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Millisecond)
	defer cancel()
	if err := newAdapter(t, server.URL).RetireRuntime(ctx, testHandle()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RetireRuntime() missing CR error = %v, want deadline exceeded", err)
	}
}

func TestUpgradeDevelopmentRuntimePatchesSuspendedTemplateWithoutDeletingPVC(t *testing.T) {
	oldImage := "registry.example/dev@sha256:" + strings.Repeat("a", 64)
	oldInitImage := "registry.example/dev@sha256:" + strings.Repeat("d", 64)
	newImage := "registry.example/dev@sha256:" + strings.Repeat("b", 64)
	handle := testHandle()
	handle.TaskID = "dev-owner"
	handle.SpecDigest = sandbox.SpecDigest("sha256:" + strings.Repeat("c", 64))
	patches, deletes := 0, 0
	currentImage, runtimeFence := oldImage, ""
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && strings.Contains(request.URL.Path, "/sandboxes/"):
			initImage := oldInitImage
			if currentImage == newImage {
				initImage = newImage
			}
			_, _ = writer.Write([]byte(`{"metadata":{"name":"fusion-task-sandbox-42","uid":"sandbox-uid","resourceVersion":"17","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"dev-owner","fusion.io/user-id":"user-a"},"annotations":{"fusion.io/spec-digest":"` + string(handle.SpecDigest) + `","fusion.io/runtime-image-fence":"` + runtimeFence + `"}},"spec":{"operatingMode":"Suspended","podTemplate":{"spec":{"containers":[{"name":"runner","securityContext":{"seccompProfile":{"type":"RuntimeDefault"}},"image":"` + currentImage + `","volumeMounts":[{"name":"workspace","mountPath":"/workspace"}]}],"initContainers":[{"name":"development-home-init","securityContext":{"seccompProfile":{"type":"RuntimeDefault"}},"image":"` + initImage + `"}]}}}}`))
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/pods"):
			_, _ = writer.Write([]byte(`{"items":[]}`))
		case request.Method == http.MethodPatch && strings.Contains(request.URL.Path, "/sandboxes/"):
			patches++
			body, _ := io.ReadAll(request.Body)
			if !strings.Contains(string(body), newImage) || !strings.Contains(string(body), `"resourceVersion":"17"`) || strings.Contains(string(body), "persistentvolumeclaims") {
				t.Fatalf("patch=%s", body)
			}
			currentImage, runtimeFence = newImage, imageFence(newImage)
			http.Error(writer, "connection result was uncertain", http.StatusGatewayTimeout)
		case request.Method == http.MethodDelete:
			deletes++
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.String())
		}
	}))
	t.Cleanup(server.Close)
	if err := newAdapter(t, server.URL).UpgradeDevelopmentRuntime(t.Context(), handle, sandbox.DevelopmentRuntimeImages{RuntimeIsolationRevision: "RuntimeDefault", RunnerImage: oldImage, HomeInitImage: oldInitImage, ResourceUID: "sandbox-uid", ResourceVersion: "17"}, newImage); err != nil {
		t.Fatal(err)
	}
	if patches != 1 || deletes != 0 {
		t.Fatalf("patches=%d deletes=%d", patches, deletes)
	}
}

// Controller 更新停止状态会推进 resourceVersion；同一升级意图应使用最新读取版本继续 CAS。
func TestUpgradeDevelopmentRuntimeResumesAfterControllerStatusUpdate(t *testing.T) {
	oldImage := "registry.example/dev@sha256:" + strings.Repeat("a", 64)
	oldInitImage := "registry.example/dev@sha256:" + strings.Repeat("d", 64)
	newImage := "registry.example/dev@sha256:" + strings.Repeat("b", 64)
	handle := testHandle()
	handle.TaskID = "dev-owner"
	handle.SpecDigest = sandbox.SpecDigest("sha256:" + strings.Repeat("c", 64))
	patches, deletes := 0, 0
	currentImage, runtimeFence := oldImage, ""
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && strings.Contains(request.URL.Path, "/sandboxes/"):
			initImage := oldInitImage
			if currentImage == newImage {
				initImage = newImage
			}
			_, _ = writer.Write([]byte(`{"metadata":{"name":"fusion-task-sandbox-42","uid":"sandbox-uid","resourceVersion":"18","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"dev-owner","fusion.io/user-id":"user-a"},"annotations":{"fusion.io/spec-digest":"` + string(handle.SpecDigest) + `","fusion.io/runtime-image-fence":"` + runtimeFence + `"}},"spec":{"operatingMode":"Suspended","podTemplate":{"spec":{"containers":[{"name":"runner","securityContext":{"seccompProfile":{"type":"RuntimeDefault"}},"image":"` + currentImage + `","volumeMounts":[{"name":"workspace","mountPath":"/workspace"}]}],"initContainers":[{"name":"development-home-init","securityContext":{"seccompProfile":{"type":"RuntimeDefault"}},"image":"` + initImage + `"}]}}}}`))
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/pods"):
			_, _ = writer.Write([]byte(`{"items":[]}`))
		case request.Method == http.MethodPatch && strings.Contains(request.URL.Path, "/sandboxes/"):
			patches++
			body, _ := io.ReadAll(request.Body)
			if !strings.Contains(string(body), newImage) || !strings.Contains(string(body), `"resourceVersion":"18"`) || strings.Contains(string(body), "persistentvolumeclaims") {
				t.Fatalf("patch=%s", body)
			}
			currentImage, runtimeFence = newImage, imageFence(newImage)
			http.Error(writer, "connection result was uncertain", http.StatusGatewayTimeout)
		case request.Method == http.MethodDelete:
			deletes++
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.String())
		}
	}))
	t.Cleanup(server.Close)
	if err := newAdapter(t, server.URL).UpgradeDevelopmentRuntime(t.Context(), handle, sandbox.DevelopmentRuntimeImages{RuntimeIsolationRevision: "RuntimeDefault", RunnerImage: oldImage, HomeInitImage: oldInitImage, ResourceUID: "sandbox-uid", ResourceVersion: "17"}, newImage); err != nil {
		t.Fatal(err)
	}
	if patches != 1 || deletes != 0 {
		t.Fatalf("patches=%d deletes=%d", patches, deletes)
	}
}

func TestUpgradeDevelopmentRuntimeRetainsFencesAfterStatusUpdate(t *testing.T) {
	oldImage := "registry.example/dev@sha256:" + strings.Repeat("a", 64)
	newImage := "registry.example/dev@sha256:" + strings.Repeat("b", 64)
	handle := testHandle()
	handle.TaskID = "dev-owner"
	handle.SpecDigest = sandbox.SpecDigest("sha256:" + strings.Repeat("c", 64))
	for _, scenario := range []string{"replaced resource", "running", "changed source image", "pod present", "concurrent patch"} {
		t.Run(scenario, func(t *testing.T) {
			uid, mode, runnerImage := "sandbox-uid", "Suspended", oldImage
			switch scenario {
			case "replaced resource":
				uid = "replacement-uid"
			case "running":
				mode = "Running"
			case "changed source image":
				runnerImage = newImage
			}
			patches := 0
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				switch {
				case request.Method == http.MethodGet && strings.Contains(request.URL.Path, "/sandboxes/"):
					_, _ = writer.Write([]byte(`{"metadata":{"name":"fusion-task-sandbox-42","uid":"` + uid + `","resourceVersion":"18","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"dev-owner","fusion.io/user-id":"user-a"},"annotations":{"fusion.io/spec-digest":"` + string(handle.SpecDigest) + `"}},"spec":{"operatingMode":"` + mode + `","podTemplate":{"spec":{"containers":[{"name":"runner","securityContext":{"seccompProfile":{"type":"RuntimeDefault"}},"image":"` + runnerImage + `"}],"initContainers":[{"name":"development-home-init","securityContext":{"seccompProfile":{"type":"RuntimeDefault"}},"image":"` + oldImage + `"}]}}}}`))
				case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/pods"):
					if scenario == "pod present" {
						_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"old-pod"}}]}`))
					} else {
						_, _ = writer.Write([]byte(`{"items":[]}`))
					}
				case request.Method == http.MethodPatch && scenario == "concurrent patch":
					patches++
					body, _ := io.ReadAll(request.Body)
					if !strings.Contains(string(body), `"resourceVersion":"18"`) {
						t.Errorf("patch does not fence the latest read: %s", body)
					}
					// 读取之后发生的并发变更必须继续失败，不能因允许恢复而退化为无条件写入。
					http.Error(writer, "resource version conflict", http.StatusConflict)
				default:
					t.Errorf("unexpected request %s %s", request.Method, request.URL.Path)
					writer.WriteHeader(http.StatusInternalServerError)
				}
			}))
			t.Cleanup(server.Close)
			err := newAdapter(t, server.URL).UpgradeDevelopmentRuntime(t.Context(), handle, sandbox.DevelopmentRuntimeImages{RuntimeIsolationRevision: "RuntimeDefault", RunnerImage: oldImage, HomeInitImage: oldImage, ResourceUID: "sandbox-uid", ResourceVersion: "17"}, newImage)
			if err == nil {
				t.Fatal("unsafe upgrade succeeded")
			}
			if scenario == "concurrent patch" && patches != 1 {
				t.Fatalf("patches=%d, want 1", patches)
			}
		})
	}
}

func TestStartResetsOnlyTerminalPersonalDevelopmentSandbox(t *testing.T) {
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		requests = append(requests, recordedRequest{method: request.Method, path: request.URL.RequestURI(), body: body})
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-dev-42":
			_, _ = writer.Write([]byte(`{"metadata":{"name":"fusion-task-dev-42","uid":"sandbox-uid","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"dev-42","fusion.io/user-id":"user-a"}},"status":{"conditions":[{"type":"Finished","status":"True","reason":"PodSucceeded"}]}}`))
		case request.Method == http.MethodGet && request.URL.Path == "/api/v1/namespaces/fusion/pods":
			_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"terminal-pod","uid":"pod-uid","resourceVersion":"41","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"dev-42"},"ownerReferences":[{"uid":"sandbox-uid","controller":true}]},"status":{"phase":"Succeeded"}}]}`))
		case request.Method == http.MethodDelete && request.URL.Path == "/api/v1/namespaces/fusion/pods/terminal-pod":
			writer.WriteHeader(http.StatusOK)
		case request.Method == http.MethodPatch && request.URL.Path == "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-dev-42":
			writer.WriteHeader(http.StatusOK)
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.RequestURI())
		}
	}))
	t.Cleanup(server.Close)

	handle := testHandle()
	handle.TaskID = "dev-42"
	handle.Properties["sandbox"] = "fusion-task-dev-42"
	handle.ID = "agentsandbox:fusion/fusion-task-dev-42"
	if err := newAdapter(t, server.URL).Start(t.Context(), handle); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 4 {
		t.Fatalf("requests = %#v", requests)
	}
	if requests[0].method != http.MethodGet || !strings.Contains(requests[1].path, "labelSelector=app.kubernetes.io%2Fmanaged-by%3Dfusion") || requests[2].method != http.MethodDelete || requests[3].method != http.MethodPatch {
		t.Fatalf("request sequence = %#v", requests)
	}
	var deletion struct {
		Preconditions struct {
			UID             string `json:"uid"`
			ResourceVersion string `json:"resourceVersion"`
		} `json:"preconditions"`
	}
	var running struct {
		Spec struct {
			OperatingMode string `json:"operatingMode"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(requests[2].body, &deletion); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(requests[3].body, &running); err != nil {
		t.Fatal(err)
	}
	if deletion.Preconditions.UID != "pod-uid" || deletion.Preconditions.ResourceVersion != "41" || running.Spec.OperatingMode != "Running" {
		t.Fatalf("delete preconditions = %#v, running mode = %q", deletion.Preconditions, running.Spec.OperatingMode)
	}
}

func TestStartDoesNotDeleteTerminalNonDevelopmentPod(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		methods = append(methods, request.Method+" "+request.URL.Path)
		if request.Method != http.MethodPatch || request.URL.Path != "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42" {
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
		writer.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	if err := newAdapter(t, server.URL).Start(t.Context(), testHandle()); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(methods, ","), "PATCH /apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42"; got != want {
		t.Fatalf("requests = %q, want %q", got, want)
	}
}

func TestStartDoesNotResetHealthyPersonalDevelopmentSandbox(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		methods = append(methods, request.Method+" "+request.URL.Path)
		writer.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case http.MethodGet:
			_, _ = writer.Write([]byte(`{"metadata":{"name":"fusion-task-dev-42","uid":"sandbox-uid","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"dev-42","fusion.io/user-id":"user-a"}},"status":{"conditions":[{"type":"Ready","status":"True"}]}}`))
		case http.MethodPatch:
			writer.WriteHeader(http.StatusOK)
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)

	handle := testHandle()
	handle.TaskID = "dev-42"
	handle.Properties["sandbox"] = "fusion-task-dev-42"
	handle.ID = "agentsandbox:fusion/fusion-task-dev-42"
	if err := newAdapter(t, server.URL).Start(t.Context(), handle); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(methods, ","), "GET /apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-dev-42,PATCH /apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-dev-42"; got != want {
		t.Fatalf("requests = %q, want %q", got, want)
	}
}

func TestStartDeletesFailedPersonalDevelopmentPod(t *testing.T) {
	deleted := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-dev-42":
			_, _ = writer.Write([]byte(`{"metadata":{"name":"fusion-task-dev-42","uid":"sandbox-uid","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"dev-42","fusion.io/user-id":"user-a"}},"status":{"conditions":[{"type":"Finished","status":"True","reason":"PodFailed"}]}}`))
		case request.Method == http.MethodGet && request.URL.Path == "/api/v1/namespaces/fusion/pods":
			_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"failed-pod","uid":"pod-uid","resourceVersion":"41","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"dev-42"},"ownerReferences":[{"uid":"sandbox-uid","controller":true}]},"status":{"phase":"Failed"}}]}`))
		case request.Method == http.MethodDelete && request.URL.Path == "/api/v1/namespaces/fusion/pods/failed-pod":
			deleted = true
			writer.WriteHeader(http.StatusOK)
		case request.Method == http.MethodPatch:
			writer.WriteHeader(http.StatusOK)
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)

	handle := testHandle()
	handle.TaskID = "dev-42"
	handle.Properties["sandbox"] = "fusion-task-dev-42"
	handle.ID = "agentsandbox:fusion/fusion-task-dev-42"
	if err := newAdapter(t, server.URL).Start(t.Context(), handle); err != nil {
		t.Fatal(err)
	}
	if !deleted {
		t.Fatal("failed development Pod was not deleted")
	}
}

func TestStartDoesNotDeleteUnverifiedTerminalDevelopmentPod(t *testing.T) {
	for _, test := range []struct {
		name string
		pod  map[string]any
	}{
		{name: "running Pod", pod: startRecoveryPod("Running", "sandbox-uid", "fusion-local", "dev-42")},
		{name: "different controller owner", pod: startRecoveryPod("Succeeded", "other-sandbox", "fusion-local", "dev-42")},
		{name: "different installation", pod: startRecoveryPod("Succeeded", "sandbox-uid", "other-installation", "dev-42")},
		{name: "different task", pod: startRecoveryPod("Succeeded", "sandbox-uid", "fusion-local", "dev-other")},
	} {
		t.Run(test.name, func(t *testing.T) {
			deleted, patched := false, false
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				switch {
				case request.Method == http.MethodGet && request.URL.Path == "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-dev-42":
					_, _ = writer.Write([]byte(startRecoverySandbox))
				case request.Method == http.MethodGet && request.URL.Path == "/api/v1/namespaces/fusion/pods":
					if err := json.NewEncoder(writer).Encode(map[string]any{"items": []any{test.pod}}); err != nil {
						t.Fatal(err)
					}
				case request.Method == http.MethodDelete:
					deleted = true
					writer.WriteHeader(http.StatusOK)
				case request.Method == http.MethodPatch:
					patched = true
					writer.WriteHeader(http.StatusOK)
				default:
					t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
				}
			}))
			t.Cleanup(server.Close)

			if err := newAdapter(t, server.URL).Start(t.Context(), startRecoveryHandle()); err != nil {
				t.Fatal(err)
			}
			if deleted || !patched {
				t.Fatalf("deleted=%v patched=%v", deleted, patched)
			}
		})
	}
}

func TestStartTerminalDevelopmentPodDeleteOutcome(t *testing.T) {
	for _, test := range []struct {
		name       string
		deleteCode int
		wantError  bool
		wantPatch  bool
	}{
		{name: "conflict blocks resume", deleteCode: http.StatusConflict, wantError: true, wantPatch: false},
		{name: "not found permits resume", deleteCode: http.StatusNotFound, wantError: false, wantPatch: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			patched := false
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				switch {
				case request.Method == http.MethodGet && request.URL.Path == "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-dev-42":
					_, _ = writer.Write([]byte(startRecoverySandbox))
				case request.Method == http.MethodGet && request.URL.Path == "/api/v1/namespaces/fusion/pods":
					if err := json.NewEncoder(writer).Encode(map[string]any{"items": []any{startRecoveryPod("Succeeded", "sandbox-uid", "fusion-local", "dev-42")}}); err != nil {
						t.Fatal(err)
					}
				case request.Method == http.MethodDelete:
					writer.WriteHeader(test.deleteCode)
				case request.Method == http.MethodPatch:
					patched = true
					writer.WriteHeader(http.StatusOK)
				default:
					t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
				}
			}))
			t.Cleanup(server.Close)

			err := newAdapter(t, server.URL).Start(t.Context(), startRecoveryHandle())
			if (err != nil) != test.wantError || patched != test.wantPatch {
				t.Fatalf("Start() error=%v patched=%v", err, patched)
			}
		})
	}
}

const startRecoverySandbox = `{"metadata":{"name":"fusion-task-dev-42","uid":"sandbox-uid","labels":{"app.kubernetes.io/managed-by":"fusion","fusion.io/installation-id":"fusion-local","fusion.io/task-id":"dev-42","fusion.io/user-id":"user-a"}},"status":{"conditions":[{"type":"Finished","status":"True","reason":"PodSucceeded"}]}}`

func startRecoveryHandle() sandbox.Handle {
	handle := testHandle()
	handle.TaskID = "dev-42"
	handle.Properties["sandbox"] = "fusion-task-dev-42"
	handle.ID = "agentsandbox:fusion/fusion-task-dev-42"
	return handle
}

func startRecoveryPod(phase, ownerUID, installationID, taskID string) map[string]any {
	return map[string]any{
		"metadata": map[string]any{
			"name": "terminal-pod", "uid": "pod-uid", "resourceVersion": "41",
			"labels":          map[string]string{managedByLabel: "fusion", installationIDLabel: installationID, taskIDLabel: taskID},
			"ownerReferences": []map[string]any{{"uid": ownerUID, "controller": true}},
		},
		"status": map[string]string{"phase": phase},
	}
}

func TestGetMapsSuspendedSandboxWithoutResolvingPodEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42" {
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"spec":{"operatingMode":"Suspended"},"status":{"podIPs":["10.244.2.37"],"conditions":[{"type":"Ready","status":"True"}]}}`))
	}))
	t.Cleanup(server.Close)

	status, err := newAdapter(t, server.URL).Get(t.Context(), testHandle())
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if status.Phase != sandbox.PhasePending || status.Ready || status.ReasonCode != "suspended" || status.Endpoint != "" {
		t.Fatalf("suspended status = %#v", status)
	}
}

func TestGetUsesRoutableIPv6AndRejectsReadySandboxWithoutPodIP(t *testing.T) {
	responses := []string{
		`{"status":{"podIPs":["fe80::1","fd00::42"],"conditions":[{"type":"Ready","status":"True"}]}}`,
		`{"status":{"podIPs":["127.0.0.1"],"conditions":[{"type":"Ready","status":"True"}]}}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(responses[0]))
		responses = responses[1:]
	}))
	t.Cleanup(server.Close)
	adapter := newAdapter(t, server.URL)
	status, err := adapter.Get(t.Context(), testHandle())
	if err != nil || status.Endpoint != "http://[fd00::42]:8081" || status.RunnerAccess.WebEndpoint != "http://[fd00::42]:8082" {
		t.Fatalf("status=%#v error=%v", status, err)
	}
	if _, err = adapter.Get(t.Context(), testHandle()); err == nil || !strings.Contains(err.Error(), "no routable Pod IP") {
		t.Fatalf("error=%v", err)
	}
}

func TestListBindAndDeleteUseSandboxCRForRecoveryAndLifecycle(t *testing.T) {
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		requests = append(requests, recordedRequest{method: request.Method, path: request.URL.RequestURI(), body: body})
		writer.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case http.MethodGet:
			_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"fusion-task-sandbox-42","labels":{"fusion.io/task-id":"sandbox-42","fusion.io/installation-id":"fusion-local"},"annotations":{"fusion.io/task-id":"task-42","fusion.io/workspace-id":"workspace-a"}},"status":{"podIPs":["10.244.2.37"],"conditions":[{"type":"Finished","status":"True","reason":"PodSucceeded"}]}},{"metadata":{"name":"legacy-unfenced","labels":{"fusion.io/task-id":"legacy"}}}]}`))
		case http.MethodPatch:
			writer.WriteHeader(http.StatusOK)
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	adapter := newAdapter(t, server.URL)
	handles, err := adapter.List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(handles) != 1 || handles[0].Properties["installation"] != "fusion-local" || handles[0].TaskID != "sandbox-42" || handles[0].PublicTaskID != "task-42" || handles[0].WorkspaceID != "workspace-a" || handles[0].Endpoint != "http://10.244.2.37:8081" || handles[0].RunnerAccess.WebEndpoint != "http://10.244.2.37:8082" {
		t.Fatalf("handles = %#v", handles)
	}
	if err := adapter.Bind(t.Context(), handles[0], "task-42", "workspace-a"); err != nil {
		t.Fatalf("Bind() error = %v", err)
	}
	if err := adapter.Delete(t.Context(), handles[0]); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if len(requests) != 5 {
		t.Fatalf("requests = %#v", requests)
	}
	if !strings.Contains(requests[0].path, "labelSelector=app.kubernetes.io%2Fmanaged-by%3Dfusion%2Cfusion.io%2Finstallation-id%3Dfusion-local") {
		t.Fatalf("list selector = %q", requests[0].path)
	}
	if requests[1].method != http.MethodPatch || requests[1].path != "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42" || !strings.Contains(string(requests[1].body), `"fusion.io/workspace-id":"workspace-a"`) {
		t.Fatalf("bind request = %#v", requests[1])
	}
	if requests[2].method != http.MethodDelete || requests[2].path != "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42" {
		t.Fatalf("sandbox delete = %#v", requests[2])
	}
	if requests[3].method != http.MethodDelete || requests[3].path != "/api/v1/namespaces/fusion/secrets/fusion-task-sandbox-42" {
		t.Fatalf("secret delete = %#v", requests[3])
	}
	if requests[4].method != http.MethodDelete || requests[4].path != "/apis/networking.k8s.io/v1/namespaces/fusion/networkpolicies/fusion-task-sandbox-42" {
		t.Fatalf("NetworkPolicy delete = %#v", requests[4])
	}
}

func TestListUsesWorkspaceLabelBeforeSandboxIsBound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"fusion-task-sandbox-unbound","labels":{"fusion.io/task-id":"sandbox-unbound","fusion.io/workspace-id":"workspace-a","fusion.io/installation-id":"fusion-local"}},"status":{"podIPs":["10.244.2.38"]}}]}`))
	}))
	t.Cleanup(server.Close)

	handles, err := newAdapter(t, server.URL).List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(handles) != 1 || handles[0].WorkspaceID != "workspace-a" || handles[0].PublicTaskID != "" {
		t.Fatalf("unbound handles = %#v", handles)
	}
}

func TestGetMapsFinishedFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"status":{"conditions":[{"type":"Finished","status":"True","reason":"PodFailed"}]}}`))
	}))
	t.Cleanup(server.Close)

	status, err := newAdapter(t, server.URL).Get(t.Context(), testHandle())
	if err != nil || status.Phase != sandbox.PhaseFailed || status.Ready {
		t.Fatalf("status = %#v, err = %v", status, err)
	}
}

func TestGetMapsFinishedSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"status":{"conditions":[{"type":"Finished","status":"True","reason":"PodSucceeded"}]}}`))
	}))
	t.Cleanup(server.Close)

	status, err := newAdapter(t, server.URL).Get(t.Context(), testHandle())
	if err != nil || status.Phase != sandbox.PhaseSucceeded || status.Ready {
		t.Fatalf("status = %#v, err = %v", status, err)
	}
}

func TestNewRejectsUnsafeConfiguration(t *testing.T) {
	for _, config := range []Config{
		{},
		{APIURL: "https://kubernetes.example", Namespace: "bad/namespace", DefaultImage: "runner:v1"},
		{APIURL: "https://kubernetes.example", Namespace: "fusion"},
		{APIURL: "https://kubernetes.example", Namespace: "fusion", DefaultImage: "runner:v1", RuntimeClassName: "not/a-runtime"},
		{APIURL: "https://kubernetes.example", Namespace: "fusion", DefaultImage: "runner:v1", RuntimeClassName: "gvisor"},
		{APIURL: "https://kubernetes.example", Namespace: "fusion", DefaultImage: "runner:v1", RuntimeClassName: "gvisor", InstallationID: "not/a-valid-id"},
	} {
		if _, err := New(config); err == nil {
			t.Fatalf("New(%#v) error = nil", config)
		}
	}
}

func TestSealSecretsIsIdempotentAndOnlyDeletesTaskSecret(t *testing.T) {
	var request recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
		request = recordedRequest{method: incoming.Method, path: incoming.URL.Path}
		writer.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	if err := newAdapter(t, server.URL).SealSecrets(t.Context(), testHandle()); err != nil {
		t.Fatalf("SealSecrets() error = %v", err)
	}
	if request.method != http.MethodDelete || request.path != "/api/v1/namespaces/fusion/secrets/fusion-task-sandbox-42" {
		t.Fatalf("request = %#v", request)
	}
}

func TestMarkRetentionPatchesSandboxAnnotations(t *testing.T) {
	var request recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
		body, _ := io.ReadAll(incoming.Body)
		request = recordedRequest{method: incoming.Method, path: incoming.URL.Path, body: body}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)

	terminalAt := time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)
	if err := newAdapter(t, server.URL).MarkRetention(t.Context(), testHandle(), terminalAt, terminalAt.Add(7*24*time.Hour)); err != nil {
		t.Fatalf("MarkRetention() error = %v", err)
	}
	if request.method != http.MethodPatch || request.path != "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42" {
		t.Fatalf("request = %#v", request)
	}
	if !strings.Contains(string(request.body), `"fusion.io/terminal-at":"2026-08-12T10:00:00Z"`) || !strings.Contains(string(request.body), `"fusion.io/retain-until":"2026-08-19T10:00:00Z"`) {
		t.Fatalf("patch body = %s", request.body)
	}
	if err := newAdapter(t, server.URL).MarkRetention(t.Context(), testHandle(), terminalAt, terminalAt); err == nil {
		t.Fatal("MarkRetention() accepted a non-increasing retention deadline")
	}
}

func TestInClusterConfigUsesServiceAccountCredentialsAndRuntimeClass(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	certificate := server.Certificate()
	if certificate == nil {
		t.Fatal("TLS server did not provide a certificate")
	}
	directory := t.TempDir()
	if err := os.WriteFile(directory+"/token", []byte("service-account-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(directory+"/ca.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	previous := serviceAccountDirectory
	serviceAccountDirectory = directory
	t.Cleanup(func() { serviceAccountDirectory = previous })
	address := strings.TrimPrefix(server.URL, "https://")
	host, port, ok := strings.Cut(address, ":")
	if !ok {
		t.Fatalf("TLS server address = %q", address)
	}
	t.Setenv("KUBERNETES_SERVICE_HOST", host)
	t.Setenv("KUBERNETES_SERVICE_PORT_HTTPS", port)

	config, err := InClusterConfig("fusion", "registry.example/fusion-runner:v1", "kata", "fusion-local")
	if err != nil {
		t.Fatalf("InClusterConfig() error = %v", err)
	}
	if config.APIURL != server.URL || config.Namespace != "fusion" || config.DefaultImage != "registry.example/fusion-runner:v1" || config.RuntimeClassName != "kata" || config.InstallationID != "fusion-local" || config.BearerToken != "service-account-token" || config.HTTPClient == nil {
		t.Fatalf("config = %#v", config)
	}
}

type recordedRequest struct {
	method string
	path   string
	body   []byte
}

func newAdapter(t *testing.T, apiURL string) *Adapter {
	t.Helper()
	adapter, err := New(Config{APIURL: apiURL, Namespace: "fusion", DefaultImage: "runner:v1", InstallationID: "fusion-local"})
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func (adapter *Adapter) createTestTask(ctx context.Context, task kubeworkload.Task) (sandbox.Handle, error) {
	digest, err := taskSpecDigest(task)
	if err != nil {
		return sandbox.Handle{}, err
	}
	return adapter.createTask(ctx, task, digest)
}

func testHandle() sandbox.Handle {
	return sandbox.Handle{ID: "agentsandbox:fusion/fusion-task-sandbox-42", ProviderID: "agent-sandbox", TaskID: "sandbox-42", Properties: map[string]string{"namespace": "fusion", "installation": "fusion-local", "sandbox": "fusion-task-sandbox-42", "secret": "fusion-task-sandbox-42"}}
}

func TestOperationsRejectHandleFromAnotherInstallation(t *testing.T) {
	adapter := newAdapter(t, "https://kubernetes.example")
	handle := testHandle()
	handle.Properties["installation"] = "other-installation"
	if err := adapter.Delete(t.Context(), handle); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Fatalf("Delete() error = %v, want installation fencing rejection", err)
	}
}

func taskSpecDigest(task kubeworkload.Task) (string, error) {
	if task.Annotations != nil {
		annotations := make(map[string]string, len(task.Annotations))
		for key, value := range task.Annotations {
			if key != kubeworkload.SpecDigestKey {
				annotations[key] = value
			}
		}
		task.Annotations = annotations
	}
	payload, err := json.Marshal(task)
	if err != nil {
		return "", fmt.Errorf("encode task spec: %w", err)
	}
	digest := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}
