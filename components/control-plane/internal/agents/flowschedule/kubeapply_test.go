package flowschedule

import (
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeKube records the requests the client sends and answers from a table.
type fakeKube struct {
	mu       sync.Mutex
	requests []string
	bodies   []string
	status   map[string]int
	list     string
}

func (f *fakeKube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	f.bodies = append(f.bodies, string(body))
	status := f.status[r.Method+" "+r.URL.Path]
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer token-1" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if status != 0 {
		http.Error(w, "refused", status)
		return
	}
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, f.list)
		return
	}
	_, _ = io.WriteString(w, "{}")
}

func newTestKubeClient(t *testing.T, fake *fakeKube) *KubeClient {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return &KubeClient{baseURL: server.URL, namespace: "fusion", token: "token-1", client: server.Client()}
}

func TestKubeClientAppliesEveryObjectWithServerSideApply(t *testing.T) {
	fake := &fakeKube{}
	client := newTestKubeClient(t, fake)
	objects, err := Render(goldenRequest())
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Apply(t.Context(), objects); err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 6 || !strings.HasPrefix(fake.requests[5], "PATCH /apis/batch/v1/namespaces/fusion/cronjobs/"+FlowTargetID("w", "report")+"?") ||
		!strings.Contains(fake.requests[5], "fieldManager=fusion-routines") || !strings.Contains(fake.requests[5], "force=true") {
		t.Fatalf("requests = %#v", fake.requests)
	}
	var sent map[string]any
	if err = json.Unmarshal([]byte(fake.bodies[0]), &sent); err != nil || sent["kind"] != "Secret" {
		t.Fatalf("first body = %q, %v", fake.bodies[0], err)
	}
	if err = client.Apply(t.Context(), []map[string]any{{"kind": "Secret"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an object without a name was applied: %v", err)
	}
	unknown := []map[string]any{{"kind": "Pod", "metadata": map[string]any{"name": "x", "namespace": "fusion"}}}
	if err = client.Apply(t.Context(), unknown); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an unknown kind was applied: %v", err)
	}
	fake.status = map[string]int{"PATCH /api/v1/namespaces/fusion/secrets/" + FlowTargetID("w", "report"): http.StatusConflict}
	if err = client.Apply(t.Context(), objects); err == nil || !strings.Contains(err.Error(), "kubernetes HTTP 409") {
		t.Fatalf("a refused apply was not reported: %v", err)
	}
}

// 回收按标签删除一个目标的全部对象；对象已经不存在时不算失败。
func TestKubeClientDeletesATargetByLabelAndToleratesMissingObjects(t *testing.T) {
	fake := &fakeKube{status: map[string]int{"DELETE /api/v1/namespaces/fusion/secrets": http.StatusNotFound}}
	client := newTestKubeClient(t, fake)
	if err := client.DeleteTarget(t.Context(), "acr-1", "fusion"); err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != len(targetKinds) || !strings.HasPrefix(fake.requests[0], "DELETE /apis/batch/v1/namespaces/fusion/cronjobs?") ||
		!strings.Contains(fake.requests[0], "labelSelector=fusion.io%2Fagent-cowork-routine%3Dacr-1") {
		t.Fatalf("requests = %#v", fake.requests)
	}
	fake.status = map[string]int{"DELETE /apis/batch/v1/namespaces/fusion/cronjobs": http.StatusInternalServerError}
	if err := client.DeleteTarget(t.Context(), "acr-1", "fusion"); err == nil {
		t.Fatal("a failed delete was not reported")
	}
}

// 列表只读带目标标签的 CronJob；手工渲染的生产者没有目标标签，被忽略。
func TestKubeClientListsTargetIDsFromLabelledCronJobs(t *testing.T) {
	fake := &fakeKube{list: `{"items":[{"metadata":{"labels":{"fusion.io/agent-cowork-routine":"fusion-flow-a"}}},
{"metadata":{"labels":{"fusion.io/agent-cowork-routine":"fusion-flow-a"}}},{"metadata":{"labels":{}}},
{"metadata":{"labels":{"fusion.io/agent-cowork-routine":"acr-1"}}}]}`}
	client := newTestKubeClient(t, fake)
	ids, err := client.ListTargetIDs(t.Context(), "fusion")
	if err != nil || len(ids) != 2 || ids[0] != "fusion-flow-a" || ids[1] != "acr-1" {
		t.Fatalf("ids = %#v, %v", ids, err)
	}
	if !strings.Contains(fake.requests[0], "labelSelector=app.kubernetes.io%2Fname%3Dcowork-event-producer") {
		t.Fatalf("requests = %#v", fake.requests)
	}
	fake.status = map[string]int{"GET /apis/batch/v1/namespaces/fusion/cronjobs": http.StatusNotFound}
	if _, err = client.ListTargetIDs(t.Context(), "fusion"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	client.baseURL = "http://127.0.0.1:1"
	if _, err = client.ListTargetIDs(t.Context(), "fusion"); err == nil {
		t.Fatal("an unreachable cluster was not reported")
	}
}

// 客户端只从 Pod 的服务账号构造；缺少任何一项时失败，不退回到未认证的客户端。
func TestNewInClusterKubeClientReadsTheServiceAccount(t *testing.T) {
	directory := t.TempDir()
	original := serviceAccountPath
	t.Cleanup(func() { serviceAccountPath = original })
	serviceAccountPath = directory
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if _, err := NewInClusterKubeClient(); err == nil {
		t.Fatal("a client was built outside a cluster")
	}
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT_HTTPS", "")
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(directory, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, missing := range []string{"token", "ca.crt", "namespace"} {
		if _, err := NewInClusterKubeClient(); err == nil {
			t.Fatalf("a client was built without %s", missing)
		}
		write(missing, map[string]string{"token": " token-1\n", "ca.crt": "not a certificate", "namespace": "agents\n"}[missing])
	}
	if _, err := NewInClusterKubeClient(); err == nil {
		t.Fatal("an invalid CA was accepted")
	}
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	write("ca.crt", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})))
	client, err := NewInClusterKubeClient()
	if err != nil {
		t.Fatal(err)
	}
	if client.DefaultNamespace() != "agents" || client.token != "token-1" || client.baseURL != "https://10.0.0.1:443" {
		t.Fatalf("client = %#v", client)
	}
}
