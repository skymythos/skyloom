package conversationworkspace

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

func TestConfiguredCloneBudgetReachesRuntimeWithoutExtendingReads(t *testing.T) {
	t.Setenv(clonebudget.TimeoutEnvironment, "15m")
	t.Setenv("FUSION_GIT_CLONE_IDLE_TIMEOUT", "5m")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(clonebudget.TimeoutHeader) != "45m0s" {
			t.Errorf("clone total budget header=%v", r.Header)
		}
		if r.Header.Get("X-Fusion-Git-Clone-Idle-Timeout") != "" {
			t.Errorf("removed silence budget propagated: %v", r.Header)
		}
		_, _ = w.Write([]byte(`{"path":"repositories/repo"}`))
	}))
	defer server.Close()
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: server.URL, Generation: 1}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if service.cloneClient.Timeout != 15*time.Minute+30*time.Second || service.client.Timeout != 10*time.Second {
		t.Fatalf("clone=%s read=%s", service.cloneClient.Timeout, service.client.Timeout)
	}
	if err := service.cloneRequest(t.Context(), memberPrincipal(), strings.NewReader(`{}`), &RepositoryCloneResult{}, RepositoryCloneRequest{ProgressID: "progress-1", BudgetTotal: "45m"}); err != nil {
		t.Fatal(err)
	}
}
