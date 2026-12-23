package application

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/flowschedule"
	appcowork "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/cowork"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFlowIngressRootSecretRefusesAWeakSecret(t *testing.T) {
	t.Setenv(flowIngressRootEnv, "")
	t.Setenv(appcowork.DownloadTokenKeyEnv, "")
	if _, err := flowIngressRootSecret(); err == nil {
		t.Fatal("missing platform signing key and root secret was accepted")
	}
	t.Setenv(flowIngressRootEnv, "too short to be a root secret")
	if _, err := flowIngressRootSecret(); err == nil {
		t.Fatal("a short root secret was accepted")
	}
	t.Setenv(flowIngressRootEnv, "  "+strings.Repeat("r", 32)+"  ")
	if secret, err := flowIngressRootSecret(); err != nil || secret != strings.Repeat("r", 32) {
		t.Fatalf("secret=%q err=%v", secret, err)
	}
}

func TestFlowIngressUsesPlatformSigningKeyAndRequiresIt(t *testing.T) {
	t.Setenv(flowIngressRootEnv, "")
	for _, key := range []string{"", "short"} {
		t.Setenv(appcowork.DownloadTokenKeyEnv, key)
		if _, err := flowIngressRootSecret(); err == nil {
			t.Fatal("Flow ingress accepted a missing or weak platform key")
		}
	}
	t.Setenv(appcowork.DownloadTokenKeyEnv, strings.Repeat("p", 32))
	secret, err := flowIngressRootSecret()
	if err != nil || secret != "d5a8578d802278a89718bdf0ad44582d00c9fba5ab99811813674d34b2a626a0" {
		t.Fatal("Flow ingress did not derive its dedicated signing key")
	}
	t.Setenv(flowIngressRootEnv, strings.Repeat("r", 32))
	if legacy, err := flowIngressRootSecret(); err != nil || legacy != strings.Repeat("r", 32) {
		t.Fatal("upgrade changed an existing Webhook signing key")
	}
}

func TestWireCoworkIngressRejectsUnavailableScheduler(t *testing.T) {
	t.Setenv(appcowork.DownloadTokenKeyEnv, strings.Repeat("p", 32))
	t.Setenv(flowIngressRootEnv, "")
	t.Setenv("FUSION_AUTOMATION_EVENT_SOURCES_JSON", "")
	err := wireCoworkIngress(http.NewServeMux(), foundation{stores: &infra{}}, services{}, collabLayer{},
		coworkLayer{ctx: t.Context(), service: &agentsservice.Service{}})
	requireStartupFailure(t, err, 2, "configure Flow scheduler")
}

// An operator must not be able to configure a source under a reserved prefix:
// it would let them impersonate a flow webhook, a flow schedule or a direct run.
func TestCoworkEventSourcesReservesTheFlowPrefixes(t *testing.T) {
	secret := strings.Repeat("s", 32)
	for name, raw := range map[string]string{
		"a flow webhook":  `{"hook":{"workspaceId":"w","source":"webhook:w/report","type":"flow.webhook","secret":"` + secret + `"}}`,
		"a flow schedule": `{"hook":{"workspaceId":"w","source":"flow-schedule:w/report","type":"flow.schedule","secret":"` + secret + `"}}`,
		"a manual source": `{"hook":{"workspaceId":"w","source":"manual:member","type":"cowork.run.requested","secret":"` + secret + `"}}`,
		"an api source":   `{"hook":{"workspaceId":"w","source":"api:token","type":"cowork.run.requested","secret":"` + secret + `"}}`,
	} {
		t.Setenv("FUSION_AUTOMATION_EVENT_SOURCES_JSON", raw)
		if _, err := appcowork.EventSources(); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	t.Setenv("FUSION_AUTOMATION_EVENT_SOURCES_JSON", `{"nightly":{"workspaceId":"w","source":"schedule:nightly","type":"schedule.fired","secret":"`+secret+`"}}`)
	sources, err := appcowork.EventSources()
	if err != nil || len(sources) != 1 {
		t.Fatalf("sources=%#v err=%v", sources, err)
	}
}

// The default producer endpoint is a cluster Service name, which is exactly the
// case dispatch.py and the renderer allow plain HTTP for.
func TestFlowIngressBaseURLDefaultsToTheClusterService(t *testing.T) {
	t.Setenv("FUSION_AUTOMATION_ROUTINE_INGRESS_URL", "")
	base := flowIngressBaseURL("fusion")
	if base != "http://fusion-control-plane.fusion.svc.cluster.local:8081" {
		t.Fatalf("base=%q", base)
	}
	// Whatever the default is, the renderer must accept the URL it produces.
	target := flowschedule.FlowTarget(agentsservice.FlowSchedule{WorkspaceID: "w", DefinitionID: "f", Revision: 1, Cron: "0 9 * * *", Timezone: "UTC"})
	if _, err := flowschedule.Render(flowschedule.RenderRequest{Target: target, Namespace: "fusion",
		IngressBaseURL: base, Secret: strings.Repeat("a", 64),
		ProducerImage: "img@sha256:" + strings.Repeat("b", 64)}); err != nil {
		t.Fatalf("the default ingress URL is not renderable: %v", err)
	}
	t.Setenv("FUSION_AUTOMATION_ROUTINE_INGRESS_URL", "https://control-plane.example.com/")
	if base = flowIngressBaseURL("fusion"); base != "https://control-plane.example.com" {
		t.Fatalf("base=%q", base)
	}
	if base = flowIngressBaseURL(""); base != "https://control-plane.example.com" {
		t.Fatalf("base=%q", base)
	}
	t.Setenv("FUSION_AUTOMATION_ROUTINE_INGRESS_URL", "")
	if base = flowIngressBaseURL(""); base != "http://fusion-control-plane.fusion.svc.cluster.local:8081" {
		t.Fatalf("empty namespace base=%q", base)
	}
}

// 没有配置 Lark 时，编排的群绑定端口为 nil 接口，所以带结果去向的定义不能通过检查。
func TestFlowGroupChatsIsNilWithoutLark(t *testing.T) {
	t.Parallel()
	if flowGroupChats(nil) != nil {
		t.Fatal("a missing Lark repository produced a group chat port")
	}
	if _, ok := flowGroupChats(conversationtest.NewMemoryRepository()).(larkFlowChatBindings); !ok {
		t.Fatal("the Lark repository was not adapted")
	}
}

// 编排的结果去向只能是本工作区中已启用的群：停用的群、私聊和其他工作区的绑定被过滤。
func TestEnabledGroupChatsFiltersBindings(t *testing.T) {
	t.Parallel()
	repository := conversationtest.NewMemoryRepository()
	group := conversation.ChatBinding{Provider: "lark", TenantID: "t", ChatType: conversation.ChatTypeGroup, WorkspaceID: "w", Enabled: true}
	bindings := []conversation.ChatBinding{group, group, group, group}
	bindings[0].ExternalChatID = "ok"
	bindings[1].ExternalChatID, bindings[1].Enabled = "disabled", false
	bindings[2].ExternalChatID, bindings[2].ChatType, bindings[2].UserID, bindings[2].AgentBotID = "direct", conversation.ChatTypeDirect, "user", "bot"
	bindings[3].ExternalChatID, bindings[3].WorkspaceID = "other", "x"
	for _, binding := range bindings {
		if err := repository.PutChatBinding(t.Context(), binding, 0); err != nil {
			t.Fatal(binding.ExternalChatID, err)
		}
	}
	adapter := larkFlowChatBindings{Repository: repository}
	chats, err := adapter.EnabledGroupChats(t.Context(), "w")
	if err != nil || len(chats) != 2 || chats[0] != "direct" || chats[1] != "ok" {
		t.Fatal(chats, err)
	}
	now := time.Now().UTC()
	if _, err = repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: "lark", TenantID: "t", ExternalMessageID: "m1", SenderExternalID: "ou-known", WorkspaceID: "w", State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	users, err := adapter.KnownUserTargets(t.Context(), "w")
	if err != nil || len(users) != 1 || users[0] != "ou-known" {
		t.Fatal(users, err)
	}
	if _, err = (larkFlowChatBindings{}).EnabledGroupChats(t.Context(), "w"); err == nil {
		t.Fatal("a missing repository listed group chats")
	}
	if _, err = (larkFlowChatBindings{}).KnownUserTargets(t.Context(), "w"); err == nil {
		t.Fatal("a missing repository listed users")
	}
}

// fakeClusterApplier 记录调和器写入集群的对象。
type fakeClusterApplier struct{ applied int }

func (a *fakeClusterApplier) Apply(context.Context, []map[string]any) error { a.applied++; return nil }
func (*fakeClusterApplier) ListTargetIDs(context.Context, string) ([]string, error) {
	return nil, nil
}
func (*fakeClusterApplier) DeleteTarget(context.Context, string, string) error { return nil }
func (*fakeClusterApplier) DefaultNamespace() string                           { return "fusion" }

// 定时编排的调和器需要数据库、根密钥、镜像和集群。
func TestConfigureFlowSchedulerNeedsDatabaseSecretImageAndCluster(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://fusion@127.0.0.1:1/fusion")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	secret, base := strings.Repeat("r", 32), "http://cp.fusion.svc"
	original := integrations.InClusterApplier
	t.Cleanup(func() { integrations.InClusterApplier = original })
	integrations.InClusterApplier = func() (clusterApplier, error) { return &fakeClusterApplier{}, nil }
	t.Setenv("FUSION_AUTOMATION_ROUTINE_PRODUCER_IMAGE", "")
	if _, err = configureFlowScheduler(pool, secret, base); err == nil {
		t.Fatal("a reconciler without a producer image was accepted")
	}
	t.Setenv("FUSION_AUTOMATION_ROUTINE_PRODUCER_IMAGE", "img@sha256:"+strings.Repeat("b", 64))
	if reconciler, err := configureFlowScheduler(pool, secret, base); reconciler == nil || err != nil {
		t.Fatalf("flows were not scheduled: %v", err)
	}
	if reconciler, err := configureFlowScheduler(nil, secret, base); reconciler != nil || err == nil {
		t.Fatalf("a reconciler without a database: %v, %v", reconciler, err)
	}
	if reconciler, err := configureFlowScheduler(pool, "", base); reconciler != nil || err == nil {
		t.Fatalf("a reconciler without a root secret: %v, %v", reconciler, err)
	}
	integrations.InClusterApplier = func() (clusterApplier, error) { return nil, errors.New("no cluster") }
	if _, err = configureFlowScheduler(pool, secret, base); err == nil {
		t.Fatal("a missing cluster was accepted")
	}
}

// 没有调和器时不启动；有调和器时在后台运行直到 ctx 结束。
func TestStartFlowSchedulerExplainsWhyItIsOff(t *testing.T) {
	t.Parallel()
	startFlowScheduler(t.Context(), nil)
	reconciler, err := flowschedule.NewReconciler(flowschedule.ReconcilerConfig{Applier: &fakeClusterApplier{}, Namespace: "fusion",
		IngressBaseURL: "http://cp.fusion.svc", RootSecret: strings.Repeat("r", 32), FlowSchedules: agentsservice.PostgresStore{},
		ProducerImage: "img@sha256:" + strings.Repeat("b", 64)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	startFlowScheduler(ctx, reconciler)
}

// 编排 Webhook 使用定时编排的根密钥，入口只解析部署配置的来源和编排。
func TestCoworkEventIngressConfiguresFlowWebhooks(t *testing.T) {
	t.Parallel()
	service := &agentsservice.Service{Webhooks: agentsservice.FlowWebhooks{BaseURL: "https://fusion.example"}}
	handler := appcowork.EventIngress(&agentsservice.EventQueue{Service: service}, nil, strings.Repeat("r", 32))
	ingress, ok := handler.(agentsservice.EventIngress)
	if !ok || len(ingress.Derived) != 1 {
		t.Fatalf("ingress = %#v", handler)
	}
	if service.Webhooks.RootSecret != strings.Repeat("r", 32) || service.Webhooks.BaseURL != "https://fusion.example" {
		t.Fatalf("webhooks = %#v", service.Webhooks)
	}
}

type fakeFlowOutbox struct {
	outbox conversation.Outbox
	err    error
}

func (f fakeFlowOutbox) FlowCompletionOutbox(context.Context, string, string) (conversation.Outbox, error) {
	return f.outbox, f.err
}

// 发件箱状态映射为投递状态：delivered 是 sent，dead_letter 是 failed，其余是 pending；
// 没有入队的 Run 报告 found=false。
func TestLarkFlowDeliveriesMapsOutboxStates(t *testing.T) {
	t.Parallel()
	updated := time.Unix(50, 0).UTC()
	for state, want := range map[conversation.OutboxState]string{
		conversation.OutboxQueued:     agentsservice.DeliveryPending,
		conversation.OutboxLeased:     agentsservice.DeliveryPending,
		conversation.OutboxDelivered:  agentsservice.DeliverySent,
		conversation.OutboxDeadLetter: agentsservice.DeliveryFailed,
	} {
		outbox := conversation.Outbox{State: state, Attempts: 3, LastError: "why", UpdatedAt: updated}
		got, found, err := larkFlowDeliveries{Outbox: fakeFlowOutbox{outbox: outbox}}.FlowDelivery(t.Context(), "w", "run")
		if err != nil || !found || got != (agentsservice.RunDelivery{Status: want, Attempts: 3, LastError: "why", UpdatedAt: updated}) {
			t.Fatalf("%s: got %#v found=%v err=%v", state, got, found, err)
		}
	}
	if _, found, err := (larkFlowDeliveries{Outbox: fakeFlowOutbox{err: conversation.ErrNotFound}}).FlowDelivery(t.Context(), "w", "run"); err != nil || found {
		t.Fatal("a missing row is not an error", found, err)
	}
	boom := errors.New("boom")
	if _, _, err := (larkFlowDeliveries{Outbox: fakeFlowOutbox{err: boom}}).FlowDelivery(t.Context(), "w", "run"); !errors.Is(err, boom) {
		t.Fatal("outbox failure swallowed", err)
	}
}
