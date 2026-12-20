package application

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type reportEnvironmentFixture struct{ endpoint string }

func (f reportEnvironmentFixture) ResolveForUse(_ context.Context, p identity.Principal, q environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	if p.SubjectID != "owner" || q.ArtifactKind != environmentconfig.ArtifactMCP || q.ArtifactID != "lark-mcp" || q.ArtifactVersion != "1" {
		return environmentconfig.UseSnapshot{}, nativereport.ErrForbidden
	}
	s := personalReportSnapshot()
	s.RenderedContent, _ = json.Marshal(map[string]any{"mcpServers": map[string]any{"lark": reportMCPServer{URL: f.endpoint, Headers: map[string]string{"Authorization": "Bearer user-fixture"}}}})
	return s, nil
}

type reportIntegration struct {
	reports       *workReports
	bridge        webLedBridge
	owner         identity.Principal
	root          collaborationrun.Root
	nativeCreates atomic.Int64
	granted       atomic.Bool
	allowed       atomic.Bool
}

func reportPrivateHost(t *testing.T) string {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
			return prefix.Addr().String()
		}
	}
	t.Fatal("private test listener unavailable")
	return ""
}

func (f *reportIntegration) mcpServer(t *testing.T, provider string) string {
	t.Helper()
	domain, documentURL := "https://open.larksuite.com", "https://team.larksuite.com/docx/nativeDoc"
	if provider == "feishu" {
		domain, documentURL = "https://open.feishu.cn", "https://team.feishu.cn/docx/nativeDoc"
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "official-lark-contract-fixture", Version: "1"}, nil)
	for _, name := range []string{"docx_builtin_import", "drive_v1_permissionMember_create", "drive_v1_permissionMember_list"} {
		server.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object", "additionalProperties": true}}, func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args struct {
				User bool `json:"useUAT"`
			}
			if json.Unmarshal(r.Params.Arguments, &args) != nil || !args.User {
				t.Error("caller did not force UAT")
			}
			body := `{"members":[]}`
			switch r.Params.Name {
			case "docx_builtin_import":
				f.nativeCreates.Add(1)
				body = `{"result":{"job_status":0,"type":"docx","token":"nativeDoc","url":"` + documentURL + `"}}`
			case "drive_v1_permissionMember_create":
				f.granted.Store(true)
				body = `{"member":{"perm":"view"}}`
			case "drive_v1_permissionMember_list":
				if f.granted.Load() {
					body = `{"members":[{"member_type":"openchat","member_id":"chat","perm":"view"}]}`
				}
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: body}}}, nil
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	endpoint := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer user-fixture" || r.URL.Query().Get("tokenMode") != "user_access_token" || r.URL.Query().Get("domain") != domain {
			t.Error("request identity or provider domain lost")
		}
		handler.ServeHTTP(w, r)
	}))
	listener, err := net.Listen("tcp", net.JoinHostPort(reportPrivateHost(t), "0"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint.Listener = listener
	endpoint.Start()
	t.Cleanup(endpoint.Close)
	return endpoint.URL
}

func newReportIntegration(t *testing.T, providers ...string) *reportIntegration {
	t.Helper()
	provider := "lark"
	if len(providers) > 0 {
		provider = providers[0]
	}
	g := newGroupExecutionFixture(t)
	a, principals, c, q, _ := roleSharedGroupTurnFixture()
	principals.principal = g.p
	c.detail.Conversation.WorkspaceID = "workspace"
	c.detail.Turns[0].WorkspaceID = "workspace"
	q.WorkspaceID = "workspace"
	c.detail.Turns[0].Instructions.Sources[0].ID = g.g.ID
	c.detail.Turns[0].Instructions.Sources[0].Version = g.g.TopicID
	a.groups = g.service
	a.scopes = roleConversationScopes{chat: c, groups: g.service}
	pool := g.x.receipts.(postgresGroupExecutions).pool
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.now = repo.Now
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: a, Targets: a, Checker: a, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "report-integration"})
	if err != nil {
		t.Fatal(err)
	}
	f := &reportIntegration{owner: g.p}
	f.allowed.Store(true)
	auto := &roleAutoRuntime{repo: repo, service: service, authority: a}
	f.bridge = webLedBridge{auto: auto}
	f.root, err = f.bridge.fusionRoot(t.Context(), g.p, "workspace", "conv", "turn", true)
	if err != nil {
		t.Fatal(err)
	}
	f.reports = &workReports{auto: auto, store: nativereport.Postgres{Pool: pool}, groups: g.service, bodies: g.x.receipts.(postgresGroupExecutions).bodies, policy: mcpendpoint.Policy{AllowPlaintext: true}}
	if err = f.reports.store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	channel := groups.Channel{Provider: provider, InstallationID: "installation", ExternalGroupID: "chat"}
	if err = g.service.BindChannel(t.Context(), g.p, g.g.ID, channel); err != nil {
		t.Fatal(err)
	}
	source := groups.InvocationSource{Provider: provider, InstallationID: "installation", ExternalGroupID: "chat", ExternalMessageID: "external-message", TenantID: "tenant", SenderID: "external-owner"}
	sent, err := g.service.Ingress(t.Context(), g.p, groups.IngressRequest{Channel: channel, ExternalMessageID: "external-message", Text: "报告任务", TargetActorID: "employee", Invocation: &source})
	if err != nil {
		t.Fatal(err)
	}
	j, claimed, err := g.service.ClaimInvocation(t.Context(), provider, "installation", time.Minute)
	if err != nil || !claimed {
		t.Fatalf("source not persisted: %v", err)
	}
	execution := "group-execution-" + roleAutoDigest([]string{g.p.SubjectID, "workspace", j.ID})[:40]
	_, err = pool.Exec(t.Context(), `INSERT INTO fusion_group_executions(id,owner_id,workspace_id,group_id,topic_id,message_id,employee_id,conversation_id,snapshot_id,cutoff_seq,request_digest,native_key,machine_id,turn_id,state) VALUES($1,'owner','workspace',$2,$3,$4,'employee','conv','snapshot',$5,'request',$1,'machine','turn','accepted')`, execution, g.g.ID, g.g.TopicID, sent.Event.MessageID, sent.Event.Seq)
	if err != nil {
		t.Fatal(err)
	}
	f.reports.sourceAuthority = func(_ context.Context, j groups.Invocation) (identity.Principal, error) {
		if !f.allowed.Load() || j.OwnerID != "owner" || j.Source.ExternalGroupID != "chat" {
			return identity.Principal{}, nativereport.ErrForbidden
		}
		return f.owner, nil
	}
	f.reports.environments = reportEnvironmentFixture{f.mcpServer(t, provider)}
	auto.reports = f.reports
	return f
}

func TestWorkReportToolConnectsOwnedWorkNativeMCPAndOriginalGroupOutbox(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	ctx := identity.WithPrincipal(t.Context(), f.owner)
	tools, err := f.bridge.ResolveWorkTools(ctx, f.owner, "workspace", "conv", "turn")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := tools[6].Execute(ctx, agentruntime.RuntimeToolCall{Name: "skymythos_work_start__v1", WorkspaceID: "workspace", TurnID: "turn", Arguments: json.RawMessage(`{"title":"多人调研"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(raw) {
		t.Fatal("missing Work receipt")
	}
	input := nativereport.Input{CommandID: "fixed-report", Title: "完整报告", Summary: "推荐方案 A", Markdown: "# 报告\n对比 A/B", Connection: nativereport.Connection{AssetID: "lark-mcp", Version: "1", EnvironmentID: "default"}}
	arguments, _ := json.Marshal(input)
	call := agentruntime.RuntimeToolCall{Name: "skymythos_work_report__v1", WorkspaceID: "workspace", TurnID: "turn", Arguments: arguments}
	raw, err = tools[7].Execute(ctx, call)
	if err != nil {
		t.Fatal(err)
	}
	var v nativereport.Version
	if json.Unmarshal(raw, &v) != nil || v.RootID != f.root.ID || v.State != "queued" || v.URL == "" {
		t.Fatalf("report=%s", raw)
	}
	if _, err = tools[7].Execute(ctx, call); err != nil || f.nativeCreates.Load() != 1 {
		t.Fatalf("duplicate document: %v", err)
	}
	page, err := f.bridge.auto.ListWorks(ctx, f.owner, nativereport.ListQuery{WorkspaceID: "workspace", Page: 1, Size: 20})
	if err != nil || page.Total != 1 || page.Works[0].Report.DeliveryState != "pending" {
		t.Fatalf("list/outbox drift: %+v %v", page, err)
	}
	ref, _ := json.Marshal(map[string]string{"reportId": v.ID})
	for _, name := range []string{"skymythos_work_report_status__v1", "skymythos_work_report_retry__v1"} {
		if _, err = f.bridge.executeReportTool(ctx, f.owner, "workspace", "conv", "turn", agentruntime.RuntimeToolCall{Name: name, Arguments: ref}); err != nil {
			t.Fatal(err)
		}
	}
	f.allowed.Store(false)
	if _, err = f.bridge.executeReportTool(ctx, f.owner, "workspace", "conv", "turn", agentruntime.RuntimeToolCall{Name: "skymythos_work_report_retry__v1", Arguments: ref}); err == nil {
		t.Fatal("revoked installation still published")
	}
}
