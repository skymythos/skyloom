package development

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	local "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestRequireDaemonBearerAllowsHealthzAndBlocksUnauthenticated(t *testing.T) {
	t.Parallel()
	token := strings.Repeat("a", 64)
	called := 0
	h := requireDaemonBearer(token, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	}))
	hz := httptest.NewRecorder()
	h.ServeHTTP(hz, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if hz.Code != http.StatusOK || called != 1 {
		t.Fatalf("healthz expected 200, got %d called=%d", hz.Code, called)
	}
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil))
	if unauth.Code != http.StatusUnauthorized || called != 1 {
		t.Fatalf("expected 401 without bearer, got %d called=%d", unauth.Code, called)
	}
	bad := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil)
	badReq.Header.Set("Authorization", "Bearer "+strings.Repeat("b", 64))
	h.ServeHTTP(bad, badReq)
	if bad.Code != http.StatusUnauthorized || called != 1 {
		t.Fatalf("expected 401 with wrong bearer, got %d called=%d", bad.Code, called)
	}
	okRec := httptest.NewRecorder()
	okReq := httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil)
	okReq.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK || called != 2 {
		t.Fatalf("expected 200 with valid bearer, got %d called=%d", okRec.Code, called)
	}
}

func TestConversationHTTPHandlerAllowsH2CGRPCWithBearerAndBlocksUnauthenticated(t *testing.T) {
	t.Parallel()
	token := strings.Repeat("a", 64)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := local.Open(filepath.Join(root, "conversations"), "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	server, err := local.NewServer(t.Context(), store, 7, conversationNativeExecutor{owner: "owner", generation: 7})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /internal/v1/runtime-activity", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler, stop := conversationHTTPHandler(mux, server, token)
	defer stop()
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()

	httpClient := httpServer.Client()
	hzResp, err := httpClient.Get(httpServer.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = hzResp.Body.Close()
	if hzResp.StatusCode != http.StatusOK {
		t.Fatalf("healthz expected 200, got %d", hzResp.StatusCode)
	}

	unauthResp, err := httpClient.Get(httpServer.URL + "/internal/v1/runtime-activity")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("runtime-activity without bearer expected 401, got %d", unauthResp.StatusCode)
	}

	authReq, err := http.NewRequest(http.MethodGet, httpServer.URL+"/internal/v1/runtime-activity", nil)
	if err != nil {
		t.Fatal(err)
	}
	authReq.Header.Set("Authorization", "Bearer "+token)
	authResp, err := httpClient.Do(authReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("runtime-activity with bearer expected 200, got %d", authResp.StatusCode)
	}

	conn, err := grpc.NewClient(httpServer.Listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	unauthCtx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	if _, err := api.Call(unauthCtx, conn, api.Request{Operation: "list", WorkspaceID: "workspace"}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated without bearer metadata, got code=%s err=%v", status.Code(err), err)
	}

	authCtx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("authorization", "Bearer "+token, "x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	res, err := api.Call(authCtx, conn, api.Request{Operation: "list", WorkspaceID: "workspace"})
	if err != nil || res.Error != "" {
		t.Fatalf("expected authenticated h2c gRPC call to succeed, got err=%v res.Error=%q", err, res.Error)
	}
}
