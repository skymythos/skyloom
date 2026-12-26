package application

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmcp"
)

type contextKey string

// receive 在一秒内从 events 读取一个值，超时则让测试失败。
func receive[T any](t *testing.T, events <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-events:
		return value
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

func requireBackground(t *testing.T, life *lifecycle, want ...string) {
	t.Helper()
	if !slices.Equal(life.background, want) {
		t.Fatalf("background = %v, want %v", life.background, want)
	}
}

// freeAddress 返回一个当前空闲的本地地址。
func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	return address
}

// busyAddress 返回一个已经被占用的本地地址；测试结束时释放。
func busyAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener.Addr().String()
}

func getBody(t *testing.T, url string) (int, string) {
	t.Helper()
	response, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = response.Body.Close() }()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(body)
}

func TestServeUntilClosedStopsOnlyOnUnexpectedErrors(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		err      error
		wantStop bool
	}{
		"clean":   {err: nil},
		"closed":  {err: http.ErrServerClosed},
		"failure": {err: errors.New("accept failed"), wantStop: true},
	}
	for name, tc := range cases {
		stopped := false
		serveUntilClosed("serve test", func() { stopped = true }, func() error { return tc.err })
		if stopped != tc.wantStop {
			t.Fatalf("%s: stopped = %v, want %v", name, stopped, tc.wantStop)
		}
	}
}

func TestStartInternalGitProxyRoutesSessionCapabilitiesAndGit(t *testing.T) {
	registry, err := sessionmcp.New("http://control-plane.test")
	if err != nil {
		t.Fatalf("create session MCP registry: %v", err)
	}
	life := newLifecycle()
	gitCalls := atomic.Int32{}
	address := freeAddress(t)
	server, err := startInternalGitProxy(life, func() { t.Error("stop called") }, address, registry, func(writer http.ResponseWriter, _ *http.Request) {
		gitCalls.Add(1)
		_, _ = writer.Write([]byte("git"))
	}, nil)
	if err != nil {
		t.Fatalf("start internal Git proxy: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	requireBackground(t, life, "internal-git-proxy-server")
	if status, body := getBody(t, "http://"+address+"/repo.git/info/refs"); status != http.StatusOK || body != "git" {
		t.Fatalf("git proxy status=%d body=%q", status, body)
	}
	if status, _ := getBody(t, "http://"+address+"/internal/v1/agent-session-mcp/unknown"); status == http.StatusOK || gitCalls.Load() != 1 {
		t.Fatalf("session MCP status=%d git calls=%d, want registry to answer", status, gitCalls.Load())
	}
}

func TestStartInternalGitProxyReportsListenFailure(t *testing.T) {
	life := newLifecycle()
	_, err := startInternalGitProxy(life, func() {}, busyAddress(t), nil, func(http.ResponseWriter, *http.Request) {}, nil)
	_ = requireLarkStartupFailure(t, err, 2, "listen for internal session capabilities")
	requireBackground(t, life)
}

func TestStartProjectMemoryServerServesAndReportsListenFailure(t *testing.T) {
	life := newLifecycle()
	address := freeAddress(t)
	server := &http.Server{Addr: address, Handler: routeStub("memory"), ReadHeaderTimeout: time.Second}
	if err := startProjectMemoryServer(life, func() { t.Error("stop called") }, server); err != nil {
		t.Fatalf("start project memory: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	requireBackground(t, life, "project-memory-server")
	if status, _ := getBody(t, "http://"+address+"/"); status != http.StatusNoContent {
		t.Fatalf("project memory status = %d", status)
	}

	failed := newLifecycle()
	err := startProjectMemoryServer(failed, func() {}, &http.Server{Addr: busyAddress(t), ReadHeaderTimeout: time.Second})
	_ = requireLarkStartupFailure(t, err, 2, "listen for project memory")
	requireBackground(t, failed)
}

func TestStartLightRAGModelBridgeOnlyWithServer(t *testing.T) {
	t.Parallel()
	skipped := newLifecycle()
	startLightRAGModelBridge(skipped, func() {}, nil)
	requireBackground(t, skipped)

	life := newLifecycle()
	stopped := make(chan struct{}, 1)
	bridge := &http.Server{Addr: busyAddress(t), ReadHeaderTimeout: time.Second}
	startLightRAGModelBridge(life, func() { stopped <- struct{}{} }, bridge)
	requireBackground(t, life, "lightrag-model-bridge")
	receive(t, stopped, "stop after the bridge fails to listen")
}

func TestStartShutdownOnSignalClosesEveryServer(t *testing.T) {
	servers := make([]*http.Server, 4)
	results := make(chan error, len(servers))
	for index := range servers {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		servers[index] = &http.Server{Handler: routeStub("server"), ReadHeaderTimeout: time.Second}
		go func(server *http.Server) { results <- server.Serve(listener) }(servers[index])
	}
	grpcServer := grpc.NewServer()
	life := newLifecycle()
	done := make(chan struct{})
	startShutdownOnSignal(life, done, shutdownTargets{
		console: servers[0], projectMemory: servers[1], sandboxAccess: grpcServer, gitProxy: servers[2], lightRAG: servers[3],
	})
	requireBackground(t, life, "http-shutdown-on-signal")
	close(done)
	for range servers {
		if err := receive(t, results, "server shutdown"); !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("serve returned %v, want ErrServerClosed", err)
		}
	}
}

type fakeContextRunner struct{ ran chan context.Context }

func newFakeContextRunner() *fakeContextRunner {
	return &fakeContextRunner{ran: make(chan context.Context, 1)}
}

func (f *fakeContextRunner) Run(ctx context.Context) { f.ran <- ctx }

type fakeErrorContextRunner struct {
	ran chan context.Context
	err error
}

func (f *fakeErrorContextRunner) Run(ctx context.Context) error {
	f.ran <- ctx
	return f.err
}

type fakeBackgroundWorker struct {
	name    string
	started context.Context
	events  *[]string
}

func (f *fakeBackgroundWorker) Start(ctx context.Context) {
	f.started = ctx
	*f.events = append(*f.events, "start "+f.name)
}

func (f *fakeBackgroundWorker) Close() { *f.events = append(*f.events, "close "+f.name) }

func TestStartRoleBackgroundSkipsAbsentLoops(t *testing.T) {
	t.Parallel()
	var events []string
	contributions := newFakeContextRunner()
	life := newLifecycle()
	ctx := context.WithValue(context.Background(), contextKey("signal"), true)
	startRoleBackground(life, ctx, roleLoops{
		contributions: contributions,
		chatWorker:    &fakeBackgroundWorker{name: "chat", events: &events},
		cloneWorker:   &fakeBackgroundWorker{name: "clone", events: &events},
	})
	requireBackground(t, life, "role-memory-contributions")
	if got := receive(t, contributions.ran, "contributions"); got != ctx {
		t.Fatal("contributions did not receive the signal context")
	}
	life.Close()
	if want := []string{"start chat", "start clone", "close clone", "close chat"}; !slices.Equal(events, want) {
		t.Fatalf("worker events = %v, want %v", events, want)
	}
}

func TestStartRoleBackgroundStartsEveryLoop(t *testing.T) {
	t.Parallel()
	var events []string
	automatic, contributions := newFakeContextRunner(), newFakeContextRunner()
	chat := &fakeBackgroundWorker{name: "chat", events: &events}
	life := newLifecycle()
	ctx := context.WithValue(context.Background(), contextKey("signal"), true)
	startRoleBackground(life, ctx, roleLoops{
		automatic: automatic, contributions: contributions,
		chatWorker: chat, cloneWorker: &fakeBackgroundWorker{name: "clone", events: &events},
	})
	requireBackground(t, life, "role-automatic", "role-memory-contributions")
	for name, ran := range map[string]chan context.Context{"automatic": automatic.ran, "contributions": contributions.ran} {
		if got := receive(t, ran, name); got != ctx {
			t.Fatalf("%s did not receive the signal context", name)
		}
	}
	if chat.started != ctx {
		t.Fatal("chat worker did not start with the signal context")
	}
}

// recordingLoops 返回一组把收到的 context 按名字写入 ran 的学习循环。
func recordingLoops(ran chan<- [2]any, bindErr error) learningLoops {
	record := func(name string) func(context.Context) {
		return func(ctx context.Context) { ran <- [2]any{name, ctx} }
	}
	return learningLoops{
		continuations: record("continuations"), bindSources: func() error { return bindErr },
		conversations: record("conversations"), tasks: record("tasks"), groupReplies: record("groupReplies"), formation: record("formation"),
	}
}

func TestStartLearningBackgroundUsesCoworkContextForGroupReplies(t *testing.T) {
	t.Parallel()
	ran := make(chan [2]any, 5)
	life := newLifecycle()
	ctx := context.WithValue(context.Background(), contextKey("signal"), true)
	coworkCtx := context.WithValue(context.Background(), contextKey("cowork"), true)
	if err := startLearningBackground(life, ctx, coworkCtx, recordingLoops(ran, nil)); err != nil {
		t.Fatalf("start learning: %v", err)
	}
	requireBackground(t, life, "collaboration-continuations", "conversation-learning", "task-learning", "group-chat-replies", "employee-formation")
	for range 5 {
		got := receive(t, ran, "learning loop")
		want := ctx
		if got[0] == "groupReplies" {
			want = coworkCtx
		}
		if got[1] != want {
			t.Fatalf("%s received the wrong context", got[0])
		}
	}
}

func TestStartLearningBackgroundFailsWhenSourcesCannotBind(t *testing.T) {
	t.Parallel()
	ran := make(chan [2]any, 5)
	life := newLifecycle()
	err := startLearningBackground(life, context.Background(), context.Background(), recordingLoops(ran, errors.New("bind failed")))
	_ = requireLarkStartupFailure(t, err, 1, "configure conversation learning")
	requireBackground(t, life, "collaboration-continuations")
}

type fakeCoworkWorkers struct{ ran chan string }

func (f fakeCoworkWorkers) Worker(ctx context.Context) {
	f.ran <- "worker:" + ctx.Value(contextKey("cowork")).(string)
}

func (f fakeCoworkWorkers) DeliveryWorker(ctx context.Context) {
	f.ran <- "delivery:" + ctx.Value(contextKey("cowork")).(string)
}

func TestStartCoworkBackgroundUsesCoworkContext(t *testing.T) {
	t.Parallel()
	workers := fakeCoworkWorkers{ran: make(chan string, 3)}
	life := newLifecycle()
	coworkCtx := context.WithValue(context.Background(), contextKey("cowork"), "c1")
	startCoworkBackground(life, coworkCtx, workers, workers)
	requireBackground(t, life, "cowork-events-worker", "cowork-events-delivery-worker", "cowork-worker")
	var got []string
	for range 3 {
		got = append(got, receive(t, workers.ran, "cowork worker"))
	}
	slices.Sort(got)
	if want := []string{"delivery:c1", "worker:c1", "worker:c1"}; !slices.Equal(got, want) {
		t.Fatalf("cowork workers = %v, want %v", got, want)
	}
}

type fakeLarkController struct{ kicks chan (<-chan struct{}) }

func (f fakeLarkController) Run(_ context.Context, interval time.Duration, kick <-chan struct{}) {
	if interval == 15*time.Second {
		f.kicks <- kick
	}
}

func TestStartConnectorBackgroundSkipsAbsentLoops(t *testing.T) {
	t.Parallel()
	life := newLifecycle()
	startConnectorBackground(life, context.Background(), func() {}, connectorLoops{signal: newLarkConfigSignal()})
	requireBackground(t, life)
}

func TestStartConnectorBackgroundRunsLarkAndStopsOnDocumentFailure(t *testing.T) {
	t.Parallel()
	signal := newLarkConfigSignal()
	lark := fakeLarkController{kicks: make(chan (<-chan struct{}), 1)}
	documents := &fakeErrorContextRunner{ran: make(chan context.Context, 1), err: errors.New("sync failed")}
	stopped := make(chan struct{}, 1)
	life := newLifecycle()
	startConnectorBackground(life, context.Background(), func() { stopped <- struct{}{} }, connectorLoops{lark: lark, signal: signal, documents: documents})
	requireBackground(t, life, "lark-controller", "document-sync-scheduler")
	if kick := receive(t, lark.kicks, "lark controller"); kick != (<-chan struct{})(signal.kicks) {
		t.Fatal("lark controller did not receive the configuration kick channel")
	}
	receive(t, documents.ran, "document sync")
	receive(t, stopped, "stop after document sync failure")
	life.Close()
}

type blockingLarkController struct{ started chan struct{} }

func (f blockingLarkController) Run(ctx context.Context, _ time.Duration, _ <-chan struct{}) {
	close(f.started)
	<-ctx.Done()
}

func TestStartConnectorBackgroundCancelsBeforeWaitingForLark(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lark := blockingLarkController{started: make(chan struct{})}
	life := newLifecycle()
	startConnectorBackground(life, ctx, cancel, connectorLoops{lark: lark, signal: newLarkConfigSignal()})
	receive(t, lark.started, "lark controller start")
	closeWithin(t, life, 5*time.Second)
}

func TestStartConnectorBackgroundIgnoresDocumentErrorAfterShutdown(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	documents := &fakeErrorContextRunner{ran: make(chan context.Context, 1), err: context.Canceled}
	life := newLifecycle()
	startConnectorBackground(life, ctx, func() { t.Error("stop called after shutdown") }, connectorLoops{documents: documents})
	receive(t, documents.ran, "document sync")
}

type fakeDevelopmentReconcilers struct{ ran chan time.Duration }

func (f fakeDevelopmentReconcilers) RunLifecycleReconciler(_ context.Context, interval time.Duration, report func(error)) {
	report(errors.New("lifecycle"))
	f.ran <- interval
}

func (f fakeDevelopmentReconcilers) RunManagedServiceHealthReconciler(_ context.Context, interval time.Duration, report func(error)) {
	report(errors.New("health"))
	f.ran <- interval
}

func TestStartDevelopmentBackgroundStartsBothReconcilers(t *testing.T) {
	t.Parallel()
	development := fakeDevelopmentReconcilers{ran: make(chan time.Duration, 2)}
	life := newLifecycle()
	startDevelopmentBackground(life, context.Background(), development)
	requireBackground(t, life, "development-environment-lifecycle-reconciler", "development-environment-health-reconciler")
	got := []time.Duration{receive(t, development.ran, "reconciler"), receive(t, development.ran, "reconciler")}
	slices.Sort(got)
	if want := []time.Duration{15 * time.Second, time.Minute}; !slices.Equal(got, want) {
		t.Fatalf("intervals = %v, want %v", got, want)
	}
}

type fakeIntervalRunner struct{ ran chan string }

func (f fakeIntervalRunner) Run(_ context.Context, interval time.Duration, _ func(error)) {
	f.ran <- "distillation:" + interval.String()
}

type fakeBatchRelay struct {
	name string
	ran  chan string
}

func (f fakeBatchRelay) Run(_ context.Context, interval time.Duration, limit uint, _ func(error)) {
	if limit == 20 {
		f.ran <- f.name + ":" + interval.String()
	}
}

func TestStartMemoryBackgroundStartsDistillationAndRelays(t *testing.T) {
	t.Parallel()
	ran := make(chan string, 3)
	life := newLifecycle()
	startMemoryBackground(life, context.Background(), fakeBatchRelay{name: "evidence", ran: ran}, fakeBatchRelay{name: "contributions", ran: ran})
	requireBackground(t, life, "memory-evidence-relay", "task-memory-contribution-relay")
	var got []string
	for range 2 {
		got = append(got, receive(t, ran, "memory loop"))
	}
	slices.Sort(got)
	if want := []string{"contributions:1s", "evidence:1s"}; !slices.Equal(got, want) {
		t.Fatalf("memory loops = %v, want %v", got, want)
	}
}
