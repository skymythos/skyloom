package groupchat

import (
	"errors"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func memorySourceFixture(e gc.Event, topic string) MemorySource {
	return MemorySource{MessageID: e.MessageID, TopicID: topic, Revision: e.Revision, Seq: e.Seq, Digest: e.Digest}
}
func TestGroupMemoryPersistenceCASAndIdempotency(t *testing.T) {
	s, b, p, g := serviceFixture(t)
	ctx := t.Context()
	source := send(t, s, p, g, "source", "部署前核对变更")
	q := RememberRequest{GroupChatID: g.ID, Title: "发布约定", Body: "核对范围", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
	first, err := s.Remember(ctx, p, q)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.Remember(ctx, p, q)
	if err != nil || replay.ID != first.ID || replay.Revision != 1 {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
	q.Body = "changed"
	if _, err = s.Remember(ctx, p, q); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict=%v", err)
	}
	q.ID, q.ExpectedRevision, q.IdempotencyKey = first.ID, 1, "edit"
	second, err := s.Remember(ctx, p, q)
	if err != nil || second.Revision != 2 {
		t.Fatalf("revision=%+v err=%v", second, err)
	}
	q.IdempotencyKey = "stale"
	if _, err = s.Remember(ctx, p, q); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale=%v", err)
	}
	reopened, err := Open(s.db, b)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.SetMemoryStore(s.memory); err != nil {
		t.Fatal(err)
	}
	values, err := reopened.Memories(ctx, p, g.ID)
	if err != nil || len(values) != 1 || values[0].Body != "changed" {
		t.Fatalf("persisted=%+v err=%v", values, err)
	}
	nativeEntries, err := s.memory.ListPage(ctx, groupMemoryScope(g.ID), store.ListQuery{Size: store.DefaultListPageSize, IncludeHidden: true})
	if err != nil || len(nativeEntries.Items) != 1 || nativeEntries.Items[0].BodyMarkdown != "changed" {
		t.Fatalf("expected in-place update without orphan vector, got %+v err=%v", nativeEntries, err)
	}
	history, err := s.memory.HistoryPage(ctx, groupMemoryScope(g.ID), nativeEntries.Items[0].ID, "", store.DefaultListPageSize)
	if err != nil || len(history.Items) != 2 || history.Items[0].Event != "ADD" || history.Items[1].Event != "UPDATE" {
		t.Fatalf("expected continuous ADD->UPDATE history, got %+v err=%v", history, err)
	}
}
func TestGroupMemoryRevocationAndSourceRevision(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	source := send(t, s, p, g, "source", "群决策")
	q := RememberRequest{GroupChatID: g.ID, Title: "决策", Body: "正文", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
	if _, err := s.Remember(ctx, p, q); err != nil {
		t.Fatal(err)
	}
	bob := person("bob", "workspace-b")
	if _, err := s.Memories(ctx, bob, g.ID); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	g, err := s.SetMember(ctx, p, MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: Member{UserID: "bob", WorkspaceID: "workspace-b", Read: true, HistoryFrom: source.Event.Seq + 1}})
	if err != nil {
		t.Fatal(err)
	}
	values, err := s.Memories(ctx, bob, g.ID)
	if err != nil || len(values) != 0 {
		t.Fatalf("history leaked %+v %v", values, err)
	}
	g, err = s.SetMember(ctx, p, MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: Member{UserID: "bob", WorkspaceID: "workspace-b", Read: false, HistoryFrom: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Memories(ctx, bob, g.ID); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	_, err = s.Revise(ctx, p, RevisionRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "新决策", IdempotencyKey: "revise"}, MessageID: source.Event.MessageID, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	values, err = s.Memories(ctx, p, g.ID)
	if err != nil || len(values) != 0 {
		t.Fatalf("outdated source active %+v %v", values, err)
	}
	q.IdempotencyKey = "stale-source"
	if _, err = s.Remember(ctx, p, q); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}
func TestGroupMemoryBodyFailurePreservesVersion(t *testing.T) {
	s, b, p, g := serviceFixture(t)
	ctx := t.Context()
	source := send(t, s, p, g, "source", "事实")
	q := RememberRequest{GroupChatID: g.ID, Title: "事实", Body: "原文", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
	first, err := s.Remember(ctx, p, q)
	if err != nil {
		t.Fatal(err)
	}
	q.ID, q.ExpectedRevision, q.IdempotencyKey, q.Body = first.ID, 1, "edit", "修订"
	b.fail = true
	if _, err = s.Remember(ctx, p, q); err == nil {
		t.Fatal("storage failure ignored")
	}
	b.fail = false
	values, err := s.Memories(ctx, p, g.ID)
	if err != nil || len(values) != 1 || values[0].Revision != 1 || values[0].Body != "原文" {
		t.Fatalf("partial write %+v %v", values, err)
	}
	q.Source.Digest = "wrong"
	if _, err = s.Remember(ctx, p, q); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestGroupMemoryInvalidInputsAndDeletedSource(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	source := send(t, s, p, g, "source", "来源事实")
	q := RememberRequest{GroupChatID: g.ID, Title: "事实", Body: "共同事实", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
	for _, change := range []func(*RememberRequest){
		func(q *RememberRequest) { q.Title = "" }, func(q *RememberRequest) { q.Body = "" }, func(q *RememberRequest) { q.IdempotencyKey = "" }, func(q *RememberRequest) { q.ExpectedRevision = 1 }, func(q *RememberRequest) { q.ID = "unknown" }, func(q *RememberRequest) { q.Source.MessageID = "" }, func(q *RememberRequest) { q.Source.Revision = 0 },
	} {
		bad := q
		change(&bad)
		if _, err := s.Remember(ctx, p, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid=%v", err)
		}
	}
	missing := q
	missing.Source.MessageID = "missing"
	if _, err := s.Remember(ctx, p, missing); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.Remember(ctx, person("outsider", "workspace-a"), q); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := s.Remember(ctx, p, q); err != nil {
		t.Fatal(err)
	}
	_, err := s.Revise(ctx, p, RevisionRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, IdempotencyKey: "delete"}, MessageID: source.Event.MessageID, ExpectedRevision: 1, Deleted: true})
	if err != nil {
		t.Fatal(err)
	}
	values, err := s.Memories(ctx, p, g.ID)
	if err != nil || len(values) != 0 {
		t.Fatalf("withdrawn source remains visible %+v %v", values, err)
	}
	q.IdempotencyKey = "after-delete"
	if _, err = s.Remember(ctx, p, q); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	valuesList, total, err := s.List(ctx, p, 1, 20, "共同")
	if err != nil || total != 1 || len(valuesList) != 1 {
		t.Fatalf("search %+v %d %v", valuesList, total, err)
	}
	_, total, err = s.List(ctx, p, 1, 20, "不存在")
	if err != nil || total != 0 {
		t.Fatalf("search missing %d %v", total, err)
	}
}
