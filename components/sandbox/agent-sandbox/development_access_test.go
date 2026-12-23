package agentsandbox

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kuberest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestDevelopmentSandboxStatusReportsPodAndAllocatedNodePort(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(request.URL.Path, "/sandboxes/"):
			_, _ = writer.Write([]byte(`{"status":{"podIPs":["10.244.2.37"],"conditions":[{"type":"Ready","status":"True"}]}}`))
		case strings.Contains(request.URL.Path, "/services/"):
			_, _ = writer.Write([]byte(`{"spec":{"ports":[{"name":"workspace-api","port":8081},{"name":"terminal","port":17681},{"name":"app","port":9090,"nodePort":30990}]}}`))
		default:
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	adapter, err := New(Config{APIURL: server.URL, Namespace: "fusion", DefaultImage: "runner:v1", InstallationID: "fusion-local", AdvertisedNodeHost: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	handle := testHandle()
	handle.PublicTaskID = "development:metadata"
	status, err := adapter.Get(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	if status.PodIP != "10.244.2.37" || status.Access["workspace-api"].Host != "10.244.2.37" || status.Access["workspace-api"].Port != 8081 || status.Access["terminal"].Host != "10.244.2.37" || status.Access["terminal"].Port != 17681 || status.Access["app"].Host != "127.0.0.1" || status.Access["app"].Port != 30990 || status.Access["app"].Scope != "node" {
		t.Fatalf("status = %#v", status)
	}
}

func TestAccessServiceUsesNodePortOnlyWhenRequested(t *testing.T) {
	object := kuberest.AccessServiceObject("dev-a", map[string]string{taskIDLabel: "dev-a", installationIDLabel: "fusion-local"}, []sandbox.AccessPort{{Name: "workspace-api", Port: 8081, Exposure: sandbox.AccessInternal}, {Name: "terminal", Port: 17681, Exposure: sandbox.AccessInternal}, {Name: "app", Port: 9090, Exposure: sandbox.AccessNode}})
	spec := object["spec"].(map[string]any)
	if spec["type"] != "NodePort" || len(spec["ports"].([]any)) != 3 {
		t.Fatalf("service = %#v", object)
	}
}
