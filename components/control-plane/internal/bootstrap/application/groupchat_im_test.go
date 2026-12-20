package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/jackc/pgx/v5/pgxpool"
)

type groupIMDiskBodies string

func (s groupIMDiskBodies) Put(_ context.Context, key string, b []byte, _ string) (string, error) {
	path := filepath.Join(string(s), key)
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return "", e
	}
	return gc.Digest(b), os.WriteFile(path, b, 0600)
}
func (s groupIMDiskBodies) Get(_ context.Context, key string, _ int64) ([]byte, error) {
	return os.ReadFile(filepath.Join(string(s), key))
}

type groupIMIdentityFixture struct{ principal iam.Principal }

func (f groupIMIdentityFixture) ResolveLinkedPrincipal(_ context.Context, r iam.ExternalIdentityReference) (iam.Principal, error) {
	if r.Subject != "trusted-sender" {
		return iam.Principal{}, iam.ErrNotFound
	}
	return f.principal, nil
}
func (f groupIMIdentityFixture) ResolveActivePrincipal(_ context.Context, id string) (iam.Principal, error) {
	if id != f.principal.SubjectID {
		return iam.Principal{}, iam.ErrNotFound
	}
	return f.principal, nil
}

type groupIMAllowlist bool

func (f groupIMAllowlist) ChatAllowed(context.Context, string, string, string, string) (bool, error) {
	return bool(f), nil
}
func (f groupIMAllowlist) CollectionAllowed(context.Context, string, string, string) (bool, error) {
	return bool(f), nil
}
func groupIMFixture(t *testing.T, providers ...string) (*groupChatIM, groups.Group, iam.Principal, larkChannelBootstrap) {
	t.Helper()
	pool, e := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(pool.Close)
	service, e := groups.New(t.Context(), pool, groupIMDiskBodies(t.TempDir()))
	if e != nil {
		t.Fatal(e)
	}
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"workspace"}}
	g, e := service.Create(t.Context(), p, groups.CreateRequest{Name: "多人群", WorkspaceID: "workspace", IdempotencyKey: "group"})
	if e != nil {
		t.Fatal(e)
	}
	config := larkChannelBootstrap{Provider: "lark", TenantID: "tenant", AppID: "app", OrganizationID: "org", ConnectionID: "connection", Issuer: "issuer"}
	if len(providers) > 0 {
		config.Provider = providers[0]
	}
	if e = service.BindChannel(t.Context(), p, g.ID, groups.Channel{Provider: config.Provider, InstallationID: groupChatInstallation(config), ExternalGroupID: "im-group"}); e != nil {
		t.Fatal(e)
	}
	return newGroupChatIM(service, groupIMIdentityFixture{p}, groupIMAllowlist(true)), g, p, config
}

// 普通非 @ 群消息进入同一 PG/S3 逻辑日志，却不加入旧执行队列。
func TestGroupIMObserverPersistsOrdinaryMessagesWithoutTurn(t *testing.T) {
	t.Parallel()
	bridge, g, p, c := groupIMFixture(t)
	oldStore := &platformChannelStore{}
	channel := &larkPlatformChannel{store: oldStore, groupChats: bridge}
	event := conversation.InboundEvent{Provider: c.Provider, TenantID: c.TenantID, ExternalChatID: "im-group", ExternalMessageID: "message-1", EventID: "event-1", SenderExternalID: "trusted-sender", ChatType: conversation.ChatTypeGroup, Text: "未@的共同讨论"}
	for i := 0; i < 2; i++ {
		if _, _, e := channel.hook(c)(t.Context(), event); e != nil {
			t.Fatal(e)
		}
	}
	if len(oldStore.enqueued) != 0 {
		t.Fatal("observer launched old execution")
	}
	snapshot, e := bridge.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if e != nil || snapshot.CutoffSeq != 1 || snapshot.Messages[0].Text != event.Text {
		t.Fatalf("shared history: %+v %v", snapshot, e)
	}
	event.ExternalMessageID = "unknown-identity"
	event.SenderExternalID = "unlinked"
	if _, _, e = channel.hook(c)(t.Context(), event); e != nil {
		t.Fatal(e)
	}
	snapshot, e = bridge.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if e != nil || snapshot.CutoffSeq != 2 || snapshot.Messages[1].ExternalAuthor == nil || snapshot.Messages[1].SenderID != "" {
		t.Fatalf("unbound participant was not independently collected: %v", e)
	}
	otherApp := c
	otherApp.AppID = "another-app"
	event.SenderExternalID = "trusted-sender"
	if _, _, e = channel.hook(otherApp)(t.Context(), event); e != nil {
		t.Fatal(e)
	}
	snapshot, e = bridge.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if e != nil || snapshot.CutoffSeq != 2 {
		t.Fatal("same-organization chat did not share cross-app history")
	}
}

type groupIMReplyFixture struct {
	calls int
	fail  bool
	store imgateway.ReplyDeliveryStore
	last  imgateway.Reply
}

func (f *groupIMReplyFixture) SendBotReply(ctx context.Context, r imgateway.Reply) error {
	f.calls++
	f.last = r
	if f.fail {
		return errors.New("unknown transport result")
	}
	r.ExternalMessageID = "actual-provider-id"
	return f.store.SaveReplyDelivery(ctx, r, json.RawMessage(`{"cardId":"card","messageId":"actual-provider-id","sequence":0,"closed":true,"mutable":true}`))
}
func TestGroupIMOutboxUsesReplySenderAndDoesNotRetryUnknown(t *testing.T) {
	t.Parallel()
	bridge, g, p, c := groupIMFixture(t)
	send := func(key, text string) {
		t.Helper()
		if _, e := bridge.groups.Send(t.Context(), p, groups.SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: text, IdempotencyKey: key}); e != nil {
			t.Fatal(e)
		}
	}
	sender := &groupIMReplyFixture{store: groupChatReplyStore{groups: bridge.groups}}
	send("one", "Web发送")
	if e := bridge.deliverPending(t.Context(), c, sender); e != nil {
		t.Fatal(e)
	}
	if sender.calls != 1 || sender.last.ChatID != "im-group" || sender.last.Interaction.Result != "Web发送" {
		t.Fatalf("wrong outgoing reply: %+v", sender.last)
	}
	if e := bridge.deliverPending(t.Context(), c, sender); e != nil || sender.calls != 1 {
		t.Fatalf("delivered replayed: %v", e)
	}
	sender.fail = true
	send("two", "结果未知")
	if e := bridge.deliverPending(t.Context(), c, sender); e == nil {
		t.Fatal("unknown reported success")
	}
	if e := bridge.deliverPending(t.Context(), c, sender); e != nil || sender.calls != 2 {
		t.Fatalf("unknown blindly retried: calls=%d error=%v", sender.calls, e)
	}
	pending, e := bridge.groups.Outbox(t.Context(), 10)
	if e != nil || len(pending) != 1 || pending[0].State != "unknown" {
		t.Fatalf("missing unknown delivery state: %+v %v", pending, e)
	}
}

func TestGroupIMTrustedInboundCreatesPersistentSharedGroup(t *testing.T) {
	t.Parallel()
	bridge, _, p, c := groupIMFixture(t)
	event := conversation.InboundEvent{Provider: c.Provider, TenantID: c.TenantID, ExternalChatID: "new-real-chat", ExternalMessageID: "real-message", EventID: "real-event", SenderExternalID: "trusted-sender", ChatType: conversation.ChatTypeGroup, Text: "真实群普通消息"}
	if e := bridge.observe(t.Context(), c, event); e != nil {
		t.Fatal(e)
	}
	channel := groups.Channel{NamespaceID: groups.ChannelNamespace(c.Provider, c.OrganizationID, c.TenantID), Provider: c.Provider, InstallationID: groupChatInstallation(c), ExternalGroupID: event.ExternalChatID}
	id, topic, e := bridge.groups.ResolveChannel(t.Context(), channel)
	if e != nil {
		t.Fatal(e)
	}
	if e = bridge.observe(t.Context(), c, event); e != nil {
		t.Fatal(e)
	}
	if _, e = bridge.groups.EnsureVerifiedChannel(t.Context(), p, channel, "workspace"); e != nil {
		t.Fatal(e)
	}
	snapshot, e := bridge.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: id, TopicID: topic})
	if e != nil || snapshot.CutoffSeq != 1 {
		t.Fatalf("auto group not shared/deduplicated: %+v %v", snapshot, e)
	}
	event.ExternalChatID = "untrusted-chat"
	event.SenderExternalID = "unlinked"
	if e = bridge.observe(t.Context(), c, event); e != nil {
		t.Fatal(e)
	}
	channel.ExternalGroupID = event.ExternalChatID
	if _, _, e = bridge.groups.ResolveChannel(t.Context(), channel); e != nil {
		t.Fatalf("trusted installation did not collect unbound sender: %v", e)
	}
}

type groupIMRootFixture struct {
	owner string
	calls int
}

func (f *groupIMRootFixture) EnsureRoot(_ context.Context, p iam.Principal) (employee.Instance, error) {
	f.calls++
	owner := p.SubjectID
	if f.owner != "" {
		owner = f.owner
	}
	return employee.Instance{EmployeeID: "employee", OwnerUserID: owner, Kind: employee.Root, Lifecycle: employee.Active}, nil
}

func TestGroupIMMentionUsesLinkedRootAndSharedExecutionBarrier(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"ready", "runner-offline", "wrong-root-owner", "unlinked"} {
		t.Run(mode, func(t *testing.T) {
			f := newGroupExecutionFixture(t)
			c := larkChannelBootstrap{Provider: "lark", TenantID: "tenant", AppID: "app", OrganizationID: "org", ConnectionID: "connection", Issuer: "issuer"}
			if err := f.service.BindChannel(t.Context(), f.p, f.g.ID, groups.Channel{Provider: c.Provider, InstallationID: groupChatInstallation(c), ExternalGroupID: "im-group"}); err != nil {
				t.Fatal(err)
			}
			bridge := newGroupChatIM(f.service, groupIMIdentityFixture{f.p}, groupIMAllowlist(true))
			roots := &groupIMRootFixture{}
			if mode == "wrong-root-owner" {
				roots.owner = "bot-installation-owner"
			}
			if mode == "runner-offline" {
				f.x.runner = executionRunnerFixture{steps: &f.steps, onApply: func(context.Context, gc.Binding, gc.Snapshot) (gc.Ack, error) {
					return gc.Ack{}, groups.ErrWaitingContext
				}}
			}
			if err := bridge.SetExecution(roots, f.x); err != nil {
				t.Fatal(err)
			}
			legacy := &platformChannelStore{}
			hook := (&larkPlatformChannel{store: legacy, groupChats: bridge}).hook(c)
			event := conversation.InboundEvent{Provider: c.Provider, TenantID: c.TenantID, ExternalChatID: "im-group", ExternalMessageID: "directed-im", EventID: "event", SenderExternalID: "trusted-sender", ChatType: conversation.ChatTypeGroup, MentionedBot: true, Text: "请本人Root结合群讨论回答"}
			if mode == "unlinked" {
				event.SenderExternalID = "unlinked"
			}
			_, handled, err := hook(t.Context(), event)
			if err != nil || !handled || len(legacy.enqueued) != 1 || legacy.enqueued[0].Source == nil {
				t.Fatalf("natural language was not durably queued: handled=%v enqueued=%d err=%v", handled, len(legacy.enqueued), err)
			}
			// 没有流程执行意图时，后台把原消息交回相同的 Root 与共享屏障。
			err = bridge.observe(t.Context(), c, *legacy.enqueued[0].Source)
			if mode == "ready" || mode == "runner-offline" {
				if err != nil {
					t.Fatal(err)
				}
				if len(f.steps) != 0 {
					t.Fatal("supplier callback waited for personal context")
				}
				err = bridge.processInvocation(t.Context(), c, nil, bridge.platformInvocationAuthority(c), nil)
			}
			if mode == "ready" {
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(f.steps, []string{"apply", "ack", "admit", "submit"}) {
					t.Fatalf("barrier order: %v", f.steps)
				}
				if len(f.chats.submitted) != 1 || f.chats.submitted[0].EmployeeID != "employee" || f.chats.submitted[0].Text != event.Text {
					t.Fatalf("wrong IM task: %+v", f.chats.submitted)
				}
				snap, e := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
				if e != nil || len(snap.Messages) != 2 || snap.Messages[1].SenderID != "" || snap.Messages[1].ExternalAuthor == nil || snap.Messages[1].ExternalAuthor.Subject != "trusted-sender" {
					t.Fatalf("wrong IM attribution: %+v %v", snap.Messages, e)
				}
				originalKey := f.chats.submitted[0].IdempotencyKey
				if _, _, e = hook(t.Context(), event); e != nil {
					t.Fatal(e)
				}
				if e = bridge.observe(t.Context(), c, event); e != nil {
					t.Fatal(e)
				}
				if e = bridge.processInvocation(t.Context(), c, nil, bridge.platformInvocationAuthority(c), nil); e != nil {
					t.Fatal(e)
				}
				if len(f.chats.submitted) != 1 || f.chats.submitted[0].IdempotencyKey != originalKey {
					t.Fatal("provider retry repeated native execution")
				}

			} else {
				if mode != "unlinked" && err == nil {
					t.Fatal("invalid IM execution accepted")
				}
				if len(f.chats.submitted) != 0 {
					t.Fatal("invalid IM context submitted Turn")
				}
			}
		})
	}
}

type groupIMAvailability struct {
	owner, bob iam.Principal
	mode       string
}

func (f groupIMAvailability) ResolveLinkedPrincipal(context.Context, iam.ExternalIdentityReference) (iam.Principal, error) {
	return f.owner, nil
}
func (f groupIMAvailability) ResolveActivePrincipal(_ context.Context, id string) (iam.Principal, error) {
	if id == f.bob.SubjectID {
		return f.bob, nil
	}
	if f.mode == "revoked-owner" {
		return iam.Principal{}, iam.ErrForbidden
	}
	if f.mode == "offline-owner" {
		return iam.Principal{}, errors.New("temporary identity dependency unavailable")
	}
	return f.owner, nil
}

type groupIMWorkspaceAllowlist struct{ deny string }

func (f groupIMWorkspaceAllowlist) ChatAllowed(_ context.Context, _, _, ws, _ string) (bool, error) {
	return ws != f.deny, nil
}

func TestGroupIMOutboxLargeUnavailablePrefixDoesNotStarveLiveSender(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"revoked-owner", "offline-owner", "revoked-allowlist"} {
		t.Run(mode, func(t *testing.T) {
			bridge, g, p, c := groupIMFixture(t)
			bob := iam.Principal{SubjectID: "bob", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-b"}}
			var err error
			g, err = bridge.groups.SetMember(t.Context(), p, groups.MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: groups.Member{UserID: bob.SubjectID, WorkspaceID: "workspace-b", Read: true, Write: true, HistoryFrom: 1}})
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 101; i++ {
				if _, err = bridge.groups.Send(t.Context(), p, groups.SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "等待发送的旧消息", IdempotencyKey: fmt.Sprintf("prefix-%d", i)}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = bridge.groups.Send(t.Context(), bob, groups.SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "仍然活跃的发送者", IdempotencyKey: "live"}); err != nil {
				t.Fatal(err)
			}
			bridge.identity = groupIMAvailability{owner: p, bob: bob, mode: mode}
			if mode == "revoked-allowlist" {
				bridge.allowlist = groupIMWorkspaceAllowlist{deny: "workspace"}
			}
			sender := &groupIMReplyFixture{store: groupChatReplyStore{groups: bridge.groups}}
			for i := 0; i < 3; i++ {
				err = bridge.deliverPending(t.Context(), c, sender)
				if err != nil && mode != "offline-owner" {
					t.Fatal(err)
				}
			}
			if sender.calls != 1 || sender.last.Interaction.Result != "仍然活跃的发送者" {
				t.Fatalf("live sender starved: calls=%d last=%+v", sender.calls, sender.last)
			}
			pending, err := bridge.groups.Outbox(t.Context(), 100)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "offline-owner" {
				if len(pending) != 100 || pending[0].State != "pending" {
					t.Fatalf("transient records lost pending truth: %+v", pending)
				}
			} else if len(pending) != 0 {
				t.Fatalf("revoked prefix did not reach failed: %d", len(pending))
			}
		})
	}
}

type groupIMFirstReplyUnknown struct {
	store imgateway.ReplyDeliveryStore
	calls int
}

func (f *groupIMFirstReplyUnknown) SendBotReply(ctx context.Context, r imgateway.Reply) error {
	f.calls++
	if f.calls == 1 {
		return errors.New("network outcome unknown")
	}
	r.ExternalMessageID = "second-message-receipt"
	return f.store.SaveReplyDelivery(ctx, r, json.RawMessage(`{"messageId":"second-message-receipt","closed":true}`))
}
func TestGroupIMLaterDeliveryDoesNotEraseEarlierUnknown(t *testing.T) {
	t.Parallel()
	bridge, g, p, c := groupIMFixture(t)
	for _, key := range []string{"unknown", "later"} {
		if _, err := bridge.groups.Send(t.Context(), p, groups.SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: key, IdempotencyKey: key}); err != nil {
			t.Fatal(err)
		}
	}
	before, err := bridge.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if err != nil {
		t.Fatal(err)
	}
	sender := &groupIMFirstReplyUnknown{store: groupChatReplyStore{groups: bridge.groups}}
	if err := bridge.deliverPending(t.Context(), c, sender); err == nil {
		t.Fatal("unknown hidden")
	}
	if sender.calls != 2 {
		t.Fatalf("later independent message blocked: %d", sender.calls)
	}
	if err := bridge.deliverPending(t.Context(), c, sender); err != nil || sender.calls != 2 {
		t.Fatalf("unknown was blindly retried: %d %v", sender.calls, err)
	}
	pending, err := bridge.groups.Outbox(t.Context(), 10)
	if err != nil || len(pending) != 1 || pending[0].State != "unknown" || pending[0].Seq != 1 {
		t.Fatalf("later delivery advanced earlier truth: %+v %v", pending, err)
	}

	after, e := bridge.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if e != nil || before.SnapshotID != after.SnapshotID {
		t.Fatalf("delivery changed immutable snapshot: %v", e)
	}
	page, e := bridge.groups.Messages(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID, AfterSeq: 2})
	if e != nil || len(page.Events) != 0 || page.DeliveryStates[after.Messages[0].MessageID] != "unknown" || page.DeliveryStates[after.Messages[1].MessageID] != "delivered" {
		t.Fatalf("empty page lost delivery truth: %+v %v", page, e)
	}
	if err = bridge.groups.RecordDelivery(t.Context(), g.ID, 1, "failed", "", g.TopicID); !errors.Is(err, groups.ErrConflict) {
		t.Fatalf("unknown overwritten with failed: %v", err)
	}
}

func TestGroupIMAgentCardDoesNotExposeInternalRoutingIdentifiers(t *testing.T) {
	t.Parallel()
	bridge, g, p, c := groupIMFixture(t)
	const internalEmployee = "6ea19edf-98ee-4802-a921-5e620e167692"
	if _, err := bridge.groups.SendAgent(t.Context(), p, groups.SendAgentRequest{SendRequest: groups.SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "公开回答", IdempotencyKey: "agent-output"}, EmployeeID: internalEmployee}); err != nil {
		t.Fatal(err)
	}
	sender := &groupIMReplyFixture{store: groupChatReplyStore{groups: bridge.groups}}
	if err := bridge.deliverPending(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	visible, _ := json.Marshal(sender.last.Interaction)
	if strings.Contains(string(visible), internalEmployee) || strings.Contains(string(visible), g.Name) || strings.Contains(string(visible), "im-group") {
		t.Fatalf("internal routing leaked into group card: %s", visible)
	}
}

func TestGroupIMSharedOriginalTextAcrossApplications(t *testing.T) {
	t.Parallel()
	bridge, g, p, c := groupIMFixture(t)
	event := conversation.InboundEvent{Provider: c.Provider, TenantID: c.TenantID, ExternalChatID: "im-group", ExternalMessageID: "same-provider-message", EventID: "event", SenderExternalID: "trusted-sender", ChatType: conversation.ChatTypeGroup, RawText: "@_user_1 ask @_user_2", Text: "ask @_user_2"}
	if err := bridge.observe(t.Context(), c, event); err != nil {
		t.Fatal(err)
	}
	other := c
	other.AppID = "another-app"
	event.Text = "@_user_1 ask"
	if err := bridge.observe(t.Context(), other, event); err != nil {
		t.Fatal(err)
	}
	snapshot, err := bridge.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if err != nil || len(snapshot.Messages) != 1 || snapshot.Messages[0].Text != event.RawText {
		t.Fatalf("shared original: %+v %v", snapshot, err)
	}
}
