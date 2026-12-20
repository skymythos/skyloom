package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

type frozenCloneTransport func(*http.Request) (*http.Response, error)

func (f frozenCloneTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestFrozenCloneBudgetControlsRuntimeHeaderAndRequestDeadline(t *testing.T) {
	t.Setenv(clonebudget.TimeoutEnvironment, "1m")
	transport := frozenCloneTransport(func(request *http.Request) (*http.Response, error) {
		if got := request.Header.Get(clonebudget.TimeoutHeader); got != "30m0s" {
			t.Errorf("runtime frozen budget=%q", got)
		}
		deadline, ok := request.Context().Deadline()
		if remaining := time.Until(deadline); !ok || remaining < 30*time.Minute+25*time.Second || remaining > 30*time.Minute+30*time.Second {
			t.Errorf("HTTP request frozen budget remaining=%s", remaining)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"path":"repositories/repo"}`))}, nil
	})
	service, err := New(Config{CloneHTTPClient: &http.Client{Transport: transport, Timeout: 90 * time.Second}, ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://runner.invalid", Generation: 1}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(clonebudget.TimeoutEnvironment, "invalid")
	request := RepositoryCloneRequest{WorkspaceID: "workspace-1", ConversationID: "conversation", URL: "https://example.test/repo.git", Directory: "repo", BudgetTotal: "30m"}
	if _, err = service.CloneRepository(t.Context(), memberPrincipal(), request, RepositoryCloneCredential{}); err != nil {
		t.Fatalf("frozen job used changed service configuration: %v", err)
	}
	if service.cloneClient.Timeout != 90*time.Second {
		t.Fatal("per-request frozen budget changed shared HTTP client")
	}
}

func TestCloneBudgetCannotBeInjectedThroughPublicJSON(t *testing.T) {
	var request RepositoryCloneRequest
	if err := json.Unmarshal([]byte(`{"budgetTotal":"1ms","BudgetTotal":"1ms"}`), &request); err != nil {
		t.Fatal(err)
	}
	if request.BudgetTotal != "" {
		t.Fatal("external request overwrote internal frozen budget")
	}
}

func TestInvalidFrozenCloneBudgetStopsBeforeRuntimeResolution(t *testing.T) {
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		t.Fatal("invalid frozen budget reached runtime resolution")
		return RuntimeAccess{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	request := RepositoryCloneRequest{WorkspaceID: "workspace-1", ConversationID: "conversation", URL: "https://example.test/repo.git", Directory: "repo", BudgetTotal: "invalid"}
	if _, err = service.CloneRepository(t.Context(), memberPrincipal(), request, RepositoryCloneCredential{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid frozen budget=%v", err)
	}
}
