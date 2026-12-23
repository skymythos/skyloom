package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type groupCardSender struct {
	store          imgateway.ReplyDeliveryStore
	replies        []imgateway.Reply
	creates        int
	pendingFailure bool
}

func (s *groupCardSender) SendBotReply(ctx context.Context, r imgateway.Reply) error {
	s.replies = append(s.replies, r)
	if len(r.Delivery) == 0 {
		s.creates++
	}
	r.ExternalMessageID = "same-provider-message"
	checkpoint := json.RawMessage(`{"cardId":"card","messageId":"same-provider-message","sequence":3,"closed":false}`)
	if s.pendingFailure {
		checkpoint = json.RawMessage(`{"cardId":"card","messageId":"same-provider-message","sequence":3,"closed":false,"pending":{"uuid":"same-operation","sequence":4,"kind":"content","text":"公开增量"}}`)
	}
	if err := s.store.SaveReplyDelivery(ctx, r, checkpoint); err != nil {
		return err
	}
	if s.pendingFailure {
		return errors.New("uncertain content response")
	}
	return nil
}

func groupProgressFixture(t *testing.T, requested ...bool) (*groupExecutionFixture, *groupChatIM, larkChannelBootstrap, *groupCardSender) {
	t.Helper()
	return groupProgressProviderFixture(t, "lark", len(requested) > 0 && requested[0])
}

func groupProgressProviderFixture(t *testing.T, provider string, threaded bool) (*groupExecutionFixture, *groupChatIM, larkChannelBootstrap, *groupCardSender) {
	t.Helper()
	f := newGroupExecutionFixture(t)
	c := larkChannelBootstrap{Provider: provider, TenantID: "tenant", AppID: "app", OrganizationID: "org"}
	source := groups.InvocationSource{Provider: c.Provider, InstallationID: groupChatInstallation(c), TenantID: c.TenantID, ExternalGroupID: "im-group", ExternalMessageID: "original-message", ExternalThreadID: "original-message", SenderID: "trusted-sender"}
	thread := ""
	if threaded {
		source.ReplyInThread, thread = true, source.ExternalMessageID
	}
	channel := groups.Channel{Provider: c.Provider, InstallationID: source.InstallationID, ExternalGroupID: source.ExternalGroupID}
	if err := f.service.BindChannel(t.Context(), f.p, f.g.ID, channel); err != nil {
		t.Fatal(err)
	}
	sent, err := f.service.Ingress(t.Context(), f.p, groups.IngressRequest{Channel: channel, ExternalMessageID: source.ExternalMessageID, ExternalThreadID: thread, Text: "公开群任务", TargetActorID: f.q.EmployeeID, Invocation: &source})
	if err != nil {
		t.Fatal(err)
	}
	if thread != "" {
		topic, err := f.service.EnsureTopic(t.Context(), f.p, f.g.ID, thread)
		if err != nil {
			t.Fatal(err)
		}
		f.q.TopicID = topic.ID
		// 此模拟执行会话与本次话题绑定，不能复用默认群话题的旧会话。
		f.chats.detail.Turns[0].Instructions.Sources[0].Version = topic.ID
	}
	snapshot, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.q.TopicID})
	if err != nil {
		t.Fatal(err)
	}
	f.q.MessageID, f.q.SnapshotID, f.q.CutoffSeq = sent.Event.MessageID, snapshot.SnapshotID, snapshot.CutoffSeq
	if _, err = f.x.Execute(t.Context(), f.p, "execute", f.q); err != nil {
		t.Fatal(err)
	}
	f.x.employees = replyEmployeeFixture{employee.Root}
	f.chats.detail.Turns = []chat.Turn{{ID: "actual-turn", Status: chat.TurnRunning, Instructions: &chat.InstructionSnapshot{Sources: []chat.InstructionSource{{Kind: "group_context", ID: f.q.SnapshotID, Enabled: true}, {Kind: "employee_assignment", ID: f.q.EmployeeID, Enabled: true}, {Kind: "employee_identity", ID: "root-author", Enabled: true}}}}}
	store := f.x.receipts.(postgresGroupExecutions)
	b := newGroupChatIM(f.service, groupIMIdentityFixture{f.p}, groupIMAllowlist(true))
	b.progress = &groupChatProgress{store: store, employees: f.x.employees}
	sender := &groupCardSender{store: groupChatReplyStore{groups: f.service, progress: b.progress}}
	return f, b, c, sender
}
func projectGroupCard(t *testing.T, f *groupExecutionFixture) {
	t.Helper()
	if err := reconcileGroupReplies(t.Context(), f.x.receipts.(postgresGroupExecutions), f.x, f.service, groupIMIdentityFixture{f.p}); err != nil {
		t.Fatal(err)
	}
}
func dueGroupCard(t *testing.T, b *groupChatIM) {
	t.Helper()
	if _, err := b.progress.store.pool.Exec(t.Context(), `UPDATE fusion_group_execution_cards SET available_at=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
}

func TestGroupProgressUsesOneCardThroughPublicAnswerAndFinal(t *testing.T) {
	t.Parallel()
	f, b, c, sender := groupProgressFixture(t)
	projectGroupCard(t, f)
	if err := b.deliverProgress(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != 1 || !sender.replies[0].Streaming || sender.replies[0].Text != "正在思考…" {
		t.Fatalf("missing early card: %+v", sender.replies)
	}
	f.chats.detail.Messages = []chat.Message{{TurnID: "other", Role: "assistant", Text: "私人旧任务"}, {TurnID: "actual-turn", Role: "assistant", Action: "role_agent_result", Text: "私人成员结果"}}
	f.chats.detail.Events = []chat.Event{
		{Cursor: 1, TurnID: "actual-turn", Type: chat.EventAgentACP, Data: json.RawMessage(`{"kind":"thought","text":"私有思考"}`)},
		{Cursor: 2, TurnID: "actual-turn", Type: chat.EventAgentACP, Data: json.RawMessage(`{"kind":"message","text":"公开增量"}`)},
		{Cursor: 3, TurnID: "other", Type: chat.EventAgentACP, Data: json.RawMessage(`{"kind":"message","text":"私人旧事件"}`)},
	}
	projectGroupCard(t, f)
	dueGroupCard(t, b)
	if err := b.deliverProgress(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != 2 || sender.replies[1].Text != "公开增量" || len(sender.replies[1].Delivery) == 0 {
		t.Fatalf("bad partial: %+v", sender.replies)
	}
	f.chats.detail.Turns[0].Status = chat.TurnSucceeded
	f.chats.detail.Messages = append(f.chats.detail.Messages, chat.Message{TurnID: "actual-turn", Role: "assistant", Text: "公开最终回答"})
	projectGroupCard(t, f)
	if err := b.deliverPending(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	last := sender.replies[len(sender.replies)-1]
	if last.Streaming || last.Text != "公开最终回答" || last.Interaction == nil || !strings.Contains(string(last.Delivery), "same-provider-message") || sender.creates != 1 {
		t.Fatalf("final created another card: %+v creates=%d", last, sender.creates)
	}
	before := len(sender.replies)
	if err := b.deliverPending(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != before {
		t.Fatal("completed card regressed")
	}
	snap, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
	if err != nil || snap.CutoffSeq != 3 || snap.Messages[2].Text != "公开最终回答" {
		t.Fatalf("progress polluted shared context: %+v %v", snap, err)
	}
}

func TestGroupProgressPendingCheckpointSurvivesWorkerRestart(t *testing.T) {
	t.Parallel()
	f, b, c, sender := groupProgressFixture(t)
	projectGroupCard(t, f)
	sender.pendingFailure = true
	if err := b.deliverProgress(t.Context(), c, sender); err == nil {
		t.Fatal("expected uncertain transport")
	}
	// 新装配恢复同一持久 SDK 操作，而不是重建消息。
	restarted := newGroupChatIM(f.service, groupIMIdentityFixture{f.p}, groupIMAllowlist(true))
	restarted.progress = &groupChatProgress{store: b.progress.store, employees: f.x.employees}
	dueGroupCard(t, restarted)
	sender.pendingFailure = false
	if err := restarted.deliverProgress(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	if sender.creates != 1 || !strings.Contains(string(sender.replies[1].Delivery), "same-operation") {
		t.Fatalf("lost pending checkpoint: %+v", sender.replies)
	}
	stale := sender.replies[0]
	if err := b.progress.saveCheckpoint(t.Context(), stale, json.RawMessage(`{"messageId":"old"}`)); !errors.Is(err, groups.ErrConflict) {
		t.Fatalf("old lease overwrote checkpoint: %v", err)
	}
}

func TestGroupProgressFinalWaitsForLeaseAndRevocationBlocksOutput(t *testing.T) {
	t.Parallel()
	f, b, c, sender := groupProgressFixture(t)
	projectGroupCard(t, f)
	b.allowlist = groupIMAllowlist(false)
	if err := b.deliverProgress(t.Context(), c, sender); !errors.Is(err, groups.ErrForbidden) || len(sender.replies) != 0 {
		t.Fatalf("revoked group leaked: %v", err)
	}
	b.allowlist = groupIMAllowlist(true)
	dueGroupCard(t, b)
	if err := b.deliverProgress(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	old := sender.replies[0]
	if _, err := b.progress.store.pool.Exec(t.Context(), `UPDATE fusion_group_execution_cards SET lease_token='busy',lease_until=clock_timestamp()+interval '30 seconds'`); err != nil {
		t.Fatal(err)
	}
	f.chats.detail.Turns[0].Status = chat.TurnSucceeded
	f.chats.detail.Messages = []chat.Message{{TurnID: "actual-turn", Role: "assistant", Text: "最终回答"}}
	projectGroupCard(t, f)
	if err := b.deliverPending(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != 1 {
		t.Fatal("final raced active progress worker")
	}
	if _, err := b.progress.store.pool.Exec(t.Context(), `UPDATE fusion_group_execution_cards SET lease_until=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if err := b.deliverPending(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != 2 {
		t.Fatal("expired progress lease blocked final forever")
	}
	if err := b.progress.saveCheckpoint(t.Context(), old, json.RawMessage(`{"messageId":"old"}`)); !errors.Is(err, groups.ErrConflict) {
		t.Fatalf("final fencing failed: %v", err)
	}
}

func TestGroupProgressObjectReferencesMatchProductionStoreContract(t *testing.T) {
	t.Parallel()
	f, b, c, sender := groupProgressFixture(t)
	projectGroupCard(t, f)
	if err := b.deliverProgress(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	var body, checkpoint, metadata string
	if err := b.progress.store.pool.QueryRow(t.Context(), `SELECT body_key,checkpoint_key,row_to_json(c)::text FROM fusion_group_execution_cards c`).Scan(&body, &checkpoint, &metadata); err != nil {
		t.Fatal(err)
	}
	production, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: "http://127.0.0.1:1", Bucket: "fixture", AccessKey: "fixture", SecretKey: "fixture", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, key := range []string{body, checkpoint} {
		if _, err = production.Put(canceled, key, []byte("fixture"), "application/json"); errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("production rejects object key %q", key)
		}
		if _, err = production.Get(canceled, key, 256<<10); errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("production rejects read key %q", key)
		}
	}
	if strings.Contains(metadata, "正在思考") || strings.Contains(metadata, "same-provider-message") {
		t.Fatal("PG contains card body or SDK payload")
	}
}

type revokedProgressTarget struct{ target string }

func (r revokedProgressTarget) Get(ctx context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	if id == r.target {
		return employee.View{}, employee.ErrForbidden
	}
	return (replyEmployeeFixture{employee.Root}).Get(ctx, p, id, scope)
}
func TestGroupProgressRechecksTargetAndGroupWriteAuthority(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"target", "write", "history"} {
		t.Run(mode, func(t *testing.T) {
			f, b, c, sender := groupProgressFixture(t)
			projectGroupCard(t, f)
			switch mode {
			case "target":
				b.progress.employees = revokedProgressTarget{f.q.EmployeeID}
			case "write":
				if _, err := b.progress.store.pool.Exec(t.Context(), `UPDATE fusion_group_members SET can_write=false WHERE group_id=$1 AND user_id=$2`, f.g.ID, f.p.SubjectID); err != nil {
					t.Fatal(err)
				}
			case "history":
				if _, err := b.progress.store.pool.Exec(t.Context(), `UPDATE fusion_group_members SET history_from=$3 WHERE group_id=$1 AND user_id=$2`, f.g.ID, f.p.SubjectID, f.q.CutoffSeq+1); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.deliverProgress(t.Context(), c, sender); err == nil || len(sender.replies) != 0 {
				t.Fatalf("revocation leaked card: %v %+v", err, sender.replies)
			}
		})
	}
}

func TestGroupProgressRejectsLateOlderProjection(t *testing.T) {
	t.Parallel()
	f, b, c, sender := groupProgressFixture(t)
	old := f.chats.detail
	old.Events = []chat.Event{{Cursor: 10, TurnID: "actual-turn", Type: chat.EventAgentACP, Data: json.RawMessage(`{"kind":"message","text":"旧回答"}`)}}
	f.chats.detail.Events = []chat.Event{{Cursor: 20, TurnID: "actual-turn", Type: chat.EventAgentACP, Data: json.RawMessage(`{"kind":"message","text":"新回答"}`)}}
	projectGroupCard(t, f)
	var intent groupExecutionIntent
	if err := b.progress.store.pool.QueryRow(t.Context(), `SELECT id FROM fusion_group_executions`).Scan(&intent.ID); err != nil {
		t.Fatal(err)
	}
	intent.TurnID = "actual-turn"
	if err := b.progress.store.projectProgress(t.Context(), intent, old); err != nil {
		t.Fatal(err)
	}
	if err := b.deliverProgress(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != 1 || sender.replies[0].Text != "新回答" {
		t.Fatalf("late projection regressed: %+v", sender.replies)
	}
}

// 旧accepted执行已有未知结果的进度检查点；合并后最终输出仍等待旧lease并接管原卡片。
func TestGroupProgressLegacyFinalKeepsCheckpointAndLease(t *testing.T) {
	t.Parallel()
	f, b, c, sender := groupProgressFixture(t, true)
	ctx := t.Context()
	projectGroupCard(t, f)
	sender.pendingFailure = true
	if err := b.deliverProgress(ctx, c, sender); err == nil {
		t.Fatal("expected uncertain progress send")
	}
	if sender.creates != 1 {
		t.Fatal("missing original card")
	}
	oldReply := sender.replies[0]
	pool := b.progress.store.pool
	if _, err := pool.Exec(ctx, `UPDATE fusion_group_execution_cards SET lease_token='old-worker',lease_until=clock_timestamp()+interval '30 seconds'`); err != nil {
		t.Fatal(err)
	}
	// 旧版本并未把组织存在channel；由已验证invocation审计恢复，再与确定的canonical合并。
	if _, err := pool.Exec(ctx, `UPDATE fusion_group_invocations SET source=jsonb_set(source,'{OrganizationID}','"org"')`); err != nil {
		t.Fatal(err)
	}
	canonical, err := f.service.Create(ctx, f.p, groups.CreateRequest{Name: "canonical", WorkspaceID: "workspace", IdempotencyKey: "canonical"})
	if err != nil {
		t.Fatal(err)
	}
	route := groups.Channel{NamespaceID: "org", Provider: c.Provider, InstallationID: "installation:canonical", ExternalGroupID: "im-group"}
	if err = f.service.BindChannel(ctx, f.p, canonical.ID, route); err != nil {
		t.Fatal(err)
	}
	if err = f.service.ConsolidateLegacyChannels(ctx); err != nil {
		t.Fatal(err)
	}
	mapped, err := f.service.CanonicalGroupID(ctx, f.g.ID)
	if err != nil || mapped != canonical.ID {
		t.Fatalf("not consolidated %s %v", mapped, err)
	}
	f.chats.detail.Turns[0].Status = chat.TurnSucceeded
	f.chats.detail.Messages = []chat.Message{{TurnID: "actual-turn", Role: "assistant", Text: "canonical final"}}
	projectGroupCard(t, f)
	outgoing, err := f.service.OutboxForInstallation(ctx, c.Provider, groupChatInstallation(c), 10)
	if err != nil || len(outgoing) != 1 || outgoing[0].GroupChatID != canonical.ID || outgoing[0].TopicID == f.q.TopicID {
		t.Fatalf("final route not canonical %+v %v", outgoing, err)
	}
	sender.pendingFailure = false
	if err = b.deliverPending(ctx, c, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != 1 {
		t.Fatal("canonical final bypassed old progress lease")
	}
	if _, err = pool.Exec(ctx, `UPDATE fusion_group_execution_cards SET lease_until=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if err = b.deliverPending(ctx, c, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != 2 || sender.creates != 1 || !strings.Contains(string(sender.replies[1].Delivery), "same-operation") {
		t.Fatalf("lost pending original card %+v creates=%d", sender.replies, sender.creates)
	}
	if !sender.replies[1].Threaded || sender.replies[1].ReplyTo != "original-message" {
		t.Fatalf("lost original thread %+v", sender.replies[1])
	}
	var originalGroup, originalTopic, snapshot, state string
	if err = pool.QueryRow(ctx, `SELECT e.group_id,e.topic_id,e.snapshot_id,c.state FROM fusion_group_executions e JOIN fusion_group_execution_cards c ON c.execution_id=e.id`).Scan(&originalGroup, &originalTopic, &snapshot, &state); err != nil {
		t.Fatal(err)
	}
	if originalGroup != f.g.ID || originalTopic != f.q.TopicID || snapshot != f.q.SnapshotID || state != "finalizing" {
		t.Fatalf("rewrote native references %s %s %s %s", originalGroup, originalTopic, snapshot, state)
	}
	if err = b.progress.saveCheckpoint(ctx, oldReply, json.RawMessage(`{"messageId":"stale"}`)); !errors.Is(err, groups.ErrConflict) {
		t.Fatalf("old worker can regress final: %v", err)
	}
	if err = b.deliverPending(ctx, c, sender); err != nil || len(sender.replies) != 2 {
		t.Fatalf("replayed final duplicated %v", err)
	}
}
