package groupchat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/storepg"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// fileBodies 是真实文件 I/O 的失败注入边界；S3 集成用同一生产 BodyStore 实现。
type fileBodies struct {
	root string
	fail bool
}

func (f *fileBodies) Put(_ context.Context, k string, b []byte, _ string) (string, error) {
	if f.fail {
		return "", errors.New("offline")
	}
	p := filepath.Join(f.root, k)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return "", e
	}
	return gc.Digest(b), os.WriteFile(p, b, 0600)
}
func (f *fileBodies) Get(_ context.Context, k string, max int64) ([]byte, error) {
	if f.fail {
		return nil, errors.New("offline")
	}
	b, e := os.ReadFile(filepath.Join(f.root, k))
	if int64(len(b)) > max {
		return nil, ErrInvalid
	}
	return b, e
}
func person(id, ws string) iam.Principal {
	return iam.Principal{SubjectID: id, Status: iam.UserActive, WorkspaceIDs: []string{ws}}
}
func serviceFixture(t *testing.T) (*Service, *fileBodies, iam.Principal, Group) {
	t.Helper()
	pool, e := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(pool.Close)
	body := &fileBodies{root: t.TempDir()}
	s, e := New(t.Context(), pool, body)
	if e != nil {
		t.Fatal(e)
	}
	if err := storepg.EnsureSchema(t.Context(), pool, storepg.DefaultSchema); err != nil {
		t.Fatal(err)
	}
	memStore, err := storepg.New(pool, storepg.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemoryStore(memStore); err != nil {
		t.Fatal(err)
	}
	p := person("alice", "workspace-a")
	g, e := s.Create(t.Context(), p, CreateRequest{Name: "共同讨论", WorkspaceID: "workspace-a", IdempotencyKey: "create"})
	if e != nil {
		t.Fatal(e)
	}
	return s, body, p, g
}
func send(t *testing.T, s *Service, p iam.Principal, g Group, key, text string) SendResult {
	t.Helper()
	v, e := s.Send(t.Context(), p, SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: text, IdempotencyKey: key})
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func TestPostgresSharedHistoryPermissionsAndRevisions(t *testing.T) {
	s, b, a, g := serviceFixture(t)
	ctx := t.Context()
	bob := person("bob", "workspace-b")
	eve := person("eve", "workspace-a")
	if _, e := s.Get(ctx, bob, g.ID); !errors.Is(e, ErrForbidden) {
		t.Fatalf("nonmember: %v", e)
	}
	var e error
	g, e = s.SetMember(ctx, a, MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: Member{UserID: bob.SubjectID, WorkspaceID: "workspace-b", Read: true, Write: true, HistoryFrom: 1}})
	if e != nil {
		t.Fatal(e)
	}
	first := send(t, s, a, g, "a-1", "第一条")
	second := send(t, s, bob, g, "b-1", "跨Workspace公开回复")
	if first.Event.Seq != 1 || second.Event.Seq != 2 {
		t.Fatal("nonmonotonic sequence")
	}
	for _, p := range []iam.Principal{eve, person("bob", "workspace-a")} {
		if _, e = s.Get(ctx, p, g.ID); !errors.Is(e, ErrForbidden) {
			t.Fatalf("wrong owner/workspace accepted: %v", e)
		}
	}
	replay := send(t, s, a, g, "a-1", "第一条")
	if !replay.Replayed || replay.Event.MessageID != first.Event.MessageID {
		t.Fatal("replay changed message")
	}
	if _, e = s.Send(ctx, a, SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "changed", IdempotencyKey: "a-1"}); !errors.Is(e, ErrConflict) {
		t.Fatalf("key collision: %v", e)
	}
	revised, e := s.Revise(ctx, a, RevisionRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "纠正后", IdempotencyKey: "edit"}, MessageID: first.Event.MessageID, ExpectedRevision: 1})
	if e != nil || revised.Event.Seq != 3 || revised.Event.Revision != 2 {
		t.Fatalf("revision: %+v %v", revised, e)
	}
	n := int64(2)
	old, e := s.Context(ctx, bob, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID, CutoffSeq: &n})
	if e != nil || old.Messages[0].Text != "第一条" {
		t.Fatalf("historical snapshot: %+v %v", old, e)
	}
	now, e := s.Context(ctx, bob, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if e != nil || now.Messages[1].Text != "纠正后" {
		t.Fatalf("revision projection: %+v %v", now, e)
	}
	same, e := s.Context(ctx, a, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if e != nil || same.Digest != now.Digest {
		t.Fatal("same scope/watermark must match")
	}
	// 创建者离开：其本人不再读取，另一个 Workspace 的成员仍从共享存储读取。
	g, e = s.SetMember(ctx, a, MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: Member{UserID: a.SubjectID, WorkspaceID: "workspace-a", HistoryFrom: 1}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Context(ctx, bob, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID}); e != nil {
		t.Fatalf("creator offline blocks shared history: %v", e)
	}
	b.fail = true
	if _, e = s.Context(ctx, bob, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID}); !errors.Is(e, ErrWaitingContext) {
		t.Fatalf("missing body marked complete: %v", e)
	}
}
func TestPostgresBarrierGenerationRevocationAndFrozenN(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	send(t, s, p, g, "one", "N=1")
	binding := gc.Binding{OwnerID: p.SubjectID, ConsumerID: "conversation", RuntimeGeneration: "opaque-one"}
	if e := s.RegisterConsumer(ctx, p, g.ID, binding); e != nil {
		t.Fatal(e)
	}
	request := PrepareRequest{ReadRequest: ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID}, Binding: binding}
	snap, e := s.Prepare(ctx, p, request)
	if e != nil {
		t.Fatal(e)
	}
	ack := gc.Acknowledge(snap, binding)
	if _, e = s.Admit(ctx, p, "turn-1", ack); !errors.Is(e, ErrWaitingContext) {
		t.Fatalf("admission before persistent ACK: %v", e)
	}
	bad := ack
	bad.AppliedSeq++
	if e = s.Ack(ctx, p, bad); !errors.Is(e, ErrConflict) {
		t.Fatalf("inflated ACK: %v", e)
	}
	if e = s.Ack(ctx, p, ack); e != nil {
		t.Fatal(e)
	}
	send(t, s, p, g, "two", "N=2")
	frozen, e := s.Admit(ctx, p, "turn-1", ack)
	if e != nil || frozen.CutoffSeq != 1 {
		t.Fatalf("N moved during execution: %+v %v", frozen, e)
	}
	newer, e := s.Prepare(ctx, p, request)
	if e != nil {
		t.Fatal(e)
	}
	next := gc.Acknowledge(newer, binding)
	if e = s.Ack(ctx, p, next); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Admit(ctx, p, "turn-1", next); !errors.Is(e, ErrConflict) {
		t.Fatalf("changed in-flight snapshot: %v", e)
	}
	fresh := binding
	fresh.RuntimeGeneration = "opaque-two"
	if e = s.RegisterConsumer(ctx, p, g.ID, fresh); e != nil {
		t.Fatal(e)
	}
	if e = s.Ack(ctx, p, next); !errors.Is(e, ErrConflict) {
		t.Fatalf("old runtime ACK: %v", e)
	}
	if _, e = s.Prepare(ctx, p, request); !errors.Is(e, ErrConflict) {
		t.Fatalf("old runtime reclaimed generation: %v", e)
	}
	request.Binding = fresh
	newer, e = s.Prepare(ctx, p, request)
	if e != nil {
		t.Fatal(e)
	}
	next = gc.Acknowledge(newer, fresh)
	g, e = s.SetMember(ctx, p, MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: Member{UserID: p.SubjectID, WorkspaceID: "workspace-a", Read: true, Write: true, HistoryFrom: 2}})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Ack(ctx, p, next); !errors.Is(e, ErrConflict) {
		t.Fatalf("old authorization ACK: %v", e)
	}
	page, e := s.Messages(ctx, p, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID, AfterSeq: 0})
	if e != nil || page.CoveredThrough != 2 || len(page.Events) != 1 || page.Events[0].Seq != 2 {
		t.Fatalf("filtered coverage: %+v %v", page, e)
	}
	if _, e = s.Messages(ctx, p, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID, Generation: "older-log"}); !errors.Is(e, ErrConflict) {
		t.Fatalf("old log generation: %v", e)
	}
}
func TestPostgresConcurrentDedupOfflineCatchupAndChannel(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	channel := Channel{Provider: "lark", InstallationID: "install", ExternalGroupID: "chat"}
	if e := s.BindChannel(ctx, p, g.ID, channel); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := s.Send(ctx, p, SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "once", IdempotencyKey: "same"})
			errs <- e
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 4; i++ {
		send(t, s, p, g, fmt.Sprint(i), fmt.Sprint(i))
	}
	page, e := s.Messages(ctx, p, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID, Limit: 2})
	if e != nil || len(page.Events) != 2 || page.CommittedSeq != 5 {
		t.Fatalf("catchup first: %+v %v", page, e)
	}
	next, e := s.Messages(ctx, p, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID, Generation: page.Generation, AfterSeq: page.CoveredThrough, Limit: 10})
	if e != nil || len(next.Events) != 3 || next.CoveredThrough != 5 {
		t.Fatalf("catchup next: %+v %v", next, e)
	}
	deliveries, e := s.Outbox(ctx, 10)
	if e != nil || len(deliveries) != 5 {
		t.Fatalf("outbox: %v %v", deliveries, e)
	}
	if e = s.RecordDelivery(ctx, g.ID, 1, "unknown", ""); e != nil {
		t.Fatal(e)
	}
	if e = s.RecordDelivery(ctx, g.ID, 1, "delivered", "provider-1"); e != nil {
		t.Fatal(e)
	}
	echo, e := s.Ingress(ctx, p, IngressRequest{Channel: channel, ExternalMessageID: "provider-1", Text: "once"})
	if e != nil || !echo.Replayed || echo.Event.Seq != 1 {
		t.Fatalf("echo duplicated: %+v %v", echo, e)
	}
	inbound := IngressRequest{Channel: channel, ExternalMessageID: "external-2", Text: "from IM"}
	im, e := s.Ingress(ctx, p, inbound)
	if e != nil {
		t.Fatal(e)
	}
	again, e := s.Ingress(ctx, p, inbound)
	if e != nil || again.Event.MessageID != im.Event.MessageID || !again.Replayed {
		t.Fatal("inbound duplicate")
	}
	inbound.Text = "changed"
	if _, e = s.Ingress(ctx, p, inbound); !errors.Is(e, ErrConflict) {
		t.Fatalf("inbound same id different payload: %v", e)
	}
}
func TestPostgresS3ProductionBodyStore(t *testing.T) {
	endpoint := os.Getenv("FUSION_GROUPCHAT_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("set FUSION_GROUPCHAT_TEST_S3_ENDPOINT for production S3 adapter")
	}
	client, e := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4("test", "test", ""), Region: "us-east-1"})
	if e != nil {
		t.Fatal(e)
	}
	bucket := "groupchat-test-" + uuid.NewString()
	if e = client.MakeBucket(t.Context(), bucket, minio.MakeBucketOptions{Region: "us-east-1"}); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for object := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true}) {
			if object.Err == nil {
				_ = client.RemoveObject(ctx, bucket, object.Key, minio.RemoveObjectOptions{})
			}
		}
		_ = client.RemoveBucket(ctx, bucket)
	})
	bodies, e := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: "http://" + endpoint, Bucket: bucket, AccessKey: "test", SecretKey: "test", Region: "us-east-1"})
	if e != nil {
		t.Fatal(e)
	}
	pool, e := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	s, e := New(t.Context(), pool, bodies)
	if e != nil {
		t.Fatal(e)
	}
	p := person("owner", "workspace")
	g, e := s.Create(t.Context(), p, CreateRequest{Name: "S3", WorkspaceID: "workspace", IdempotencyKey: "s3"})
	if e != nil {
		t.Fatal(e)
	}
	send(t, s, p, g, "message", "真实S3正文")
	// 重建服务证明读取不依赖进程缓存；PG 只保留引用而非正文。
	s, e = New(t.Context(), pool, bodies)
	if e != nil {
		t.Fatal(e)
	}
	snap, e := s.Context(t.Context(), p, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if e != nil || len(snap.Messages) != 1 || snap.Messages[0].Text != "真实S3正文" {
		t.Fatalf("S3 snapshot: %+v %v", snap, e)
	}
	var columns int
	e = pool.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns WHERE table_name LIKE 'fusion_group_%' AND column_name IN ('text','body','content','document','payload')`).Scan(&columns)
	if e != nil || columns != 0 {
		t.Fatalf("PG has body columns: %d %v", columns, e)
	}
}

func TestPostgresDeliveryClaimCheckpointAndUnknown(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	if e := s.BindChannel(ctx, p, g.ID, Channel{Provider: "lark", InstallationID: "install", ExternalGroupID: "chat"}); e != nil {
		t.Fatal(e)
	}
	message := send(t, s, p, g, "one", "正文")
	claimed, e := s.ClaimDelivery(ctx, p, g.ID, 1)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ClaimDelivery(ctx, p, g.ID, 1); !errors.Is(e, ErrConflict) {
		t.Fatalf("duplicate worker claim: %v", e)
	}
	raw := []byte(`{"messageId":"real-provider-id","cardId":"card","mutable":true,"closed":true,"sequence":0}`)
	if e = s.SaveDeliveryCheckpoint(ctx, g.ID, 1, "old-token", raw, "real-provider-id"); !errors.Is(e, ErrConflict) {
		t.Fatalf("old sender changed checkpoint: %v", e)
	}
	if e = s.CompleteDelivery(ctx, g.ID, 1, claimed.Token); !errors.Is(e, ErrConflict) {
		t.Fatalf("fake delivered without provider receipt: %v", e)
	}
	if e = s.SaveDeliveryCheckpoint(ctx, g.ID, 1, claimed.Token, raw, "real-provider-id"); e != nil {
		t.Fatal(e)
	}
	if e = s.CompleteDelivery(ctx, g.ID, 1, claimed.Token); e != nil {
		t.Fatal(e)
	}
	revised, e := s.Revise(ctx, p, RevisionRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "更正正文", IdempotencyKey: "edit"}, MessageID: message.Event.MessageID, ExpectedRevision: 1})
	if e != nil {
		t.Fatal(e)
	}
	claimRevision, e := s.ClaimDelivery(ctx, p, g.ID, revised.Event.Seq)
	if e != nil || string(claimRevision.Checkpoint) != string(raw) {
		t.Fatalf("revision must reuse original external message: %+v %v", claimRevision, e)
	}
	pending, e := s.Outbox(ctx, 10)
	if e != nil || len(pending) != 1 || pending[0].State != "unknown" {
		t.Fatalf("unknown must stay visible: %+v %v", pending, e)
	}
}

func TestPostgresSharedSummaryReferencesAndRevokedOriginals(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	for i := 0; i < 66; i++ {
		send(t, s, p, g, fmt.Sprint(i), fmt.Sprintf("message-%d 原始内容", i))
	}
	one, e := s.Context(t.Context(), p, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if e != nil {
		t.Fatal(e)
	}
	two, e := s.Context(t.Context(), p, ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if e != nil || one.Digest != two.Digest || one.SummaryPolicy != "excerpt-v1" || one.SummaryThrough != 2 || len(one.SummaryReferences) != 2 || len(one.Messages) != 64 {
		t.Fatalf("shared summary: %+v %v", one, e)
	}
	ref := one.SummaryReferences[0]
	original, e := s.MessageRevision(t.Context(), p, g.ID, g.TopicID, ref.MessageID, ref.Revision)
	if e != nil || original.Digest != ref.Digest || original.Text != "message-0 原始内容" {
		t.Fatalf("original lookup: %+v %v", original, e)
	}
	_, e = s.SetMember(t.Context(), p, MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: Member{UserID: p.SubjectID, WorkspaceID: "workspace-a", Read: true, Write: true, HistoryFrom: 3}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.MessageRevision(t.Context(), p, g.ID, g.TopicID, ref.MessageID, ref.Revision); !errors.Is(e, ErrNotFound) {
		t.Fatalf("reference bypasses current history authorization: %v", e)
	}
}

func TestPostgresTopicsHaveIndependentWatermarksAndCannotCrossGroup(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	send(t, s, p, g, "default", "默认话题")
	one, e := s.EnsureTopic(ctx, p, g.ID, "thread-one")
	if e != nil {
		t.Fatal(e)
	}
	two, e := s.EnsureTopic(ctx, p, g.ID, "thread-two")
	if e != nil {
		t.Fatal(e)
	}
	same, e := s.EnsureTopic(ctx, p, g.ID, "thread-one")
	if e != nil || same.ID != one.ID {
		t.Fatal("thread mapping is unstable")
	}
	for i, topic := range []Topic{one, two} {
		result, err := s.Send(ctx, p, SendRequest{GroupChatID: g.ID, TopicID: topic.ID, Text: topic.ExternalThreadID, IdempotencyKey: fmt.Sprintf("thread-%d", i)})
		if err != nil || result.Event.Seq != 1 {
			t.Fatalf("topic watermark not independent: %+v %v", result, err)
		}
	}
	for _, topic := range []Topic{one, two} {
		snapshot, err := s.Context(ctx, p, ReadRequest{GroupChatID: g.ID, TopicID: topic.ID})
		if err != nil || len(snapshot.Messages) != 1 || snapshot.Messages[0].Text != topic.ExternalThreadID || snapshot.Generation != topic.Generation {
			t.Fatalf("cross-topic content: %+v %v", snapshot, err)
		}
	}
	other, e := s.Create(ctx, p, CreateRequest{Name: "另一群", WorkspaceID: "workspace-a", IdempotencyKey: "another"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Messages(ctx, p, ReadRequest{GroupChatID: other.ID, TopicID: one.ID}); !errors.Is(e, ErrNotFound) {
		t.Fatalf("cross-group topic accepted: %v", e)
	}
	binding := gc.Binding{OwnerID: p.SubjectID, ConsumerID: "consumer-one", RuntimeGeneration: "runtime"}
	if e = s.RegisterConsumer(ctx, p, g.ID, binding, one.ID); e != nil {
		t.Fatal(e)
	}
	snapshot, e := s.Prepare(ctx, p, PrepareRequest{ReadRequest: ReadRequest{GroupChatID: g.ID, TopicID: one.ID}, Binding: binding})
	if e != nil {
		t.Fatal(e)
	}
	ack := gc.Acknowledge(snapshot, binding)
	if e = s.Ack(ctx, p, ack); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Admit(ctx, p, "thread-turn", ack); e != nil {
		t.Fatal(e)
	}
	got, e := s.Get(ctx, p, g.ID)
	if e != nil || len(got.Topics) != 3 {
		t.Fatalf("topics listing: %+v %v", got.Topics, e)
	}
}

func TestPostgresVerifiedChannelMembershipNeverRestoresRevocation(t *testing.T) {
	s, _, alice, _ := serviceFixture(t)
	ctx := t.Context()
	channel := Channel{Provider: "lark", InstallationID: "verified-install", ExternalGroupID: "verified-group"}
	g, e := s.EnsureVerifiedChannel(ctx, alice, channel, "workspace-a")
	if e != nil {
		t.Fatal(e)
	}
	again, e := s.EnsureVerifiedChannel(ctx, alice, channel, "workspace-a")
	if e != nil || again.ID != g.ID {
		t.Fatal("verified channel mapping changed")
	}
	send(t, s, alice, g, "before", "before join")
	thread, e := s.EnsureTopic(ctx, alice, g.ID, "old-thread")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Send(ctx, alice, SendRequest{GroupChatID: g.ID, TopicID: thread.ID, Text: "old thread text", IdempotencyKey: "old-thread"}); e != nil {
		t.Fatal(e)
	}
	bob := person("bob", "workspace-b")
	joined, e := s.EnsureVerifiedChannel(ctx, bob, channel, "workspace-b")
	if e != nil || joined.ID != g.ID || joined.Membership.HistoryFrom != 2 {
		t.Fatalf("joined without correct historical boundary: %+v %v", joined, e)
	}
	if _, e = s.Send(ctx, bob, SendRequest{GroupChatID: g.ID, TopicID: thread.ID, Text: "my visible new reply", IdempotencyKey: "new-thread"}); e != nil {
		t.Fatal(e)
	}
	snap, e := s.Context(ctx, bob, ReadRequest{GroupChatID: g.ID, TopicID: thread.ID})
	if e != nil || len(snap.Messages) != 1 || snap.Messages[0].Text != "my visible new reply" {
		t.Fatalf("thread historical boundary: %+v %v", snap, e)
	}
	future, e := s.EnsureTopic(ctx, alice, g.ID, "new-thread")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Send(ctx, bob, SendRequest{GroupChatID: g.ID, TopicID: future.ID, Text: "new topic first visible", IdempotencyKey: "new-topic"}); e != nil {
		t.Fatal(e)
	}
	snap, e = s.Context(ctx, bob, ReadRequest{GroupChatID: g.ID, TopicID: future.ID})
	if e != nil || len(snap.Messages) != 1 || snap.Messages[0].Seq != 1 {
		t.Fatalf("new topic inherited another topic watermark: %+v %v", snap, e)
	}
	current, e := s.Get(ctx, alice, g.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.SetMember(ctx, alice, MemberRequest{GroupChatID: g.ID, ExpectedRevision: current.AudienceRevision, Member: Member{UserID: "bob", WorkspaceID: "workspace-b", HistoryFrom: 1}}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.EnsureVerifiedChannel(ctx, bob, channel, "workspace-b"); !errors.Is(e, ErrForbidden) {
		t.Fatalf("inbound restored revoked member: %v", e)
	}
}
func TestPostgresAgentReplyKeepsTrustedEmployeeAuthor(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	reply, e := s.SendAgent(ctx, p, SendAgentRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "公开最终结果", IdempotencyKey: "work-final"}, EmployeeID: "employee-1"})
	if e != nil || reply.Event.ActorID != "employee-1" || reply.Event.SenderID != p.SubjectID || reply.Event.TargetActorID != "" || reply.Event.Source != "agent" {
		t.Fatalf("agent author: %+v %v", reply, e)
	}
	if _, e = s.Revise(ctx, p, RevisionRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "fake human text", IdempotencyKey: "edit-agent"}, MessageID: reply.Event.MessageID, ExpectedRevision: 1}); !errors.Is(e, ErrForbidden) {
		t.Fatalf("human rewrote agent identity: %v", e)
	}
}
