package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
)

func TestAgentGitCredentialsRefreshAcrossBothSessionTransports(t *testing.T) {
	for _, transport := range []string{"http", "local-grpc"} {
		t.Run(transport, func(t *testing.T) {
			var received []native.RunRequest
			var endpoint string
			if transport == "http" {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var value native.RunRequest
					if err := json.NewDecoder(r.Body).Decode(&value); err != nil {
						t.Error(err)
					}
					received = append(received, value)
					text := "中文完成"
					for _, c := range value.GitCredentials {
						for _, secret := range c.RedactionValues() {
							text += " " + secret
						}
					}
					_ = json.NewEncoder(w).Encode(native.Event{Sequence: 1, Kind: "completed", Text: text})
				}))
				defer server.Close()
				endpoint = server.URL
			} else {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				rpc := grpc.NewServer()
				defer rpc.Stop()
				api.Register(rpc, conversationRPCFunc(func(ctx context.Context, q *api.Request) (*api.Response, error) {
					if q.Operation != "accept" || q.Native == nil {
						t.Error("unexpected credential transport")
						return &api.Response{Error: "invalid"}, nil
					}
					received = append(received, *q.Native)
					// Rejected acceptance releases scoped resources immediately.
					return &api.Response{Error: "fixture-stopped-before-execution"}, nil
				}))
				go rpc.Serve(listener)
				endpoint = "http://" + listener.Addr().String()
			}
			var current []native.GitCredential
			resolutions := 0
			s, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
				return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: endpoint, Generation: 7}}, nil
			},
				AgentSessionModels: agentModelBridgeFunc(func(_ context.Context, _, _, _ string, m native.Model) (native.Model, func(), error) {
					return m, func() {}, nil
				}),
				AgentGitCredentials: func(_ context.Context, p iam.Principal) ([]native.GitCredential, error) {
					if p.SubjectID != "user-1" {
						t.Error("credential owner changed")
					}
					resolutions++
					return current, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			client := s.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
			for _, token := range []string{"personal-first", "personal-rotated", ""} {
				current = nil
				if token != "" {
					current = []native.GitCredential{{ScopeURL: "https://github.com", Username: "x-access-token", Token: token, Identity: token + "-revision"}}
				}
				request := native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", RuntimeID: "codex", TimeoutSeconds: 5,
					GitCredentials: []native.GitCredential{{ScopeURL: "https://wrong.example", Username: "wrong", Token: "caller-supplied-secret"}}}
				if transport == "http" {
					err = s.RunAgentSession(t.Context(), memberPrincipal(), request, func(e native.Event) error {
						for _, c := range current {
							for _, value := range c.RedactionValues() {
								if strings.Contains(e.Text, value) {
									t.Error("Git secret entered display event")
								}
							}
						}
						if !strings.Contains(e.Text, "中文完成") {
							t.Error("redaction corrupted normal output")
						}
						return nil
					})
				} else {
					_, err = client.CallAgentConversation(t.Context(), "user-1", api.Request{Operation: "accept", WorkspaceID: "workspace-1", Accept: &api.Accept{}, Native: &request})
				}
				if err != nil {
					t.Fatal(err)
				}
				got := received[len(received)-1].GitCredentials
				if len(got) != 0 {
					t.Fatalf("expected raw GitCredentials stripped, got %#v", got)
				}
			}
			if resolutions != 0 {
				t.Fatalf("expected 0 raw credential resolutions, got %d", resolutions)
			}
		})
	}
}

func TestAgentGitCredentialsFailureStopsExecutionAndForeignScopeDoesNotResolve(t *testing.T) {
	requests, resolutions := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(native.Event{Sequence: 1, Kind: "completed", Text: "ok"})
	}))
	defer server.Close()
	s := newTestService(t, server.URL)
	s.agentGitCredentials = func(context.Context, iam.Principal) ([]native.GitCredential, error) {
		resolutions++
		return nil, errors.New("private-upstream-error")
	}
	request := native.RunRequest{
		WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", TimeoutSeconds: 5,
		GitCredentials: []native.GitCredential{{ScopeURL: "https://github.com", Token: "caller-secret"}},
	}
	if err := s.RunAgentSession(t.Context(), memberPrincipal(), request, func(native.Event) error { return nil }); err != nil {
		t.Fatalf("expected session run without raw git creds to succeed, got %v", err)
	}
	if resolutions != 0 || requests != 1 {
		t.Fatalf("resolutions=%d requests=%d, want 0, 1", resolutions, requests)
	}
	request.WorkspaceID = "foreign"
	if err := s.RunAgentSession(t.Context(), memberPrincipal(), request, func(native.Event) error { return nil }); !errors.Is(err, ErrForbidden) || resolutions != 0 {
		t.Fatal("foreign workspace resolved a credential")
	}
}
