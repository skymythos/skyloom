package autopilotim

import (
	"context"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type stubSubjectResolver struct {
	principals   map[string]iam.Principal
	orgTenants   map[string]string
	loginEnabled map[string]bool
}

func (r stubSubjectResolver) ResolvePrincipalByUnionID(context.Context, string, string, string) (iam.Principal, error) {
	return iam.Principal{}, iam.ErrExternalIdentityNotBound
}

func (r stubSubjectResolver) ResolvePrincipalBySubject(_ context.Context, provider, tenant, subject string) (iam.Principal, error) {
	if p, ok := r.principals[provider+":"+tenant+":"+subject]; ok {
		return p, nil
	}
	return iam.Principal{}, iam.ErrExternalIdentityNotBound
}

func (r stubSubjectResolver) ResolveOrganizationProviderTenant(_ context.Context, provider string) (string, bool, error) {
	return r.orgTenants[provider], r.loginEnabled[provider], nil
}

type captureReplySender struct{ replies []imgateway.Reply }

func (s *captureReplySender) SendBotReply(_ context.Context, r imgateway.Reply) error {
	s.replies = append(s.replies, r)
	return nil
}

func TestResolveNonLarkPrincipalAllProviders(t *testing.T) {
	t.Parallel()
	alice := iam.Principal{
		SubjectID:    "user-alice",
		Status:       iam.UserActive,
		WorkspaceIDs: []string{"ws-1"},
	}
	resolver := stubSubjectResolver{
		principals: map[string]iam.Principal{
			"slack:T-OK:U1":     alice,
			"dingtalk:CORP1:S1": alice,
			"wecom:WW1:W1":      alice,
		},
		orgTenants: map[string]string{
			"slack":    "T-OK",
			"dingtalk": "CORP1",
			"wecom":    "WW1",
		},
		loginEnabled: map[string]bool{
			"slack":    true,
			"dingtalk": true,
			"wecom":    false,
		},
	}
	b := newBridge(nil, resolver, nil, 0, nil, 0, nil, nil)

	for _, tc := range []struct {
		name     string
		provider string
		ev       imgateway.InboundEvent
		wantID   string
		linked   bool
		handled  bool
		wantMsg  string
		wantDM   bool
	}{
		{
			name: "slack bound user", provider: "slack",
			ev:     imgateway.InboundEvent{Provider: "slack", TenantID: "T-OK", SenderExternalID: "U1", ChatType: imgateway.ChatTypeDirect},
			wantID: "user-alice", linked: true,
		},
		{
			name: "slack cross workspace rejected", provider: "slack",
			ev:      imgateway.InboundEvent{Provider: "slack", TenantID: "T-OTHER", SenderExternalID: "U1", ChatType: imgateway.ChatTypeDirect},
			handled: true, wantMsg: "仅面向本企业",
		},
		{
			name: "dingtalk bound user", provider: "dingtalk",
			ev:     imgateway.InboundEvent{Provider: "dingtalk", TenantID: "app1", SenderTenantKey: "CORP1", ReceiverTenantKey: "CORP1", SenderExternalID: "S1", ChatType: imgateway.ChatTypeGroup},
			wantID: "user-alice", linked: true,
		},
		{
			name: "dingtalk cross corp rejected", provider: "dingtalk",
			ev:      imgateway.InboundEvent{Provider: "dingtalk", TenantID: "app1", SenderTenantKey: "CORP-X", ReceiverTenantKey: "CORP1", SenderExternalID: "S1", ChatType: imgateway.ChatTypeGroup},
			handled: true, wantMsg: "仅面向本企业",
		},
		{
			name: "dingtalk unbound group sends DM link", provider: "dingtalk",
			ev:      imgateway.InboundEvent{Provider: "dingtalk", TenantID: "app1", SenderTenantKey: "CORP1", ReceiverTenantKey: "CORP1", SenderExternalID: "S-NEW", ExternalChatID: "cid-1", ChatType: imgateway.ChatTypeGroup},
			handled: true, wantMsg: "已通过机器人私聊发送", wantDM: true,
		},
		{
			name: "wecom bound user", provider: "wecom",
			ev:     imgateway.InboundEvent{Provider: "wecom", TenantID: "bot1", SenderExternalID: "W1", ChatType: imgateway.ChatTypeDirect},
			wantID: "user-alice", linked: true,
		},
		{
			name: "wecom unbound falls back when login disabled", provider: "wecom",
			ev:     imgateway.InboundEvent{Provider: "wecom", TenantID: "bot1", SenderExternalID: "W-GUEST", ChatType: imgateway.ChatTypeDirect},
			wantID: "im:wecom:W-GUEST", linked: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender := &captureReplySender{}
			conn := autopilot.IMConnection{ID: "c1", WorkspaceID: "ws-1", AgentID: "a1", Provider: tc.provider, ExternalScope: tc.ev.TenantID}
			ctx, actor, linked, handled, err := b.resolveInboundPrincipal(context.Background(), conn, sender, tc.ev, GroupInboundPolicyDecision{})
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if actor != tc.wantID || linked != tc.linked || handled != tc.handled {
				t.Fatalf("got actor=%q linked=%v handled=%v, want actor=%q linked=%v handled=%v", actor, linked, handled, tc.wantID, tc.linked, tc.handled)
			}
			if tc.linked {
				if p, ok := iam.PrincipalFromContext(ctx); !ok || p.SubjectID != tc.wantID {
					t.Fatalf("expected principal %q on ctx, got %+v ok=%v", tc.wantID, p, ok)
				}
			}
			if tc.wantMsg != "" {
				if len(sender.replies) == 0 || !strings.Contains(sender.replies[len(sender.replies)-1].Text, tc.wantMsg) {
					t.Fatalf("expected reply containing %q, got %+v", tc.wantMsg, sender.replies)
				}
			}
			if tc.wantDM && (len(sender.replies) < 2 || sender.replies[0].ChatType != imgateway.ChatTypeDirect || sender.replies[0].ChatID != tc.ev.SenderExternalID) {
				t.Fatalf("expected DM reply first, got %+v", sender.replies)
			}
		})
	}
}
