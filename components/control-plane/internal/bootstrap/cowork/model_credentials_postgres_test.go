package cowork

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	executionrun "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	credentialWorkspace = "0c1f0c1f-0000-4000-8000-000000000001"
	platformWorkspace   = "0c1f0c1f-0000-4000-8000-000000000002"
	credentialMember    = "0c1f0c1f-0000-4000-8000-0000000000aa"
)

// recordingWorker 是一个 HTTP Worker：记录收到的执行请求，并按 failed 返回观察状态。
type recordingWorker struct {
	mu       sync.Mutex
	token    string
	starts   []automation.ExecuteRequest
	recovers []automation.ExecuteRequest
	failed   bool
}

func (w *recordingWorker) ServeHTTP(writer http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+w.token {
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if strings.HasSuffix(r.URL.Path, "/journal") {
		w.journal(writer, r)
		return
	}
	if r.Method == http.MethodGet {
		status := "running"
		if w.failed {
			status = "failed"
		}
		run := w.starts[len(w.starts)-1]
		_ = json.NewEncoder(writer).Encode(automation.Run{ID: run.RunID, WorkspaceID: run.WorkspaceID(), Digest: run.Revision.Digest, Status: status, ExecutionGeneration: 1})
		return
	}
	var request automation.ExecuteRequest
	if json.NewDecoder(r.Body).Decode(&request) != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	generation := uint64(1)
	if strings.HasSuffix(r.URL.Path, "/recover") {
		w.recovers = append(w.recovers, request)
		generation = request.ExpectedGeneration + 1
	} else {
		w.starts = append(w.starts, request)
	}
	_ = json.NewEncoder(writer).Encode(automation.Run{ID: request.RunID, WorkspaceID: request.WorkspaceID(), Digest: request.Revision.Digest, Status: "running", ExecutionGeneration: generation})
}

// journal 导出 failed Run 的 journal，导入时返回 failed Run。控制面先保存 journal 再删除 Sandbox，
// 恢复时把它导入新的 Sandbox。
func (w *recordingWorker) journal(writer http.ResponseWriter, r *http.Request) {
	run := w.starts[len(w.starts)-1]
	if r.Method == http.MethodPut {
		_ = json.NewEncoder(writer).Encode(automation.Run{ID: run.RunID, WorkspaceID: run.WorkspaceID(), Digest: run.Revision.Digest, Status: "failed", ExecutionGeneration: 1})
		return
	}
	_ = json.NewEncoder(writer).Encode(automation.RunJournal{Version: automation.RunJournalVersion, Run: executionrun.Run{
		Fence: executionrun.Fence{RunID: run.RunID, ExecutionGeneration: 1, RuntimeGeneration: 1}, WorkspaceID: run.WorkspaceID(), Kind: "agents", PlanDigest: "plan", Status: "failed", Projection: json.RawMessage(`{}`)}})
}

func (w *recordingWorker) snapshot() (starts, recovers []automation.ExecuteRequest) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]automation.ExecuteRequest(nil), w.starts...), append([]automation.ExecuteRequest(nil), w.recovers...)
}

func (w *recordingWorker) fail() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failed = true
}

func credentialMemberPrincipal() iam.Principal {
	return iam.Principal{SubjectID: credentialMember, Status: iam.UserActive, WorkspaceIDs: []string{credentialWorkspace, platformWorkspace}, Memberships: []iam.Membership{{WorkspaceID: credentialWorkspace, Role: iam.WorkspaceMember}, {WorkspaceID: platformWorkspace, Role: iam.WorkspaceMember}}}
}

func credentialDefinition(workspace string) automation.Definition {
	return automation.Definition{ID: "credential-flow", WorkspaceID: workspace, Name: "Credential flow", ExecutionClass: "job", Activation: "manual", Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "agent", Name: "Agent", Task: "Return JSON", AgentRef: &automation.AgentReference{EmployeeID: "credential-employee", EmployeeRevision: 1}, Timeout: "1m", Retries: "0"}}}}
}

// credentialPostgres 准备 Postgres：身份、网关、两个工作区，以及一个只有 luna 模型的网关。
func credentialPostgres(t *testing.T) (*pgxpool.Pool, *llmgateway.Registry, context.Context) {
	t.Helper()
	pool, _, err := iam.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := llmgateway.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{credentialWorkspace, platformWorkspace} {
		if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$1,false,now(),now(),'00000000-0000-4000-8000-000000000001')`, id); err != nil {
			t.Fatal(err)
		}
	}
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	registry := llmgateway.NewService(repository, keys)
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	if _, err = registry.Save(admin, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{ID: "apigo", Name: "ApiGo", BaseURL: "https://gateway.example.com/v1", Models: map[string]llmgateway.Model{"luna": {ProviderID: "openai", ModelID: "gpt-luna", Protocol: runnerv1.ModelProtocolOpenAIResponses}}}}); err != nil {
		t.Fatal(err)
	}
	return pool, registry, admin
}

// waitForCredential 每 100 毫秒检查一次条件，最多等 10 秒。
func waitForCredential(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for !done() {
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for", what)
		case <-ticker.C:
		}
	}
}

// 真实 Postgres 上的完整路径：Run 复用平台密钥准入并冻结版本；Run 的 Sandbox 中的 Worker
// 收到不落盘的凭据；Run 失败后 Sandbox 被删除；密钥轮换后在新 Sandbox 中恢复仍用冻结版本；
// 没有工作区密钥的工作区也能使用平台密钥运行。
func TestCoworkRunsCarryFrozenPlatformCredentialsPostgres(t *testing.T) {
	t.Parallel()
	pool, registry, admin := credentialPostgres(t)
	if _, err := registry.SetWorkspace(admin, llmgateway.SetWorkspaceCredentialRequest{WorkspaceID: credentialWorkspace, GatewayID: "apigo", APIKey: "test-secret-unused-workspace"}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "test-secret-platform-one"}); err != nil {
		t.Fatal(err)
	}
	fake := &recordingWorker{token: strings.Repeat("w", 32)}
	server := httptest.NewServer(fake)
	defer server.Close()
	service, err := Configure(t.Context(), pool, registry)
	if err != nil || service.Credentials == nil {
		t.Fatalf("configureCowork = %v", err)
	}
	// 每个 Run 都指向同一个服务器，所以一个 recordingWorker 收到全部请求。
	endpoint := agentsservice.WorkerEndpoint{URL: server.URL, Token: fake.token}
	service.Workers = &agentsservice.RemoteWorker{
		Endpoints: map[string]agentsservice.WorkerEndpoint{credentialWorkspace: endpoint, platformWorkspace: endpoint},
		Client:    &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	recoveries := recovery.PostgresStore{Pool: pool}
	if err = recoveries.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	service.Events, service.Recoveries = nil, recoveries
	service.Agents = HubAgents{Models: registry, RoleFromEmployee: testEmployeeManagedRole, Employees: &coworkEmployeeFixture{value: employee.View{Instance: employee.Instance{EmployeeID: "credential-employee", OwnerUserID: credentialMember, Kind: employee.Professional, Lifecycle: employee.Active, Revision: 1, Configuration: &employee.Configuration{Instructions: "Role", DefaultModel: &employee.ModelRef{GatewayID: "apigo", Model: "luna"}}}}}}
	service.Gate = &agentsservice.AttemptGate{Key: []byte(strings.Repeat("g", 32)), URL: "https://cp.example/internal/automation/authorize"}
	member := credentialMemberPrincipal()
	service.Principals = func(context.Context, string) (iam.Principal, error) { return member, nil }

	run := publishAndInvoke(t, service, member, credentialWorkspace, "first")
	if len(run.Models) != 1 || run.Models[0].CredentialSource != automation.CredentialSourcePlatform || run.Models[0].CredentialRevision != 1 {
		t.Fatalf("admitted models = %+v", run.Models)
	}
	stop := runWorkerLoop(t, service)
	waitForCredential(t, "dispatch", func() bool { starts, _ := fake.snapshot(); return len(starts) == 1 })
	fake.fail()
	waitForCredential(t, "failed run", func() bool {
		current, getErr := service.Store.GetRun(t.Context(), credentialWorkspace, run.ID)
		return getErr == nil && current.Status == "failed"
	})
	stop()
	starts, _ := fake.snapshot()
	if sent := starts[0].Models; len(sent) != 1 || sent[0].Secret.Reveal() != "test-secret-platform-one" || sent[0].BaseURL == "" {
		t.Fatalf("dispatch credentials = %v", sent)
	}

	if _, err = registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "test-secret-platform-two", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Recover(t.Context(), member, credentialWorkspace, run.ID, "recover-1", 1); err != nil {
		t.Fatal(err)
	}
	_, recovers := fake.snapshot()
	if len(recovers) != 1 || len(recovers[0].Models) != 1 || recovers[0].Models[0].Secret.Reveal() != "test-secret-platform-one" || recovers[0].Models[0].CredentialRevision != 1 {
		t.Fatalf("recovery credentials = %v", recovers)
	}
	rotated := invoke(t, service, member, credentialWorkspace, "second")
	if rotated.Models[0].CredentialRevision != 2 {
		t.Fatalf("new run revision = %d", rotated.Models[0].CredentialRevision)
	}

	shared := publishAndInvoke(t, service, member, platformWorkspace, "platform-only")
	if len(shared.Models) != 1 || shared.Models[0].CredentialSource != automation.CredentialSourcePlatform || shared.Models[0].CredentialRevision != 2 {
		t.Fatalf("platform-only workspace models = %+v", shared.Models)
	}
	stop = runWorkerLoop(t, service)
	waitForCredential(t, "rotated platform dispatch", func() bool { starts, _ := fake.snapshot(); return len(starts) == 3 })
	stop()
	starts, _ = fake.snapshot()
	for _, request := range starts[1:] {
		if len(request.Models) != 1 || request.Models[0].Secret.Reveal() != "test-secret-platform-two" {
			t.Fatal("new run did not reuse the rotated platform credential")
		}
	}
	assertNoPersistedSecret(t, pool, "test-secret")
}

// assertNoPersistedSecret 检查当前 schema 的每个表：任何一行的文本形式都不能包含 secret。
// 它覆盖 Run、事件、恢复命令和 journal 表。网关表只保存密文。
func assertNoPersistedSecret(t *testing.T, pool *pgxpool.Pool, secret string) {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT quote_ident(tablename) FROM pg_tables WHERE schemaname = current_schema()`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) == 0 {
		t.Fatalf("list tables: %v %d", err, len(tables))
	}
	for _, table := range tables {
		var leaked bool
		// #nosec G202 -- table 来自 pg_tables，并且已经由 quote_ident 转义。
		if err = pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM `+table+` AS r WHERE r::text LIKE '%' || $1 || '%')`, secret).Scan(&leaked); err != nil || leaked {
			t.Fatalf("table %s holds a secret: %v %v", table, leaked, err)
		}
	}
}

func publishAndInvoke(t *testing.T, service *agentsservice.Service, member iam.Principal, workspace, key string) automation.Run {
	t.Helper()
	if _, err := service.Save(t.Context(), member, credentialDefinition(workspace), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Publish(t.Context(), member, workspace, "credential-flow", 1); err != nil {
		t.Fatal(err)
	}
	return invoke(t, service, member, workspace, key)
}

func invoke(t *testing.T, service *agentsservice.Service, member iam.Principal, workspace, key string) automation.Run {
	t.Helper()
	run, err := service.Invoke(iam.WithPrincipal(t.Context(), member), member, workspace, "credential-flow", 1, map[string]any{}, key)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// runWorkerLoop 在后台运行核对循环，返回停止它的函数。
func runWorkerLoop(t *testing.T, service *agentsservice.Service) func() {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); service.Worker(ctx) }()
	return func() { cancel(); <-done }
}
