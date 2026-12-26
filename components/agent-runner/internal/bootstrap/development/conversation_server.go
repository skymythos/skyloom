package development

import (
	"context"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
	"google.golang.org/grpc"
)

type nativeExecutor interface {
	Run(context.Context, string, uint64, native.RunRequest, func(native.Event) error) error
	Permission(context.Context, string, uint64, native.PermissionResponse) error
}
type conversationNativeExecutor struct {
	sessions   nativeExecutor
	owner      string
	generation uint64
}

func (e conversationNativeExecutor) Run(ctx context.Context, value native.RunRequest, emit func(native.Event) error) error {
	return e.sessions.Run(agentsession.WithConversationJournal(ctx), e.owner, e.generation, value, emit)
}
func (e conversationNativeExecutor) RunWithAdmission(ctx context.Context, value native.RunRequest, admit func() (native.RunRequest, error), emit func(native.Event) error) error {
	if runner, ok := e.sessions.(interface {
		RunWithAdmission(context.Context, string, uint64, native.RunRequest, func() (native.RunRequest, error), func(native.Event) error) error
	}); ok {
		return runner.RunWithAdmission(agentsession.WithConversationJournal(ctx), e.owner, e.generation, value, admit, emit)
	}
	fresh, err := admit()
	if err != nil {
		return err
	}
	return e.Run(ctx, fresh, emit)
}
func (e conversationNativeExecutor) Permission(ctx context.Context, value native.PermissionResponse) error {
	return e.sessions.Permission(ctx, e.owner, e.generation, value)
}
func (e conversationNativeExecutor) Steer(ctx context.Context, value native.InputRequest) (native.InputReceipt, error) {
	if controller, ok := e.sessions.(interface {
		Steer(context.Context, string, uint64, native.InputRequest) (native.InputReceipt, error)
	}); ok {
		return controller.Steer(ctx, e.owner, e.generation, value)
	}
	return native.InputReceipt{InputID: value.InputID, State: "unknown"}, native.ErrInputUnsupported
}
func (e conversationNativeExecutor) ProjectCapacity(ctx context.Context, workspace string, threads, queuedTurnIDs []string) api.ProjectCapacity {
	if provider, ok := e.sessions.(interface {
		ProjectCapacity(context.Context, string, []string, []string) api.ProjectCapacity
	}); ok {
		return provider.ProjectCapacity(ctx, workspace, threads, queuedTurnIDs)
	}
	return api.ProjectCapacity{Known: false, Source: "unavailable"}
}
func conversationHTTPHandler(fallback http.Handler, server *conversations.Server, daemonToken ...string) (http.Handler, func()) {
	var opts []grpc.ServerOption
	opts = append(opts, grpc.MaxRecvMsgSize(api.MaxMessageBytes), grpc.MaxSendMsgSize(api.MaxMessageBytes))
	httpFallback := fallback
	if len(daemonToken) > 0 && daemonToken[0] != "" {
		opts = append(opts, grpc.UnaryInterceptor(unaryDaemonAuthInterceptor(daemonToken[0])), grpc.StreamInterceptor(streamDaemonAuthInterceptor(daemonToken[0])))
		httpFallback = requireDaemonBearer(daemonToken[0], fallback)
	}
	rpc := grpc.NewServer(opts...)
	api.Register(rpc, server)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			rpc.ServeHTTP(w, r)
			return
		}
		httpFallback.ServeHTTP(w, r)
	})
	return h2c.NewHandler(handler, &http2.Server{}), rpc.Stop
}
