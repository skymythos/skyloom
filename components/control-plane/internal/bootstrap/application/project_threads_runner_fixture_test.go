package application

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	workspaceschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workspace"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/events"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

type projectThreadRunnerFixture struct {
	t             *testing.T
	data, binary  string
	address       atomic.Value
	stop          func()
	app           *workspaceagent.Application
	handler       *taskruntime.Handler
	events        http.Handler
	owner         identity.Principal
	remote        *fixtureGitRemote
	local         *workspaceagent.LocalConversationRepository
	client        *conversationworkspace.AgentConversationClient
	identities    *identity.Service
	users         *identity.PostgresRepository
	wrapTransport func(workspaceagent.LocalConversationTransport) workspaceagent.LocalConversationTransport
}

func newProjectThreadRunnerFixture(t *testing.T) *projectThreadRunnerFixture {
	return newProjectThreadRunnerFixtureWithTransport(t, nil)
}

func newProjectThreadRunnerFixtureWithTransport(t *testing.T, wrap func(workspaceagent.LocalConversationTransport) workspaceagent.LocalConversationTransport) *projectThreadRunnerFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &projectThreadRunnerFixture{t: t, data: filepath.Join(root, "data"), owner: identity.Principal{SubjectID: dualEndOwner, Status: identity.UserActive, WorkspaceIDs: []string{"workspace"}}}
	if err = os.Mkdir(f.data, 0o700); err != nil {
		t.Fatal(err)
	}
	f.remote = newFixtureGitRemote(t)
	f.wrapTransport = wrap
	f.build()
	f.start()
	t.Cleanup(func() { f.stop() })
	f.app = f.application()
	f.handler = taskruntime.New(taskruntime.Services{Chat: f.app})
	return f
}

func (f *projectThreadRunnerFixture) build() {
	f.t.Helper()
	directory := filepath.Join(repoRootFromWD(f.t), "components", "agent-runner")
	f.binary = cachedGoBinary(f.t, directory, "test", "-c", "./internal/agentconversation/")
}

func (f *projectThreadRunnerFixture) start() {
	f.t.Helper()
	timeout := "180s"
	if os.Getenv("FUSION_PROJECT_THREADS_BROWSER") == "1" || os.Getenv("FUSION_PROJECT_THREADS_REAL_MODEL") == "1" {
		timeout = "35m"
	}
	cmd := exec.Command(f.binary, "-test.run", "^TestProjectThreadsFixtureServer$", "-test.timeout", timeout)
	cmd.Env = append(os.Environ(), "FUSION_PROJECT_THREADS_SERVER=1", "FUSION_DUAL_END_OWNER="+f.owner.SubjectID, "FUSION_CONVERSATION_FIXTURE_DIR="+f.data)
	reader, writer := io.Pipe()
	cmd.Stdout, cmd.Stderr = writer, writer
	if err := cmd.Start(); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		f.t.Fatal(err)
	}
	ready, done := make(chan string, 1), make(chan struct{})
	go scanProjectThreadRunner(f.t, reader, ready, done)
	var once sync.Once
	f.stop = func() {
		once.Do(func() {
			stopProjectThreadRunner(cmd, os.Getenv("FUSION_PROJECT_THREADS_REAL_MODEL") == "1")
			_ = writer.Close()
			_ = reader.Close()
			<-done
		})
	}
	select {
	case address := <-ready:
		if address == "" {
			f.stop()
			f.t.Fatal("Thread Runner exited before readiness")
		}
		f.address.Store(address)
	case <-time.After(90 * time.Second):
		f.stop()
		f.t.Fatal("Thread Runner readiness timed out")
	case <-f.t.Context().Done():
		f.stop()
		f.t.Fatal("Thread Runner fixture canceled")
	}
}

// 真实CLI夹具先让Runner执行Manager.Close，超时才兜底杀死测试进程。
func stopProjectThreadRunner(cmd *exec.Cmd, real bool) {
	if !real {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return
	}
	_ = cmd.Process.Signal(os.Interrupt)
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-exited
	}
}

func scanProjectThreadRunner(t *testing.T, reader io.Reader, ready chan<- string, done chan<- struct{}) {
	defer close(done)
	defer close(ready)
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := scanner.Text()
		if address, ok := strings.CutPrefix(line, "FUSION_PROJECT_THREADS_READY "); ok {
			select {
			case ready <- strings.TrimSpace(address):
			default:
			}
		} else {
			t.Logf("Runner fixture: %s", line)
		}
	}
}

func (f *projectThreadRunnerFixture) database() *workspaceagent.PostgresRepository {
	f.t.Helper()
	hosted, _ := f.databaseWithPool()
	return hosted
}

func (f *projectThreadRunnerFixture) databaseWithPool() (*workspaceagent.PostgresRepository, *pgxpool.Pool) {
	f.t.Helper()
	pool, err := pgxpool.New(f.t.Context(), pgtest.Isolated(f.t))
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	users := identity.NewPostgresRepository(pool)
	now := time.Now().UTC()
	if err = users.CreateUser(f.t.Context(), identity.User{ID: f.owner.SubjectID, Email: "thread-fixture@example.invalid", DisplayName: "Thread Fixture", Status: identity.UserActive, PasswordHash: "fixture", CreatedAt: now, UpdatedAt: now}); err != nil {
		f.t.Fatal(err)
	}
	if err = workspaceschema.Migrate(f.t.Context(), pool); err != nil {
		f.t.Fatal(err)
	}
	hosted, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		f.t.Fatal(err)
	}
	if err = hosted.Migrate(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	return hosted, pool
}

func (f *projectThreadRunnerFixture) application() *workspaceagent.Application {
	f.t.Helper()
	hosted := f.database()
	hub, err := conversationworkspace.New(conversationworkspace.Config{AgentSessionModels: dualEndModels{}, ResolveRuntime: func(context.Context, identity.Principal) (conversationworkspace.RuntimeAccess, error) {
		return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: "http://" + f.address.Load().(string), Generation: 7}}, nil
	}})
	if err != nil {
		f.t.Fatal(err)
	}
	client := hub.AgentConversations(func(ctx context.Context, user string) (identity.Principal, error) {
		if f.identities != nil {
			return f.identities.ResolveActivePrincipal(ctx, user)
		}
		return f.owner, nil
	})
	f.client = client
	var transport workspaceagent.LocalConversationTransport = client
	if f.wrapTransport != nil {
		transport = f.wrapTransport(transport)
	}
	repository, err := workspaceagent.NewLocalConversationRepository(workspaceagent.LocalConversationRepositoryConfig{Repository: hosted, Transport: transport, Prepare: func(_ context.Context, request workspaceagent.AcceptRequest) (native.RunRequest, error) {
		return native.RunRequest{WorkspaceID: request.Conversation.WorkspaceID, ConversationID: request.Conversation.ID, TurnID: request.Turn.ID, RuntimeID: request.Conversation.RuntimeID, RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-responses", ModelID: "fixture"}, Prompt: request.Message.Text, ActionMode: string(request.Conversation.ActionMode), TimeoutSeconds: 30}, nil
	}})
	if err != nil {
		f.t.Fatal(err)
	}
	f.local = repository
	turns, err := workspaceagent.New(repository)
	if err != nil {
		f.t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(dualEndPersonalMemory{})
	if err != nil {
		f.t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(turns, contexts, dualEndApplicationModels{})
	if err != nil {
		f.t.Fatal(err)
	}
	if err = app.SetConversationWorkspace(hub); err != nil {
		f.t.Fatal(err)
	}
	if err = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}); err != nil {
		f.t.Fatal(err)
	}
	if err = app.SetRepositoryCloneJobs(repository); err != nil {
		f.t.Fatal(err)
	}
	if err = app.SetRepositoryCloneCredentialResolver(fixtureRepositoryCredentials{}); err != nil {
		f.t.Fatal(err)
	}
	f.local.SetCloneDispatcher(app, fixtureClonePrincipals{owner: f.owner})
	f.events = events.NewChatEventsHandler(turns)
	return app
}

func (f *projectThreadRunnerFixture) request(method, path string, value any, status int, out any) {
	f.t.Helper()
	var body io.Reader
	if value != nil {
		data, err := json.Marshal(value)
		if err != nil {
			f.t.Fatal(err)
		}
		body = strings.NewReader(string(data))
	}
	r := httptest.NewRequest(method, "/api/v1/chat/"+path, body)
	r.Header.Set("Content-Type", "application/json")
	if method == http.MethodPost {
		r.Header.Set("Idempotency-Key", "fixture-"+path+"-"+time.Now().Format("150405.000000000"))
	}
	r = r.WithContext(identity.WithPrincipal(f.t.Context(), f.owner))
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		f.t.Fatalf("%s %s: status=%d want=%d\n%s", method, path, w.Code, status, w.Body.String())
	}
	if out != nil {
		var envelope struct{ Data json.RawMessage }
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			f.t.Fatal(err)
		}
		if err := json.Unmarshal(envelope.Data, out); err != nil {
			f.t.Fatalf("decode %s: %v %s", path, err, w.Body.String())
		}
	}
}
