package conversationworkspace

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
)

func TestGroupSessionsNeverInjectPersonalGitOrLarkCredentials(t *testing.T) {
	for _, transport := range []string{"http", "grpc"} {
		t.Run(transport, func(t *testing.T) {
			received := make(chan native.RunRequest, 1)
			endpoint := groupCredentialEndpoint(t, transport, received)
			s := newTestService(t, endpoint)
			s.agentGitCredentials = func(context.Context, iam.Principal) ([]native.GitCredential, error) {
				t.Error("group resolved personal Git credentials")
				return []native.GitCredential{{Token: "personal-secret"}}, nil
			}
			if err := s.SetConversationRuntimeResolver(func(context.Context, iam.Principal, api.Request) (RuntimeAccess, bool, error) {
				return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: endpoint, GroupID: "group-a", Generation: 7}}, true, nil
			}); err != nil {
				t.Fatal(err)
			}
			request := native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", TimeoutSeconds: 5, GitCredentials: []native.GitCredential{{Token: "caller-secret"}}, LarkCLI: []native.LarkCLIConnection{{}}}
			var err error
			if transport == "http" {
				err = s.RunAgentSession(t.Context(), memberPrincipal(), request, func(native.Event) error { return nil })
			} else {
				client := s.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
				_, err = client.CallAgentConversation(t.Context(), "user-1", api.Request{Operation: "accept", WorkspaceID: request.WorkspaceID, Native: &request, Accept: &api.Accept{}})
			}
			if err != nil {
				t.Fatal(err)
			}
			if value := <-received; len(value.GitCredentials) != 0 || len(value.LarkCLI) != 0 || value.RuntimeGeneration != 7 {
				t.Fatalf("group received credential or wrong generation: %+v", value)
			}
		})
	}
}

func groupCredentialEndpoint(t *testing.T, transport string, received chan<- native.RunRequest) string {
	t.Helper()
	if transport == "http" {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request native.RunRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			received <- request
			_ = json.NewEncoder(w).Encode(native.Event{Sequence: 1, Kind: "completed", Text: "done"})
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	t.Cleanup(server.Stop)
	api.Register(server, conversationRPCFunc(func(_ context.Context, request *api.Request) (*api.Response, error) {
		received <- *request.Native
		return &api.Response{Error: "fixture-stopped"}, nil
	}))
	go func() { _ = server.Serve(listener) }()
	return "http://" + listener.Addr().String()
}
