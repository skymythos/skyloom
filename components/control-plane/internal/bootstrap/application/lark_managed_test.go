package application

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
)

type fakeMessageChannelService struct {
	enterpriseconnector.Service
	config enterpriseconnector.MessageChannelConfig
	err    error
	org    string
}

func (f *fakeMessageChannelService) ResolveMessageChannel(_ context.Context, organizationID string) (enterpriseconnector.MessageChannelConfig, error) {
	f.org = organizationID
	return f.config, f.err
}

func TestLarkChannelSourceMapsSavedConfigurationToDesiredChannel(t *testing.T) {
	t.Parallel()
	service := &fakeMessageChannelService{config: enterpriseconnector.MessageChannelConfig{ProviderConfig: enterpriseconnector.ProviderConfig{OrganizationID: "org-1", ID: "feishu", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_a", ExternalTenantID: "tk_a", Revision: 7, MessageEnabled: true}, AppSecret: "s"}}
	source := larkChannelSource{service: service, organizationID: "org-1"}
	config, err := source.ResolveChannel(t.Context())
	if err != nil || service.org != "org-1" {
		t.Fatalf("err=%v org=%q", err, service.org)
	}
	want := imgateway.ChannelConfig{OrganizationID: "org-1", Provider: "feishu", TenantID: "tk_a", AppID: "cli_a", AppSecret: "s", Domain: "https://open.feishu.cn", Revision: 7, Enabled: true}
	if config != want {
		t.Fatalf("config=%#v want=%#v", config, want)
	}
	service.config.Region = enterpriseconnector.ProviderRegionLark
	if config, _ = source.ResolveChannel(t.Context()); config.Domain != "https://open.larksuite.com" {
		t.Fatalf("lark domain=%q", config.Domain)
	}
	service.config.MessageEnabled = false
	if config, err = source.ResolveChannel(t.Context()); err != nil || config.Enabled || config.AppSecret != "" {
		t.Fatalf("disabled config=%#v err=%v", config, err)
	}
	service.err = errors.New("db down")
	if _, err = source.ResolveChannel(t.Context()); err == nil {
		t.Fatal("read failure was swallowed")
	}
	signal := newLarkConfigSignal()
	signal.ProviderConfigSaved(enterpriseconnector.ProviderConfig{})
	signal.ProviderConfigSaved(enterpriseconnector.ProviderConfig{})
	if len(signal.kicks) != 1 {
		t.Fatalf("kicks=%d", len(signal.kicks))
	}
}

func TestLarkMessageStatusOnlyDescribesDeploymentOrganization(t *testing.T) {
	t.Parallel()
	controller, err := imgateway.NewController(larkChannelScopeSource{}, func(context.Context, imgateway.ChannelConfig, func(string, error)) (imgateway.ManagedSession, error) {
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	status := larkMessageStatus{controller: controller, organizationID: "org-1"}
	if got := status.MessageChannelStatus(t.Context(), "org-1"); got.State != imgateway.StateDisabled {
		t.Fatalf("own org status=%#v", got)
	}
	if got := status.MessageChannelStatus(t.Context(), "org-other"); got.State != imgateway.StateDisabled || got.Provider != "" {
		t.Fatalf("foreign org status=%#v", got)
	}
	if got := (larkMessageStatus{}).MessageChannelStatus(t.Context(), ""); got.State != imgateway.StateDisabled {
		t.Fatalf("nil controller status=%#v", got)
	}
}

type larkChannelScopeSource struct {
	config imgateway.ChannelConfig
	err    error
}

func (s larkChannelScopeSource) ResolveChannel(context.Context) (imgateway.ChannelConfig, error) {
	return s.config, s.err
}

func TestChatBindingsFollowTheSavedMessageChannel(t *testing.T) {
	t.Parallel()
	repository := conversationtest.NewMemoryRepository()
	member := iam.Principal{SubjectID: "user-member", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	off := larkChannelHTTP{repository: repository, scope: larkChannelScope{source: larkChannelScopeSource{}}}
	if status, body := larkBindingStatus(t, off, member, `{"workspaceId":"workspace-a","externalChatId":"chat-1","agentBotId":"agent-bot-a"}`); status != http.StatusServiceUnavailable || !strings.Contains(body, "lark_chat_binding_unavailable") {
		t.Fatalf("no channel: status=%d body=%s", status, body)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/lark/chat-binding-delete", strings.NewReader(`{"workspaceId":"workspace-a","externalChatId":"chat-1"}`))
	request.Header.Set("Content-Type", "application/json")
	off.DeleteChatBinding(recorder, request.WithContext(iam.WithPrincipal(request.Context(), member)))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("delete without channel: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	on := larkChannelScope{source: larkChannelScopeSource{config: imgateway.ChannelConfig{Provider: "feishu", TenantID: "tk_verified", Enabled: true}}}
	if provider, tenant, ok := on.Resolve(t.Context()); !ok || provider != "feishu" || tenant != "tk_verified" {
		t.Fatalf("scope=%q/%q ok=%v", provider, tenant, ok)
	}
	if _, _, ok := (larkChannelScope{source: larkChannelScopeSource{err: errors.New("down")}}).Resolve(t.Context()); ok {
		t.Fatal("read failure resolved a scope")
	}
}
