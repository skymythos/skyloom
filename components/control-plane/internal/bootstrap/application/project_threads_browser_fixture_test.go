package application

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

func (f *projectThreadRunnerFixture) browser(seed projectThreadSeed) {
	f.t.Helper()
	dist := os.Getenv("FUSION_PROJECT_THREADS_DIST")
	if dist == "" {
		f.t.Fatal("FUSION_PROJECT_THREADS_DIST is required for the explicit browser fixture")
	}
	if _, err := fs.Stat(os.DirFS(dist), "index.html"); err != nil {
		f.t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		f.t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(identity.WithPrincipal(r.Context(), f.owner))
		if f.browserReadOnlyInputs(w, r) {
			return
		}
		if r.URL.Path == "/api/v1/chat/events" {
			f.events.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/chat/") {
			f.handler.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.Error(w, "fixture API is unavailable", http.StatusServiceUnavailable)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if _, err := fs.Stat(os.DirFS(dist), name); err != nil {
			http.ServeFile(w, r, path.Join(dist, "index.html"))
			return
		}
		http.FileServer(http.Dir(dist)).ServeHTTP(w, r)
	})
	server := &http.Server{Handler: handler}
	f.t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	ready := map[string]any{"readyURL": "http://" + listener.Addr().String() + "/w/workspace/chat?mode=agent&project=" + seed.Project.ID + "&conversation=" + seed.Main.ID, "apiURL": "http://" + listener.Addr().String(), "workspaceId": "workspace", "owner": f.owner.SubjectID, "projectId": seed.Project.ID, "mainConversationId": seed.Main.ID, "activeThreadId": seed.First.ID, "threadIds": []string{seed.First.ID, seed.Second.ID}, "repositories": []string{"fusion-console", "agent-runner"}}
	data, _ := json.Marshal(ready)
	fmt.Fprintf(os.Stderr, "FUSION_PROJECT_THREADS_BROWSER_READY %s\n", data)
	select {
	case <-f.t.Context().Done():
	case <-time.After(30 * time.Minute):
	}
}

func (f *projectThreadRunnerFixture) browserReadOnlyInputs(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	var data any
	total := 0
	switch r.URL.Path {
	case "/api/v1/auth/me":
		data = map[string]any{"userId": f.owner.SubjectID, "displayName": "Thread 验收用户", "status": "active", "isAdmin": false, "platformRole": "member", "workspaceMemberships": []any{map[string]any{"workspaceId": "workspace", "workspaceName": "SkyBot 验收", "role": "workspace_admin"}}}
	case "/api/v1/account/onboarding-get":
		data = map[string]any{"version": 1, "revision": 1, "setupCompleted": true, "tourCompleted": true, "tourDismissed": true}
	case "/api/v1/account/profile-get":
		data = map[string]any{"userId": f.owner.SubjectID, "displayName": "Thread 验收用户", "language": "zh-CN", "theme": "light", "timezone": "Asia/Shanghai", "revision": 1, "userRevision": 1, "taskNotifications": false, "approvalNotifications": false}
	case "/api/v1/development-environment/list":
		data = projectThreadBrowserEnvironments(f.owner.SubjectID)
		total = 1
	case "/api/v1/agent-runtime/catalog":
		data = agentruntime.Catalog()
		total = len(agentruntime.Catalog())
	case "/api/v1/chat/model-list-available":
		data = map[string]any{"models": []any{map[string]any{"modelRef": map[string]any{"gatewayId": "gateway-fixture", "model": "fixture"}, "displayName": "本地测试执行器", "modelId": "fixture"}}, "defaultModelRef": map[string]any{"gatewayId": "gateway-fixture", "model": "fixture"}}
	case "/api/v1/chat/action-mode-get":
		data = map[string]any{"userDefault": map[string]any{"mode": "smart_approval", "revision": 1}, "workspaceMaximum": map[string]any{"mode": "automatic", "revision": 1}}
	case "/api/v1/capability/list", "/api/v1/user-git-credential/list", "/api/v1/agent-runtime/list":
		data = []any{}
	default:
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code": "ok", "info": "", "data": data, "total": total})
	return true
}

func TestProjectThreadBrowserInputsRemainExplicitAndReadOnly(t *testing.T) {
	t.Parallel()
	f := &projectThreadRunnerFixture{owner: identity.Principal{SubjectID: "fixture-owner"}}
	for _, path := range []string{"/api/v1/development-environment/list", "/api/v1/agent-runtime/catalog"} {
		w := httptest.NewRecorder()
		if !f.browserReadOnlyInputs(w, httptest.NewRequest(http.MethodGet, path, nil)) {
			t.Fatalf("missing input %s", path)
		}
		var envelope struct {
			Data  []json.RawMessage
			Total int
		}
		want := 1
		if path == "/api/v1/agent-runtime/catalog" {
			want = 3
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil || len(envelope.Data) != want || envelope.Total != want {
			t.Fatalf("invalid catalog %s: %s", path, w.Body.String())
		}
		if path == "/api/v1/development-environment/list" {
			var environment development.Environment
			if err := json.Unmarshal(envelope.Data[0], &environment); err != nil || !environment.Ready || environment.Generation != 7 || environment.OwnerID != "fixture-owner" || len(environment.ManagedServices) != 1 {
				t.Fatalf("environment %s", envelope.Data[0])
			}
			health := environment.ManagedServices[0].Health
			if health.State != "healthy" || health.CheckedAt == nil || time.Since(*health.CheckedAt) > time.Second {
				t.Fatalf("health %+v", health)
			}
		} else {
			remaining := map[string]bool{"pi": true, "codex": true, "deepseek": true}
			for _, raw := range envelope.Data {
				var runtime agentruntime.Descriptor
				if err := json.Unmarshal(raw, &runtime); err != nil || !remaining[runtime.RuntimeID] || len(runtime.ModelProtocols) == 0 {
					t.Fatalf("runtime %s", raw)
				}
				delete(remaining, runtime.RuntimeID)
			}
		}
	}
	for _, path := range []string{"/api/v1/agent-runtime/catalog", "/api/v1/chat/send", "/api/v1/chat/session-file-edit"} {
		w := httptest.NewRecorder()
		if f.browserReadOnlyInputs(w, httptest.NewRequest(http.MethodPost, path, nil)) || w.Body.Len() != 0 {
			t.Fatalf("fixture intercepted mutation %s", path)
		}
	}
	if f.browserReadOnlyInputs(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/chat/unknown", nil)) {
		t.Fatal("unlisted API received fixture success")
	}
}

func projectThreadBrowserEnvironments(owner string) []development.Environment {
	now := time.Now().UTC()
	return []development.Environment{{
		ID: "fixture-sandbox", OwnerID: owner, Name: "本地验收执行器", Size: "fixture", OperatingSystem: "linux",
		Status: "running", Ready: true, Generation: 7, DesiredState: "running", AgentCLIProvisioning: "configured",
		CreatedAt: now, UpdatedAt: now, LastActivityAt: now,
		ManagedServices: []development.ManagedService{{
			ID: "workspace-api", DisplayName: "本地工作空间服务", Protocol: "http", Port: 80, Exposure: "internal",
			Health: development.ManagedServiceHealth{State: "healthy", CheckedAt: &now},
		}},
	}}
}
