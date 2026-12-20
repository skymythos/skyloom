package application

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type notificationConfig struct {
	config imgateway.ChannelConfig
	err    error
}

func (s *notificationConfig) ResolveChannel(context.Context) (imgateway.ChannelConfig, error) {
	return s.config, s.err
}

func platformNotificationFixture(t *testing.T) (platformIMNotifications, *notificationConfig, iam.Principal) {
	t.Helper()
	repository := identitytest.NewMemoryRepository()
	identity := iam.NewService(repository)
	u, err := identity.Bootstrap(t.Context(), iam.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := identity.ResolveActivePrincipal(t.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	c := &notificationConfig{config: imgateway.ChannelConfig{OrganizationID: iam.DefaultOrganizationID, Provider: "lark", TenantID: "tenant", AppID: "app", Domain: "https://open.feishu.cn", Enabled: true}}
	n := platformIMNotifications{source: c, identity: identity}
	if option, err := n.Option(t.Context(), u.ID); err != nil || option != nil {
		t.Fatal(option, err)
	}
	link := iam.IdentityLink{OrganizationID: c.config.OrganizationID, ConnectionID: c.config.OrganizationID + ":lark", Provider: "lark", ExternalTenantID: "tenant", Issuer: c.config.Domain, Subject: "ou_me", UserID: u.ID, Status: "active", CreatedAt: time.Now()}
	if err := repository.CreateIdentityLink(t.Context(), link); err != nil {
		t.Fatal(err)
	}
	return n, c, p
}

func TestPlatformIMOptionUsesLinkedIdentityWithoutChatBinding(t *testing.T) {
	t.Parallel()
	n, c, p := platformNotificationFixture(t)
	option, err := n.Option(t.Context(), p.SubjectID)
	if err != nil || option == nil || option.Kind != "platformDirect" || option.ExternalUserID != "ou_me" {
		t.Fatal(option, err)
	}
	workspace := p.Memberships[0].WorkspaceID
	target := automation.DeliverTarget{PlatformBotID: option.PlatformBotID, ExternalUserID: option.ExternalUserID}
	if err := n.Check(t.Context(), workspace, target); err != nil {
		t.Fatal(err)
	}
	h := larkChannelHTTP{repository: conversationtest.NewMemoryRepository(), platformNotifications: &n}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/lark/delivery-target-list?workspaceId="+workspace, nil)
	w := httptest.NewRecorder()
	h.ListDeliveryTargets(w, r.WithContext(iam.WithPrincipal(r.Context(), p)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"platformDirect"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	c.err = errors.New("config unavailable")
	if _, err := n.Option(t.Context(), p.SubjectID); !errors.Is(err, c.err) {
		t.Fatal(err)
	}
}

func TestPlatformIMRejectsChangedBotAndNonmember(t *testing.T) {
	t.Parallel()
	n, c, p := platformNotificationFixture(t)
	workspace := p.Memberships[0].WorkspaceID
	target := automation.DeliverTarget{PlatformBotID: platformIMBotID(c.config), ExternalUserID: "ou_me"}
	for _, mutate := range []func(*imgateway.ChannelConfig){func(c *imgateway.ChannelConfig) { c.AppID = "other" }, func(c *imgateway.ChannelConfig) { c.TenantID = "other" }, func(c *imgateway.ChannelConfig) { c.Enabled = false }} {
		original := c.config
		mutate(&c.config)
		if err := n.Check(t.Context(), workspace, target); !errors.Is(err, agents.ErrForbidden) {
			t.Fatal("changed Bot accepted", err)
		}
		c.config = original
	}
	if err := n.Check(t.Context(), "another-workspace", target); !errors.Is(err, agents.ErrForbidden) {
		t.Fatal("cross-workspace delivery", err)
	}
}
