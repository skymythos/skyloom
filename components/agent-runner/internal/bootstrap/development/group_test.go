package development

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/lifecycle"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func newTestGroupHost(t *testing.T) *groupHost {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	script := writeNativeConversationFixture(t, root)
	cfg := groupConfig{id: "group-a", environment: "environment-a", generation: 7, root: filepath.Join(root, "actors"), workdir: filepath.Join(root, "group"), sessions: agentsession.Config{NativeFactory: acpbot.New, Commands: map[string][]string{"codex": {"python3", script}, "claude": {"python3", script}}}}
	host, err := newGroupHost(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	return host
}

func groupIncoming(ctx context.Context, user string) context.Context {
	return metadata.NewIncomingContext(ctx, metadata.Pairs("x-fusion-group-id", "group-a", "x-fusion-user-id", user, "x-fusion-runtime-generation", "7"))
}

func TestGroupIdentityRejectedBeforeActorCreation(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	cases := []metadata.MD{
		metadata.Pairs("x-fusion-group-id", "group-a", "x-fusion-user-id", "group-a", "x-fusion-runtime-generation", "7"),
		metadata.Pairs("x-fusion-user-id", "alice", "x-fusion-runtime-generation", "7"),
		metadata.Pairs("x-fusion-group-id", "wrong", "x-fusion-user-id", "alice", "x-fusion-runtime-generation", "7"),
		metadata.Pairs("x-fusion-group-id", "group-a", "x-fusion-user-id", "alice", "x-fusion-runtime-generation", "6"),
		metadata.Pairs("x-fusion-group-id", "group-a", "x-fusion-user-id", "alice", "x-fusion-user-id", "bob", "x-fusion-runtime-generation", "7"),
		metadata.Pairs("x-fusion-group-id", "group-a", "x-fusion-user-id", "../bob", "x-fusion-runtime-generation", "7"),
		metadata.Pairs("x-fusion-group-id", "group-a", "x-fusion-user-id", "alice,bob", "x-fusion-runtime-generation", "7"),
	}
	for _, md := range cases {
		_, err := host.Call(metadata.NewIncomingContext(t.Context(), md), &api.Request{Operation: "list", WorkspaceID: "workspace"})
		if status.Code(err) != codes.PermissionDenied {
			t.Fatalf("identity accepted: %v", err)
		}
	}
	entries, err := os.ReadDir(host.cfg.root)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".fusion" {
		t.Fatalf("rejected request created actors: %v %v", entries, err)
	}
}

func TestGroupConcurrentCreationAndShutdown(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	const count = 12
	actors := make(chan *groupActor, count)
	var wg sync.WaitGroup
	for range count {
		wg.Go(func() {
			actor, _, release, err := host.actor(t.Context(), "alice")
			if err != nil {
				t.Error(err)
				return
			}
			defer release()
			actors <- actor
		})
	}
	wg.Wait()
	close(actors)
	first := <-actors
	for actor := range actors {
		if actor != first {
			t.Fatal("duplicate actor host")
		}
	}
	actor, ctx, release, err := host.actor(t.Context(), "alice")
	if err != nil || actor != first {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { host.Close(); close(closed) }()
	<-ctx.Done()
	select {
	case <-closed:
		t.Fatal("closed before admitted request released")
	default:
	}
	release()
	<-closed
	host.Close()
	if _, _, _, err := host.actor(t.Context(), "bob"); err == nil {
		t.Fatal("created actor after shutdown")
	}
}

func newTestGroupHTTPServer(t *testing.T, host *groupHost) *httptest.Server {
	t.Helper()
	handler, stop := host.handler()
	server := httptest.NewUnstartedServer(handler)
	server.Config = newGroupHTTPServer("", handler)
	server.Start()
	t.Cleanup(func() { stop(); server.Close() })
	return server
}

func TestGroupHTTPServerPreservesHTTP1(t *testing.T) {
	t.Parallel()
	server := newTestGroupHTTPServer(t, newTestGroupHost(t))
	response, err := server.Client().Get(server.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || response.ProtoMajor != 1 {
		t.Fatalf("HTTP/1 health check unavailable: %s %s", response.Status, response.Proto)
	}
}

func TestGroupLocalRPCPreservesActorStoreOwner(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	server := newTestGroupHTTPServer(t, host)
	client, err := grpc.NewClient(server.Listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("close group RPC client: %v", err)
		}
	}()
	for _, user := range []string{"alice", "bob"} {
		ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-group-id", "group-a", "x-fusion-user-id", user, "x-fusion-runtime-generation", "7"))
		data, _ := json.Marshal(api.Conversation{ID: "conversation", WorkspaceID: "workspace", UserID: user, Type: "agent_session", RuntimeID: "claude", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 7})
		result, err := api.Call(ctx, client, api.Request{Operation: "prepare", WorkspaceID: "workspace", Value: data})
		if err != nil || result.Error != "" {
			t.Fatalf("prepare %s: %v %+v", user, err, result)
		}
		binding, err := host.actors[user].store.Binding(t.Context(), "workspace", "conversation")
		if err != nil || binding.UserID != user {
			t.Fatalf("wrong owner: %+v %v", binding, err)
		}
	}
	wrong := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-group-id", "other", "x-fusion-user-id", "eve", "x-fusion-runtime-generation", "7"))
	if _, err := api.Call(wrong, client, api.Request{Operation: "list", WorkspaceID: "workspace"}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("wrong group: %v", err)
	}
}

func TestGroupHTTPIdentityAndResourceActivity(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	for _, test := range []struct {
		group, user, generation string
		want                    int
	}{
		{"wrong", "alice", "7", 403}, {"group-a", "alice", "6", 403}, {"group-a", "alice,bob", "7", 403}, {"group-a", "group-a", "7", 200}, {"group-a", "alice", "7", 403},
	} {
		request := httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil)
		request.Header.Set("X-Fusion-Group-Id", test.group)
		request.Header.Set("X-Forwarded-User", test.user)
		request.Header.Set("X-Fusion-Runtime-Generation", test.generation)
		response := httptest.NewRecorder()
		host.serveHTTP(response, request)
		if response.Code != test.want {
			t.Fatalf("%+v: %d %s", test, response.Code, response.Body.String())
		}
	}
	if len(host.actors) != 0 {
		t.Fatal("resource activity created actor")
	}
	response := httptest.NewRecorder()
	host.serveHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if response.Code != 200 {
		t.Fatal(response.Code)
	}
}

func TestGroupHTTPPostRestore(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	script := writeNativeConversationFixture(t, root)
	credDir := filepath.Join(root, "creds")
	cfg := groupConfig{
		id: "group-a", environment: "environment-a", generation: 7,
		root: filepath.Join(root, "actors"), workdir: filepath.Join(root, "group"),
		credentialDir: credDir,
		sessions:      agentsession.Config{NativeFactory: acpbot.New, Commands: map[string][]string{"codex": {"python3", script}, "claude": {"python3", script}}},
	}
	host, err := newGroupHost(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)

	doPost := func(group, user, gen, method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, lifecycle.PostRestorePath, bytes.NewBufferString(body))
		r.Header.Set("X-Fusion-Group-Id", group)
		r.Header.Set("X-Forwarded-User", user)
		r.Header.Set("X-Fusion-Runtime-Generation", gen)
		w := httptest.NewRecorder()
		host.serveHTTP(w, r)
		return w
	}

	if w := doPost("group-a", "alice", "7", http.MethodPost, `{"restoreEpoch":1}`); w.Code != http.StatusForbidden {
		t.Fatalf("non-group owner status = %d, want 403", w.Code)
	}
	if w := doPost("group-a", "group-a", "7", http.MethodGet, ""); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", w.Code)
	}
	if w := doPost("group-a", "group-a", "7", http.MethodPost, `{"restoreEpoch":2,"credentials":{"GROUP_SECRET":"ok"}}`); w.Code != http.StatusOK {
		t.Fatalf("POST status = %d: %s", w.Code, w.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(credDir, "GROUP_SECRET")); err != nil || string(data) != "ok" {
		t.Fatalf("credential = %q, %v", string(data), err)
	}
	if w := doPost("group-a", "group-a", "7", http.MethodPost, `{"restoreEpoch":1}`); w.Code != http.StatusConflict {
		t.Fatalf("stale epoch status = %d, want 409", w.Code)
	}
	if len(host.actors) != 0 {
		t.Fatal("post-restore created actor")
	}
}
