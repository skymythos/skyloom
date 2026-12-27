package autopilotim

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type phase2RecordingMediaSender struct {
	mu      sync.Mutex
	store   imgateway.ReplyDeliveryStore
	replies []imgateway.Reply
	media   []imgateway.OutboundMedia
	ch      chan imgateway.Reply
	mediaCh chan imgateway.OutboundMedia
}

func newPhase2Sender(store imgateway.ReplyDeliveryStore) *phase2RecordingMediaSender {
	return &phase2RecordingMediaSender{
		store:   store,
		ch:      make(chan imgateway.Reply, 32),
		mediaCh: make(chan imgateway.OutboundMedia, 8),
	}
}

func (s *phase2RecordingMediaSender) SendBotReply(ctx context.Context, r imgateway.Reply) error {
	s.mu.Lock()
	s.replies = append(s.replies, r)
	s.mu.Unlock()
	if s.store != nil {
		if r.ExternalMessageID == "" {
			r.ExternalMessageID = "ext-" + r.ID
		}
		_ = s.store.SaveReplyDelivery(ctx, r, []byte(`{}`))
	}
	select {
	case s.ch <- r:
	default:
	}
	return nil
}

func (s *phase2RecordingMediaSender) SendBotMedia(_ context.Context, _ imgateway.Reply, m imgateway.OutboundMedia) error {
	s.mu.Lock()
	s.media = append(s.media, m)
	s.mu.Unlock()
	select {
	case s.mediaCh <- m:
	default:
	}
	return nil
}

func (s *phase2RecordingMediaSender) mediaCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.media)
}

type phase2SubjectResolver struct {
	tenants map[string]string
	users   map[string]iam.Principal
}

func (r phase2SubjectResolver) ResolvePrincipalByUnionID(context.Context, string, string, string) (iam.Principal, error) {
	return iam.Principal{}, iam.ErrAuthenticationFailed
}

func (r phase2SubjectResolver) ResolvePrincipalBySubject(_ context.Context, provider, tenantID, subject string) (iam.Principal, error) {
	if p, ok := r.users[provider+":"+tenantID+":"+subject]; ok {
		return p, nil
	}
	return iam.Principal{}, iam.ErrExternalIdentityNotBound
}

func (r phase2SubjectResolver) ResolveOrganizationProviderTenant(_ context.Context, provider string) (string, bool, error) {
	t, ok := r.tenants[provider]
	return t, ok, nil
}

func TestPhase2NonLarkStreamingCardActionAndMediaParity(t *testing.T) {
	t.Parallel()
	alice := iam.Principal{
		SubjectID:    "u-alice",
		Status:       iam.UserActive,
		WorkspaceIDs: []string{"ws-1"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	for _, tc := range []struct {
		provider string
		tenant   string
		corp     string
	}{
		{"slack", "T-1", ""},
		{"dingtalk", "dt-app", "CORP-1"},
		{"wecom", "wc-bot", ""},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			t.Parallel()
			orch := newCardApprovalOrch()
			orch.finalOutput = "已生成图表 ![chart](artifacts/chart.png) 与外链 [doc](https://example.com) 及敏感 [.env](.env)"
			dl := func(_ context.Context, _ autopilot.IMConnection, _ imgateway.InboundEvent, _ gc.Attachment) ([]byte, error) {
				return []byte("\x89PNG\r\n\x1a\n"), nil
			}
			b, apStore, _, _, conn := makeAttachmentTestBridge(t, dl, GroupCollaborationHooks{})
			defer b.Close()
			conn.Provider = tc.provider
			conn.ExternalScope = tc.tenant
			b.service.Orch = orch
			b.identityResolver = phase2SubjectResolver{
				tenants: map[string]string{tc.provider: firstNonEmpty(tc.corp, tc.tenant)},
				users:   map[string]iam.Principal{tc.provider + ":" + firstNonEmpty(tc.corp, tc.tenant) + ":user-1": alice},
			}
			b.sessionFileReader = func(_ context.Context, wsID, runID, relPath string) ([]byte, error) {
				if wsID == "ws-1" && runID != "" && relPath == "artifacts/chart.png" {
					return []byte("PNG_OUT"), nil
				}
				return nil, errors.New("not found")
			}
			sender := newPhase2Sender(b.deliveryStore())
			ev := imgateway.InboundEvent{
				Provider:              tc.provider,
				TenantID:              tc.tenant,
				ExternalChatID:        "chat-1",
				EventID:               "ev-1",
				ExternalMessageID:     "msg-1",
				ExternalThreadID:      "msg-1",
				SenderExternalID:      "user-1",
				SenderTenantKey:       tc.corp,
				CallbackRequestID:     "req-cb-1",
				ChatType:              imgateway.ChatTypeDirect,
				Text:                  "请处理",
				ConnectionID:          conn.ID,
				ManagedAgentID:        conn.AgentID,
				ExternalScope:         conn.ExternalScope,
				ReceiverExternalBotID: conn.ExternalBotID,
				BindingGeneration:     1,
				SenderKind:            imgateway.SenderKindUser,
				Attachments:           []gc.Attachment{{ID: "a1", MessageID: "msg-1", ResourceKey: "rk-1", Name: "in.png", Kind: "image"}},
			}
			if err := b.HandleInbound(t.Context(), conn, sender, ev); err != nil {
				t.Fatal(err)
			}
			conf := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
				return r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "confirmation_required"
			})
			if conf.InboundRequestID != "req-cb-1" {
				t.Fatalf("expected CallbackRequestID propagated, got %q", conf.InboundRequestID)
			}

			// Other user clicking the card button is rejected.
			otherEv := imgateway.RoleCardActionEvent{
				Role:              expectedRoleIngress(conn),
				Provider:          tc.provider,
				TenantID:          conn.ExternalScope,
				ExternalChatID:    "chat-1",
				ExternalMessageID: "ext-" + conf.ID,
				SenderExternalID:  "user-other",
				SenderTenantKey:   tc.corp,
				EventID:           "cb-other",
				Action: imgateway.CardAction{
					Action:  "assistant_confirm",
					ReplyID: conf.ID,
					Control: &imgateway.ControlAction{Value: conf.View.Assistant.Confirmation.ID, Revision: conf.View.Assistant.Version},
				},
			}
			var rej *imgateway.ActionRejection
			if err := b.HandleRoleCardAction(t.Context(), conn, sender, otherEv); !errors.As(err, &rej) {
				t.Fatalf("expected ActionRejection for other user, got %v", err)
			}

			// Origin user confirms via card action button.
			okEv := otherEv
			okEv.SenderExternalID = "user-1"
			okEv.EventID = "cb-ok"
			if err := b.HandleRoleCardAction(t.Context(), conn, sender, okEv); err != nil {
				t.Fatalf("HandleRoleCardAction failed: %v", err)
			}
			_ = waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
				return r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
			})
			select {
			case <-sender.mediaCh:
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for outbound media file delivery")
			}
			// Wait briefly to confirm neither http link nor .env produced a second media send.
			time.Sleep(30 * time.Millisecond)
			if sender.mediaCount() != 1 {
				t.Fatalf("expected 1 outbound media file delivered (ignoring http and .env), got %d", sender.mediaCount())
			}
			sessions, _ := apStore.ListSessions(t.Context(), "ws-1", conn.AgentID)
			if len(sessions) != 1 {
				t.Fatalf("expected 1 session, got %d", len(sessions))
			}
		})
	}
}

func TestExtractWorkspaceMediaRefsSecurity(t *testing.T) {
	t.Parallel()
	md := strings.Join([]string{
		"![ok1](./artifacts/a.png)",
		"[ok2](/workspace/session/out/report.pdf \"title\")",
		"![dup](artifacts/a.png)",
		"![in](inputs/attachments/m1/01.png)",
		"![traversal](../etc/passwd)",
		"![env](.env.local)",
		"![git](.git/config)",
		"[http](https://example.com/x.png)",
		"[data](data:image/png;base64,abc)",
		"[m3](out/3.txt)",
		"[m4](out/4.txt)",
		"[m5](out/5.txt)",
	}, "\n")
	got := extractWorkspaceMediaRefs(md)
	want := []string{"artifacts/a.png", "out/report.pdf", "out/3.txt", "out/4.txt"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got=%v want=%v", got, want)
	}
}

type cardApprovalOrch struct {
	mu          sync.Mutex
	runs        map[string]managed.RunRecord
	live        *managed.LiveHub
	finalOutput string
}

func newCardApprovalOrch() *cardApprovalOrch {
	return &cardApprovalOrch{runs: make(map[string]managed.RunRecord), live: managed.NewLiveHub(16)}
}

func (o *cardApprovalOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec := managed.RunRecord{
		WorkspaceID:     spec.WorkspaceID,
		RunID:           spec.RunID,
		State:           managed.StateWaiting,
		WaitKind:        managed.WaitKindApproval,
		WaitRevision:    1,
		PendingApproval: &managed.ToolApprovalRequest{ApprovalID: "apr-1", ToolName: "export"},
		UpdatedAt:       time.Now().UTC(),
	}
	o.runs[spec.WorkspaceID+":"+spec.RunID] = rec
	return rec, nil
}

func (o *cardApprovalOrch) GetRun(_ context.Context, ws, runID string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec, ok := o.runs[ws+":"+runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	return rec, nil
}

func (o *cardApprovalOrch) AppendSessionTurn(context.Context, string, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, managed.ErrRunNotFound
}

func (o *cardApprovalOrch) ResolveToolApproval(_ context.Context, ws, runID, _ string, _ uint64, _ managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec := o.runs[ws+":"+runID]
	rec.State = managed.StateWaiting
	rec.WaitKind = managed.WaitKindIdleWarm
	rec.WaitRevision++
	rec.PendingApproval = nil
	rec.Result.TurnCount = 1
	rec.Result.Nodes = map[string]managed.NodeResult{"agent": {OutputText: o.finalOutput}}
	o.runs[ws+":"+runID] = rec
	return rec, true, nil
}

func (o *cardApprovalOrch) CancelRun(_ context.Context, ws, runID, _ string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec := o.runs[ws+":"+runID]
	rec.State = managed.StateCanceled
	o.runs[ws+":"+runID] = rec
	return rec, nil
}

func (o *cardApprovalOrch) Live() *managed.LiveHub { return o.live }
