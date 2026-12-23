package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemoteWorkerScopesWorkspaceAndNeverFollowsCredentialRedirect(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = true }))
	defer other.Close()
	token := strings.Repeat("t", 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Query().Get("workspaceId") != "w" {
			t.Error("missing scope or credential")
		}
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	worker, err := newTestRemoteWorker(map[string]WorkerEndpoint{"w": {URL: server.URL, Token: token}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.Get(t.Context(), "w", "run"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if leaked {
		t.Fatal("Worker token followed redirect")
	}
	if _, err = worker.Get(t.Context(), "other", "run"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("workspace fallback must not occur", err)
	}
}
func TestRemoteWorkerRequiresTLSOffLoopback(t *testing.T) {
	for _, url := range []string{"http://worker.example", "https://user:password@worker.example", "https://worker.example?token=secret"} {
		if validWorkerURL(url) {
			t.Fatal(url)
		}
	}
}

func TestRemoteCancellationPreservesWorkerReceipt(t *testing.T) {
	for _, status := range []string{"canceling", "canceled", "succeeded", "failed"} {
		t.Run(status, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodDelete || r.URL.Path != "/automation/runs/run" || r.URL.Query().Get("workspaceId") != "w" {
					t.Error("wrong cancellation request", r.URL)
				}
				json.NewEncoder(w).Encode(automation.Run{ID: "run", WorkspaceID: "w", Digest: "frozen", Status: status})
			}))
			defer server.Close()
			worker, err := newTestRemoteWorker(map[string]WorkerEndpoint{"w": {URL: server.URL, Token: strings.Repeat("t", 32)}})
			if err != nil {
				t.Fatal(err)
			}
			got, err := worker.Cancel(t.Context(), "w", "run")
			if err != nil || got.Status != status || got.Digest != "frozen" {
				t.Fatal(got, err)
			}
		})
	}
}

// Worker 的状态码和坏响应映射为服务错误；没有 Worker 的工作区不可用。
func TestRemoteWorkerMapsFailures(t *testing.T) {
	status, body := 200, "not json"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	worker, err := newTestRemoteWorker(map[string]WorkerEndpoint{"w": {URL: server.URL, Token: strings.Repeat("t", 32)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.Get(t.Context(), "w", "run"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("bad body", err)
	}
	if _, err = worker.Get(t.Context(), "other", "run"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("unknown workspace", err)
	}
	for code, want := range map[int]error{400: ErrInvalid, 401: ErrForbidden, 403: ErrForbidden, 404: ErrNotFound, 409: ErrConflict, 500: ErrUnavailable} {
		status = code
		if _, err = worker.Get(t.Context(), "w", "run"); !errors.Is(err, want) {
			t.Fatal(code, err)
		}
	}
}

// fakeCatalog 是固定的模型目录；err 非空时模拟网关不可用。
type fakeCatalog struct {
	models []WorkerModel
	err    error
}

func (c fakeCatalog) ListWorkspaceModels(context.Context, string) ([]WorkerModel, error) {
	return c.models, c.err
}

// WorkerModels 先检查读权限，再从平台网关的模型目录读取；它不需要 Worker。
func TestServiceWorkerModels(t *testing.T) {
	member := iam.Principal{SubjectID: "m", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceMember}}}
	service := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, ModelCatalog: fakeCatalog{models: []WorkerModel{{Key: "k"}}}}
	if models, err := service.WorkerModels(t.Context(), member, "w"); err != nil || len(models) != 1 {
		t.Fatal(models, err)
	}
	if _, err := service.WorkerModels(t.Context(), member, "other"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := (&Service{Agents: fixtureHubAgents{}}).WorkerModels(t.Context(), member, "w"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

// 集群内 Service 名称和回环地址可以用明文 HTTP；Sandbox 的 Worker 地址是集群内 Service。
// 其他主机必须用 TLS。
func TestWorkerURLAllowsPlaintextOnlyInsideTheCluster(t *testing.T) {
	for _, url := range []string{"http://run.fusion.svc.cluster.local:8081", "http://run.fusion.svc:8081", "http://127.0.0.1:8092", "https://worker.internal"} {
		if !validWorkerURL(url) {
			t.Fatalf("%s rejected", url)
		}
	}
	if validWorkerURL("http://worker.internal:8080") {
		t.Fatal("plain http to a non-cluster Worker was accepted")
	}
}

// newTestRemoteWorker 返回不跟随重定向的 RemoteWorker。
func newTestRemoteWorker(endpoints map[string]WorkerEndpoint) (*RemoteWorker, error) {
	return &RemoteWorker{Endpoints: endpoints, Client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Worker 拒绝时，响应正文的第一行成为 Run 失败原因的说明；不可用的响应不带说明。
func TestRemoteWorkerKeepsRejectionDetail(t *testing.T) {
	status, body := 400, "budget requires model pricing\nsecond line"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, body, status)
	}))
	defer server.Close()
	worker, err := newTestRemoteWorker(map[string]WorkerEndpoint{"w": {URL: server.URL, Token: strings.Repeat("t", 32)}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = worker.Start(t.Context(), automation.ExecuteRequest{RunID: "run", Revision: automation.Revision{Definition: automation.Definition{WorkspaceID: "w"}}})
	if !errors.Is(err, ErrInvalid) || err.Error() != "invalid Cowork request: budget requires model pricing" {
		t.Fatal(err)
	}
	if _, reason, _ := workerOutcome(automation.Run{}, err); reason != "Worker rejected the frozen run request. budget requires model pricing" {
		t.Fatal(reason)
	}
	if _, reason, _ := workerOutcome(automation.Run{}, ErrConflict); reason != "Worker rejected the frozen run request." {
		t.Fatal(reason)
	}
	status = 503
	if _, err = worker.Get(t.Context(), "w", "run"); !errors.Is(err, ErrUnavailable) || err.Error() != ErrUnavailable.Error() {
		t.Fatal(err)
	}
}
