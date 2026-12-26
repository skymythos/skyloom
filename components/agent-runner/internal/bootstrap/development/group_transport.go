package development

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func (h *groupHost) authenticate(group, user, generation []string) (string, bool) {
	if len(group) != 1 || group[0] != h.cfg.id || len(user) != 1 || !validGroupIdentity(user[0]) || len(generation) != 1 || generation[0] != strconv.FormatUint(h.cfg.generation, 10) {
		return "", false
	}
	return user[0], true
}

func (h *groupHost) Call(ctx context.Context, request *api.Request) (*api.Response, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	user, ok := h.authenticate(md.Get("x-fusion-group-id"), md.Get("x-fusion-user-id"), md.Get("x-fusion-runtime-generation"))
	if !ok || user == h.cfg.id || !h.groupContextMatches(request) {
		return nil, status.Error(codes.PermissionDenied, "group, actor or generation mismatch")
	}
	if request != nil && request.Native != nil {
		request.Native.GitCredentials = nil
		request.Native.MCPServers = nil
	}
	actor, requestCtx, release, err := h.actor(ctx, user)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "group actor unavailable")
	}
	defer release()
	return actor.server.Call(requestCtx, request)
}

func (h *groupHost) groupContextMatches(request *api.Request) bool {
	if request == nil || request.GroupContext == nil {
		return true
	}
	operation := request.GroupContext
	if operation.GroupChatID != "" && operation.GroupChatID != h.cfg.id {
		return false
	}
	return operation.Snapshot == nil || operation.Snapshot.GroupChatID == h.cfg.id
}

func (h *groupHost) handler(daemonToken ...string) (http.Handler, func()) {
	var opts []grpc.ServerOption
	opts = append(opts, grpc.MaxRecvMsgSize(api.MaxMessageBytes), grpc.MaxSendMsgSize(api.MaxMessageBytes))
	httpFallback := http.Handler(http.HandlerFunc(h.serveHTTP))
	if len(daemonToken) > 0 && daemonToken[0] != "" {
		opts = append(opts, grpc.UnaryInterceptor(unaryDaemonAuthInterceptor(daemonToken[0])), grpc.StreamInterceptor(streamDaemonAuthInterceptor(daemonToken[0])))
		httpFallback = requireDaemonBearer(daemonToken[0], httpFallback)
	}
	rpc := grpc.NewServer(opts...)
	api.Register(rpc, h)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			rpc.ServeHTTP(w, r)
			return
		}
		httpFallback.ServeHTTP(w, r)
	})
	return handler, rpc.Stop
}

func (h *groupHost) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
		return
	}
	user, ok := h.authenticate(r.Header.Values("X-Fusion-Group-Id"), r.Header.Values("X-Forwarded-User"), r.Header.Values("X-Fusion-Runtime-Generation"))
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// 活动探测是群资源的管理请求，不能把群 owner 建成模型凭据主体。
	if r.URL.Path == "/internal/v1/runtime-activity" {
		runtimeactivity.Handler(h.cfg.id, h.cfg.generation, h.activity).ServeHTTP(w, r)
		return
	}
	if r.URL.Path == lifecycle.PostRestorePath {
		h.lifecycle.ServeHTTP(w, r)
		return
	}
	if user == h.cfg.id {
		http.Error(w, "group resource cannot act as a user", http.StatusForbidden)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/internal/v1/session-workspaces/") && !strings.HasPrefix(r.URL.Path, "/internal/v1/agent-sessions/") {
		http.NotFound(w, r)
		return
	}
	actor, ctx, release, err := h.actor(r.Context(), user)
	if err != nil {
		http.Error(w, "group actor unavailable", http.StatusServiceUnavailable)
		return
	}
	defer release()
	actor.http.ServeHTTP(w, r.WithContext(ctx))
}
