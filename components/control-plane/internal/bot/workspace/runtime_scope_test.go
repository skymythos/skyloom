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
	"google.golang.org/grpc/metadata"
)

func TestConversationRuntimeResolverRejectsMissingAndReplacementPorts(t *testing.T) {
	s := newTestService(t, "http://127.0.0.1:8081")
	if err := s.SetConversationRuntimeResolver(nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing resolver: %v", err)
	}
	resolve := func(context.Context, iam.Principal, api.Request) (RuntimeAccess, bool, error) {
		return RuntimeAccess{}, true, ErrForbidden
	}
	if err := s.SetConversationRuntimeResolver(resolve); err != nil {
		t.Fatal(err)
	}
	if err := s.SetConversationRuntimeResolver(resolve); !errors.Is(err, ErrConflict) {
		t.Fatalf("replaced authoritative router: %v", err)
	}
	if _, err := s.scopedRuntime(t.Context(), memberPrincipal(), api.Request{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("original router was lost: %v", err)
	}
}

func TestKnownGroupRouteDoesNotFallBackAfterRevocation(t *testing.T) {
	fallback := 0
	s, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) { fallback++; return RuntimeAccess{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetConversationRuntimeResolver(func(_ context.Context, p iam.Principal, q api.Request) (RuntimeAccess, bool, error) {
		if p.SubjectID != "user-1" || q.ConversationID != "group-conversation" {
			t.Fatal("lost scope")
		}
		return RuntimeAccess{}, true, ErrForbidden
	}); err != nil {
		t.Fatal(err)
	}
	_, err = s.scopedRuntime(t.Context(), memberPrincipal(), workspaceRuntimeRequest("workspace-1", "group-conversation"))
	if !errors.Is(err, ErrForbidden) || fallback != 0 {
		t.Fatalf("group failure fell back: %v %d", err, fallback)
	}
}

func TestInitialAndAcceptedGroupRequestsResolveTheirConversation(t *testing.T) {
	for _, q := range []api.Request{
		{Operation: "prepare", Value: json.RawMessage(`{"id":"group-conversation","userId":"user-1","workspaceId":"workspace-1"}`)},
		{Operation: "accept", Native: &native.RunRequest{ConversationID: "group-conversation"}},
		{Operation: "permission", ConversationID: "group-conversation"},
	} {
		if got := runtimeRequestScope(q); got.ConversationID != "group-conversation" {
			t.Fatalf("lost route: %+v", got)
		}
	}
}

func TestGroupRPCReplacesUntrustedMetadataAndReleasesRoute(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	t.Cleanup(rpc.Stop)
	api.Register(rpc, conversationRPCFunc(func(ctx context.Context, q *api.Request) (*api.Response, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		for key, want := range map[string]string{"x-fusion-group-id": "group-a", "x-fusion-user-id": "user-1", "x-fusion-runtime-generation": "7"} {
			if got := md.Get(key); len(got) != 1 || got[0] != want {
				t.Errorf("%s: %v", key, got)
			}
		}
		return &api.Response{Data: json.RawMessage(`{}`)}, nil
	}))
	go func() { _ = rpc.Serve(listener) }()
	closed := 0
	s, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		t.Fatal("personal fallback")
		return RuntimeAccess{}, ErrUnavailable
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetConversationRuntimeResolver(func(context.Context, iam.Principal, api.Request) (RuntimeAccess, bool, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7, GroupID: "group-a"}, Close: func() { closed++ }}, true, nil
	}); err != nil {
		t.Fatal(err)
	}
	client := s.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
	ctx := metadata.AppendToOutgoingContext(t.Context(), "x-fusion-group-id", "other", "x-fusion-user-id", "other", "x-fusion-runtime-generation", "1")
	_, err = client.CallAgentConversation(ctx, "user-1", api.Request{Operation: "get", WorkspaceID: "workspace-1", ConversationID: "group-conversation"})
	if err != nil || closed != 1 {
		t.Fatalf("call=%v route closes=%d", err, closed)
	}
}

func TestGroupWorkspaceHTTPRoutesBodyScopeAndPreservesActor(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Fusion-Group-Id") != "group-a" || r.Header.Get("X-Forwarded-User") != "user-1" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" {
			t.Error("lost group or actor fence")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	closed := 0
	s, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		t.Fatal("personal fallback")
		return RuntimeAccess{}, ErrUnavailable
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetConversationRuntimeResolver(func(_ context.Context, _ iam.Principal, q api.Request) (RuntimeAccess, bool, error) {
		if q.WorkspaceID != "workspace-1" || q.ConversationID != "group-conversation" {
			t.Fatalf("lost body scope: %+v", q)
		}
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: server.URL, Generation: 7, GroupID: "group-a"}, Close: func() { closed++ }}, true, nil
	}); err != nil {
		t.Fatal(err)
	}
	var result any
	_, err = s.request(t.Context(), memberPrincipal(), http.MethodPost, "/internal/v1/session-workspaces/prepare", nil, strings.NewReader(`{"workspaceId":"workspace-1","conversationId":"group-conversation"}`), &result)
	if err != nil || closed != 1 {
		t.Fatalf("request=%v closes=%d", err, closed)
	}
}

func TestRequestScopeMemoizesPersonalRuntimeAndInvalidatesOnCloseOrDetach(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	t.Cleanup(rpc.Stop)
	api.Register(rpc, conversationRPCFunc(func(_ context.Context, _ *api.Request) (*api.Response, error) {
		return &api.Response{Data: json.RawMessage(`{}`)}, nil
	}))
	go func() { _ = rpc.Serve(listener) }()

	var runtimeResolves, principalResolves int
	s, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		runtimeResolves++
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 3}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	client := s.AgentConversations(func(context.Context, string) (iam.Principal, error) {
		principalResolves++
		return memberPrincipal(), nil
	})

	scopedCtx, closeScope := WithRequestScope(t.Context())
	for range 5 {
		if _, err := client.CallAgentConversation(scopedCtx, "user-1", api.Request{Operation: "get", WorkspaceID: "workspace-1", ConversationID: "conv-1"}); err != nil {
			t.Fatalf("scoped CallAgentConversation: %v", err)
		}
	}
	if runtimeResolves != 1 || principalResolves != 1 {
		t.Fatalf("expected 1 runtime and 1 principal resolve within request scope, got runtime=%d principal=%d", runtimeResolves, principalResolves)
	}

	detachedCtx := WithoutRequestScope(scopedCtx)
	if _, err := client.CallAgentConversation(detachedCtx, "user-1", api.Request{Operation: "get", WorkspaceID: "workspace-1", ConversationID: "conv-1"}); err != nil {
		t.Fatalf("detached CallAgentConversation: %v", err)
	}
	if runtimeResolves != 2 || principalResolves != 2 {
		t.Fatalf("expected detached background context to re-resolve live authority, got runtime=%d principal=%d", runtimeResolves, principalResolves)
	}

	closeScope()
	if _, err := client.CallAgentConversation(scopedCtx, "user-1", api.Request{Operation: "get", WorkspaceID: "workspace-1", ConversationID: "conv-1"}); err != nil {
		t.Fatalf("post-close CallAgentConversation: %v", err)
	}
	if runtimeResolves != 3 || principalResolves != 3 {
		t.Fatalf("expected closed request scope to re-resolve live authority, got runtime=%d principal=%d", runtimeResolves, principalResolves)
	}
}
