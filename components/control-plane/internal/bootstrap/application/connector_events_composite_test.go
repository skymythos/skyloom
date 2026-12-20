package application

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
	trackerconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/trackerconnectortest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// fixedProviderLookup 是组合目录端口的固定实现，用于测试排序与错误传播。
type fixedProviderLookup struct {
	provider string
	enabled  bool
	err      error
}

func (f fixedProviderLookup) DescribeEnabled(context.Context, string) (string, bool, error) {
	return f.provider, f.enabled, f.err
}

// connectorEventTestAdmin 返回一个具备 system admin 能力的装配上下文。
func connectorEventTestAdmin() context.Context {
	return identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
}

// connectorEventTestKeys 返回测试用 KeyProvider；定义保存不需要凭据能力。
func connectorEventTestKeys(t *testing.T) *llmgateway.AESKeyProvider {
	t.Helper()
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

// connectorEventTestGitRegistry 创建一个含 github-com 的 Git 目录。
func connectorEventTestGitRegistry(t *testing.T, keys *llmgateway.AESKeyProvider) *gitconnector.Registry {
	t.Helper()
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys)
	if _, err := registry.Save(connectorEventTestAdmin(), gitconnector.SaveRequest{Connector: gitconnector.Connector{
		ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	return registry
}

// connectorEventTestTrackerRegistry 创建一个含 linear/linear-off/github-com 的
// tracker 目录；github-com 与 Git 目录同名，用于验证 Git 优先。
func connectorEventTestTrackerRegistry(t *testing.T, keys *llmgateway.AESKeyProvider) *trackerconnector.Registry {
	t.Helper()
	registry := trackerconnector.NewService(trackerconnectortest.NewMemoryRepository(), keys)
	for _, connector := range []trackerconnector.Connector{
		{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.app", Enabled: true},
		{ID: "linear-off", Name: "Linear Off", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear-off.example", Enabled: false},
		{ID: "github-com", Name: "Tracker Same ID", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear-same.example", Enabled: true},
	} {
		if _, err := registry.Save(connectorEventTestAdmin(), trackerconnector.SaveRequest{Connector: connector}); err != nil {
			t.Fatal(err)
		}
	}
	return registry
}

// TestConnectorEventLookupCombinesGitAndTrackerDirectories 固定复合查找语义：
// Git 优先、tracker 继续解析、禁用条目返回 provider+enabled=false、未知为空。
func TestConnectorEventLookupCombinesGitAndTrackerDirectories(t *testing.T) {
	t.Parallel()
	keys := connectorEventTestKeys(t)
	lookup := newConnectorEventLookup(connectorEventTestGitRegistry(t, keys), connectorEventTestTrackerRegistry(t, keys), nil)
	for _, test := range []struct {
		connectorID, provider string
		enabled               bool
	}{
		{"github-com", "github", true},
		{"linear", "linear", true},
		{"linear-off", "linear", false},
		{"missing", "", false},
	} {
		provider, enabled, err := lookup.ResolveEventConnector(t.Context(), test.connectorID)
		if err != nil || provider != test.provider || enabled != test.enabled {
			t.Fatalf("%s = (%q, %v, %v), want (%q, %v)", test.connectorID, provider, enabled, err, test.provider, test.enabled)
		}
	}
	empty := newConnectorEventLookup(nil, nil, nil)
	if provider, enabled, err := empty.ResolveEventConnector(t.Context(), "linear"); err != nil || provider != "" || enabled {
		t.Fatalf("empty directories = (%q, %v, %v)", provider, enabled, err)
	}
}

// TestConnectorEventLookupPropagatesRepositoryErrors 断言目录仓储错误原样返回，
// 而不是被当作“未知 Connector”静默降级。
func TestConnectorEventLookupPropagatesRepositoryErrors(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("directory unavailable")
	lookup := connectorEventLookup{sources: []connectorEventProviderLookup{
		fixedProviderLookup{},
		fixedProviderLookup{provider: "linear", enabled: true, err: sentinel},
	}}
	if provider, enabled, err := lookup.ResolveEventConnector(t.Context(), "any"); provider != "" || enabled || !errors.Is(err, sentinel) {
		t.Fatalf("ResolveEventConnector() = (%q, %v, %v), want sentinel error", provider, enabled, err)
	}
}

// 选择器目录与入口查找保持相同的 Git 优先语义，且不吞掉目录错误。
func TestConnectorEventSourcesMergeDirectories(t *testing.T) {
	t.Parallel()
	keys := connectorEventTestKeys(t)
	git := connectorEventTestGitRegistry(t, keys)
	tracker := connectorEventTestTrackerRegistry(t, keys)
	for _, tc := range []struct {
		name    string
		sources connectorEventSources
		ctx     context.Context
		count   int
		want    error
	}{
		{"empty", connectorEventSources{}, connectorEventTestAdmin(), 0, nil},
		{"git", connectorEventSources{git: git}, connectorEventTestAdmin(), 1, nil},
		{"tracker", connectorEventSources{tracker: tracker}, connectorEventTestAdmin(), 3, nil},
		{"both", connectorEventSources{git: git, tracker: tracker}, connectorEventTestAdmin(), 3, nil},
		{"git failure", connectorEventSources{git: git, tracker: tracker}, context.Background(), 0, gitconnector.ErrForbidden},
		{"tracker failure", connectorEventSources{tracker: tracker}, context.Background(), 0, trackerconnector.ErrForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sources, err := tc.sources.ListEventSources(tc.ctx)
			if !errors.Is(err, tc.want) || len(sources) != tc.count {
				t.Fatalf("sources = %#v, err = %v", sources, err)
			}
			if tc.want == nil && sources == nil {
				t.Fatal("empty directory must be a non-nil list")
			}
			for _, source := range sources {
				if tc.sources.git != nil && source.ID == "github-com" && source.Provider != "github" {
					t.Fatalf("Git priority lost: %#v", source)
				}
				if source.ID == "linear-off" && source.Enabled {
					t.Fatalf("disabled source enabled: %#v", source)
				}
			}
		})
	}
}

// TestConnectorEventHandlersUseTrackerDirectory 端到端验证装配：tracker 目录中的
// linear connector 可被只读 API 解析，工作区管理员不获得全局密钥。
func TestConnectorEventHandlersUseTrackerDirectory(t *testing.T) {
	t.Parallel()
	registry := connectorEventTestTrackerRegistry(t, connectorEventTestKeys(t))
	rootSecret := strings.Repeat("r", 32)
	ingress, api := connectorEventHandlers(nil, nil, nil, registry, nil, rootSecret, "127.0.0.1:8081", nil)
	if ingress == nil || api == nil {
		t.Fatal("connector event handlers were not constructed")
	}
	routes := api.(interface{ Paths() []string }).Paths()
	registered := false
	for _, route := range routes {
		registered = registered || route == "/api/v1/connector-events/connectors"
	}
	if !registered {
		t.Fatalf("readiness route not registered: %v", routes)
	}
	admin := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"w"}, Memberships: []identity.Membership{{WorkspaceID: "w", Role: identity.WorkspaceAdmin}}}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/connector-events/ingress?workspaceId=w&connectorId=linear", nil)
	request = request.WithContext(identity.WithPrincipal(request.Context(), admin))
	recorder := httptest.NewRecorder()
	api.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("ingress API = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var envelope struct {
		Data struct {
			Provider   string `json:"provider"`
			WebhookURL string `json:"webhookUrl"`
			Secret     string `json:"secret"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data.Provider != "linear" || envelope.Data.Secret != "" || envelope.Data.WebhookURL != "/hooks/connectors/linear" {
		t.Fatalf("view = %#v", envelope.Data)
	}
}

// recordingEventAcceptor 记录入口入队的事件，避免测试依赖 Postgres 事件队列。
type recordingEventAcceptor struct {
	events  []automation.Event
	enabled bool
	proofs  map[string]agentsservice.ConnectorEventVerification
}

func (a *recordingEventAcceptor) WebhookSettings(_ context.Context, id string) (agentsservice.ConnectorWebhookSettings, error) {
	return agentsservice.ConnectorWebhookSettings{ConnectorID: id, Enabled: a.enabled}, nil
}
func (a *recordingEventAcceptor) SaveWebhookSettings(_ context.Context, id string, enabled bool, _ uint64) (agentsservice.ConnectorWebhookSettings, error) {
	a.enabled = enabled
	return agentsservice.ConnectorWebhookSettings{ConnectorID: id, Enabled: enabled, Revision: 1}, nil
}
func (a *recordingEventAcceptor) RecordConnectorEventVerification(_ context.Context, workspace, id, provider, fingerprint string) error {
	if a.proofs == nil {
		a.proofs = map[string]agentsservice.ConnectorEventVerification{}
	}
	a.proofs[workspace+"/"+id] = agentsservice.ConnectorEventVerification{Provider: provider, SecretFingerprint: fingerprint, VerifiedAt: time.Now()}
	return nil
}
func (a *recordingEventAcceptor) ConnectorEventVerification(_ context.Context, workspace, id string) (agentsservice.ConnectorEventVerification, bool, error) {
	proof, found := a.proofs[workspace+"/"+id]
	return proof, found, nil
}

func (acceptor *recordingEventAcceptor) Accept(_ context.Context, event automation.Event) (automation.EventReceipt, error) {
	acceptor.events = append(acceptor.events, event)
	return automation.EventReceipt{Event: event, Status: "accepted"}, nil
}

// signConnectorBody 用入口派生密钥对 raw body 做 HMAC-SHA256 hex，模拟 provider 签名。
func signConnectorBody(rootSecret, workspaceID, connectorID, provider string, body []byte) string {
	secret, err := agentsservice.GlobalConnectorEventSecret(rootSecret, connectorID, provider)
	if err != nil {
		panic(err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// TestConnectorEventIngressAcceptsLinearAndJira 端到端验证：复合目录中的 Linear/Jira
// connector 通过 /hooks/connectors/ 入口验签、归一化并写入事件队列，source 带正确 provider。
func TestConnectorEventIngressAcceptsLinearAndJira(t *testing.T) {
	t.Parallel()
	registry := connectorEventTestTrackerRegistry(t, connectorEventTestKeys(t))
	if _, err := registry.Save(connectorEventTestAdmin(), trackerconnector.SaveRequest{Connector: trackerconnector.Connector{
		ID: "jira", Name: "Jira", Provider: trackerconnector.ProviderJira, BaseURL: "https://acme.atlassian.net", Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	rootSecret := strings.Repeat("r", 32)
	queue := &recordingEventAcceptor{enabled: true}
	ingress, _ := connectorEventHandlers(queue, queue, nil, registry, nil, rootSecret, "127.0.0.1:8081", nil)
	now := time.Now().UTC()
	tests := []struct {
		connectorID, provider, eventID, body string
		headers                              http.Header
		wantType, wantSubject                string
	}{
		{
			connectorID: "linear", provider: "linear", eventID: "delivery-linear-1",
			body:     `{"action":"create","type":"Issue","createdAt":"2026-10-27T00:00:00.000Z","data":{"identifier":"ENG-1","team":{"key":"ENG"}}}`,
			wantType: "linear.issue.create", wantSubject: "ENG",
		},
		{
			connectorID: "jira", provider: "jira", eventID: "delivery-jira-1",
			body:     fmt.Sprintf(`{"webhookEvent":"jira:issue_created","timestamp":%d,"issue":{"key":"PRJ-7","fields":{"project":{"key":"PRJ"}}}}`, now.UnixMilli()),
			wantType: "jira.issue_created", wantSubject: "PRJ",
		},
	}
	for _, test := range tests {
		t.Run(test.connectorID, func(t *testing.T) {
			body := []byte(test.body)
			headers := http.Header{}
			headers.Set("Content-Type", "application/json")
			signature := signConnectorBody(rootSecret, "w", test.connectorID, test.provider, body)
			switch test.provider {
			case "linear":
				headers.Set("Linear-Delivery", test.eventID)
				headers.Set("Linear-Signature", signature)
				headers.Set("Linear-Timestamp", fmt.Sprintf("%d", now.UnixMilli()))
			case "jira":
				headers.Set("X-Atlassian-Webhook-Identifier", test.eventID)
				headers.Set("X-Hub-Signature", "sha256="+signature)
			}
			request := httptest.NewRequest(http.MethodPost, "/hooks/connectors/"+test.connectorID, strings.NewReader(string(body)))
			request.Header = headers
			queue.enabled = false
			disabled := httptest.NewRecorder()
			ingress.ServeHTTP(disabled, request)
			if disabled.Code != http.StatusUnauthorized {
				t.Fatalf("disabled webhook = %d", disabled.Code)
			}
			queue.enabled = true
			request = httptest.NewRequest(http.MethodPost, "/hooks/connectors/"+test.connectorID, strings.NewReader(string(body)))
			request.Header = headers
			recorder := httptest.NewRecorder()
			ingress.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusAccepted {
				t.Fatalf("ingress status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			if len(queue.events) == 0 {
				t.Fatal("event was not accepted")
			}
			event := queue.events[len(queue.events)-1]
			wantSource := "connector:" + test.provider + ":" + test.connectorID

			secret, err := agentsservice.GlobalConnectorEventSecret(rootSecret, test.connectorID, test.provider)
			if err != nil {
				t.Fatal(err)
			}
			proof, found, err := queue.ConnectorEventVerification(t.Context(), agentsservice.GlobalConnectorEventScope, test.connectorID)
			if err != nil || !found || proof.Provider != test.provider || proof.SecretFingerprint != agentsservice.ConnectorEventSecretFingerprint(secret) {
				t.Fatalf("global proof = %#v, found = %v, err = %v", proof, found, err)
			}
			if event.DeliveryDigest != agentsservice.ConnectorEventSecretFingerprint(string(body)) {
				t.Fatalf("delivery digest = %q", event.DeliveryDigest)
			}
			if event.ID != test.eventID || event.WorkspaceID != agentsservice.GlobalConnectorEventScope || event.Source != wantSource || event.Type != test.wantType || event.Subject != test.wantSubject {
				t.Fatalf("accepted event = %#v", event)
			}
		})
	}
}
