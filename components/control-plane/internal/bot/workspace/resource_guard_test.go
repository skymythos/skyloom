package conversationworkspace

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type deniedResource struct{ calls int }

func (g *deniedResource) ValidateConversation(context.Context, iam.Principal, api.Request) error {
	g.calls++
	return ErrUnavailable
}
func (g *deniedResource) ValidateWorkspace(context.Context, iam.Principal, string, url.Values, []byte) error {
	g.calls++
	return ErrUnavailable
}

func TestRetiredResourceNeverResolvesCloudTransport(t *testing.T) {
	resolved := false
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		resolved = true
		return RuntimeAccess{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.SetResourceGuard(nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	guard := &deniedResource{}
	if err := service.SetResourceGuard(guard); err != nil {
		t.Fatal(err)
	}
	principal := memberPrincipal()
	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return principal, nil })
	if _, err := client.CallAgentConversation(t.Context(), principal.SubjectID, api.Request{Operation: "get", WorkspaceID: "workspace-1", ConversationID: "retired"}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	query := url.Values{"workspaceId": {"workspace-1"}, "conversationId": {"retired"}}
	if _, err := service.request(t.Context(), principal, http.MethodGet, "/internal/v1/session-workspaces/files", query, nil, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if err := service.cloneRequest(t.Context(), principal, strings.NewReader(`{"workspaceId":"workspace-1","conversationId":"retired"}`), nil, RepositoryCloneRequest{ProgressID: "clone"}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if resolved || guard.calls != 3 {
		t.Fatalf("resolved=%v checks=%d", resolved, guard.calls)
	}
}

func TestResourceGuardRejectsOversizedBodyBeforeCloudAccess(t *testing.T) {
	service := &Service{guard: &deniedResource{}}
	payload := strings.Repeat("x", (12<<20)+1)
	if _, err := service.request(t.Context(), memberPrincipal(), http.MethodPost, "/write", nil, strings.NewReader(payload), nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := service.cloneRequest(t.Context(), memberPrincipal(), strings.NewReader(payload), nil, RepositoryCloneRequest{ProgressID: "clone"}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
