package groupchat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// 正文引用损坏是存储故障，不得被当作群记忆为空，也不能反序列化并释放另一群资产。
func TestGroupMemoryReadRejectsMissingCorruptAndForeignObjects(t *testing.T) {
	for _, fault := range []string{"missing", "digest", "foreign", "json"} {
		t.Run(fault, func(t *testing.T) {
			s, _, p, g := serviceFixture(t)
			ctx := t.Context()
			source := send(t, s, p, g, "source", "来源")
			q := RememberRequest{GroupChatID: g.ID, Title: "标题", Body: "正文", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
			memory, err := s.Remember(ctx, p, q)
			if err != nil {
				t.Fatal(err)
			}
			var key string
			if err = s.db.QueryRow(ctx, `SELECT body_key FROM fusion_group_memory_refs WHERE group_id=$1`, g.ID).Scan(&key); err != nil {
				t.Fatal(err)
			}
			var locator []string
			if json.Unmarshal([]byte(key), &locator) != nil || len(locator) != 2 {
				t.Fatal("invalid native reference")
			}
			doc, err := s.memory.GetByID(ctx, groupMemoryScope(g.ID), locator[1])
			if err != nil {
				t.Fatal(err)
			}
			switch fault {
			case "missing":
				err = s.memory.Delete(ctx, groupMemoryScope(g.ID), locator[1], doc.Revision, store.Actor{ID: "test"})
			case "digest":
				doc.BodyMarkdown = "corrupted"
				_, err = s.memory.Upsert(ctx, store.UpsertCommand{Scope: groupMemoryScope(g.ID), ExpectedRevision: doc.Revision, Document: doc})
			default:
				var projection any = "invalid-json"
				if fault == "foreign" {
					memory.GroupChatID = "other-group"
					projection = memory
				}
				doc.Metadata = map[string]any{"group": projection}
				_, err = s.memory.Upsert(ctx, store.UpsertCommand{Scope: groupMemoryScope(g.ID), ExpectedRevision: doc.Revision, Document: doc})
			}
			if err != nil {
				t.Fatal(err)
			}
			values, err := s.Memories(ctx, p, g.ID)
			if err == nil || len(values) != 0 {
				t.Fatalf("fault %s returned partial memory %+v %v", fault, values, err)
			}
			if fault == "missing" || fault == "digest" {
				if _, err = s.Remember(ctx, p, q); err == nil {
					t.Fatal("replay ignored corrupted stored receipt")
				}
			}
		})
	}
}

func TestGroupMemorySourceReadFailureAndCanceledStorage(t *testing.T) {
	s, b, p, g := serviceFixture(t)
	ctx := t.Context()
	source := send(t, s, p, g, "source", "来源")
	q := RememberRequest{GroupChatID: g.ID, Title: "标题", Body: "正文", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
	if _, err := s.Remember(ctx, p, q); err != nil {
		t.Fatal(err)
	}
	var key string
	if err := s.db.QueryRow(ctx, `SELECT body_key FROM fusion_group_events WHERE group_id=$1`, g.ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(b.root, key)); err != nil {
		t.Fatal(err)
	}
	if values, err := s.Memories(ctx, p, g.ID); err == nil || len(values) != 0 {
		t.Fatalf("missing source treated as empty success %+v %v", values, err)
	}
	q.IdempotencyKey = "another"
	if _, err := s.Remember(ctx, p, q); err == nil {
		t.Fatal("missing source was accepted")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Remember(canceled, p, q); err == nil {
		t.Fatal("canceled persistence accepted")
	}
	if _, err := s.Memories(canceled, p, g.ID); err == nil {
		t.Fatal("canceled read accepted")
	}
}

func TestGroupMemoryRejectsOversizedFieldsAndSourceOverrides(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	source := send(t, s, p, g, "source", "约定")
	q := RememberRequest{GroupChatID: g.ID, Title: "标题", Body: "正文", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
	for _, change := range []func(*RememberRequest){
		func(q *RememberRequest) { q.ID = strings.Repeat("x", 201); q.ExpectedRevision = 1 },
		func(q *RememberRequest) { q.Title = strings.Repeat("x", 241) }, func(q *RememberRequest) { q.Body = strings.Repeat("x", (32<<10)+1) },
		func(q *RememberRequest) { q.IdempotencyKey = strings.Repeat("x", 201) }, func(q *RememberRequest) { q.ExpectedRevision = -1 },
		func(q *RememberRequest) { q.Source.TopicID = "" }, func(q *RememberRequest) { q.Source.Seq = 0 }, func(q *RememberRequest) { q.Source.Digest = "" },
	} {
		bad := q
		change(&bad)
		if _, err := s.Remember(ctx, p, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid fields=%v", err)
		}
	}
	for _, change := range []func(*RememberRequest){func(q *RememberRequest) { q.Source.Digest = "wrong" }, func(q *RememberRequest) { q.Source.Revision++ }, func(q *RememberRequest) { q.Source.Seq++ }} {
		bad := q
		change(&bad)
		if _, err := s.Remember(ctx, p, bad); !errors.Is(err, ErrConflict) {
			t.Fatalf("source override=%v", err)
		}
	}
	if _, err := s.Remember(ctx, p, q); err != nil {
		t.Fatal(err)
	}
	q.Title = "same key, different decision"
	if _, err := s.Remember(ctx, p, q); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	values, err := s.Memories(ctx, p, g.ID)
	if err != nil || len(values) != 1 || values[0].Title != "标题" {
		t.Fatalf("replay overwrote data %+v %v", values, err)
	}
}

func TestGroupDirectorySearchPaginatesOnlyAuthorizedUnicodeMatches(t *testing.T) {
	s, _, p, _ := serviceFixture(t)
	ctx := t.Context()
	for _, name := range []string{"发布甲", "发布乙", "研发讨论"} {
		if _, err := s.Create(ctx, p, CreateRequest{Name: name, WorkspaceID: "workspace-a", IdempotencyKey: name}); err != nil {
			t.Fatal(err)
		}
	}
	stranger := person("stranger", "workspace-a")
	if _, err := s.Create(ctx, stranger, CreateRequest{Name: "发布私密", WorkspaceID: "workspace-a", IdempotencyKey: "private"}); err != nil {
		t.Fatal(err)
	}
	first, total, err := s.List(ctx, p, 1, 1, " 发布 ")
	if err != nil || total != 2 || len(first) != 1 {
		t.Fatalf("first %+v %d %v", first, total, err)
	}
	second, total, err := s.List(ctx, p, 2, 1, "发布")
	if err != nil || total != 2 || len(second) != 1 || first[0].ID == second[0].ID {
		t.Fatalf("second %+v %d %v", second, total, err)
	}
	last, total, err := s.List(ctx, p, 3, 1, "发布")
	if err != nil || total != 2 || len(last) != 0 {
		t.Fatalf("last %+v %d %v", last, total, err)
	}
	for _, args := range []struct {
		page, size int
		search     []string
	}{{0, 20, nil}, {1, 101, nil}, {1, 20, []string{"a", "b"}}, {1, 20, []string{strings.Repeat("x", 201)}}} {
		if _, _, err := s.List(ctx, p, args.page, args.size, args.search...); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, _, err := s.List(ctx, iam.Principal{}, 1, 20); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := s.List(canceled, p, 1, 20); err == nil {
		t.Fatal("canceled query accepted")
	}
}

// 迁移或异常导入超过容量时显式拒绝读取，不截断成看似完整的有效记忆集合。
func TestGroupMemoryCapacityRejectsAdditionalWritesAndPartialReads(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	source := send(t, s, p, g, "source", "约定")
	q := RememberRequest{GroupChatID: g.ID, Title: "标题", Body: "正文", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
	if _, err := s.Remember(ctx, p, q); err != nil {
		t.Fatal(err)
	}
	_, err := s.db.Exec(ctx, `INSERT INTO fusion_group_memory_refs(group_id,id,revision,body_key,digest) SELECT group_id,'imported-'||n,revision,body_key,digest FROM fusion_group_memory_refs CROSS JOIN generate_series(1,200) n WHERE group_id=$1`, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	q.IdempotencyKey = "over-capacity"
	if _, err = s.Remember(ctx, p, q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("capacity write=%v", err)
	}
	if values, err := s.Memories(ctx, p, g.ID); !errors.Is(err, ErrWaitingContext) || len(values) != 0 {
		t.Fatalf("over-capacity partial read=%+v %v", values, err)
	}
}

// 请求回执与当前版本同一 PG 事务；回执写入失败不能先更新有效记忆。
func TestGroupMemoryRequestReceiptFailureRollsBackCurrentVersion(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	source := send(t, s, p, g, "source", "约定")
	q := RememberRequest{GroupChatID: g.ID, Title: "标题", Body: "原有效正文", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
	first, err := s.Remember(ctx, p, q)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(ctx, `CREATE FUNCTION reject_memory_receipt() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected durable receipt failure'; END $$; CREATE TRIGGER reject_memory_receipt BEFORE INSERT ON fusion_group_memory_requests FOR EACH ROW EXECUTE FUNCTION reject_memory_receipt()`)
	if err != nil {
		t.Fatal(err)
	}
	q.ID, q.ExpectedRevision, q.IdempotencyKey, q.Body = first.ID, 1, "edit", "尚未提交的正文"
	if _, err = s.Remember(ctx, p, q); err == nil {
		t.Fatal("receipt failure ignored")
	}
	values, err := s.Memories(ctx, p, g.ID)
	if err != nil || len(values) != 1 || values[0].Revision != 1 || values[0].Body != "原有效正文" {
		t.Fatalf("failed transaction changed current memory %+v %v", values, err)
	}
	if _, err = s.db.Exec(ctx, `DROP TRIGGER reject_memory_receipt ON fusion_group_memory_requests`); err != nil {
		t.Fatal(err)
	}
	second, err := s.Remember(ctx, p, q)
	if err != nil || second.Revision != 2 {
		t.Fatalf("retry %+v %v", second, err)
	}
}

func TestGroupMemoryUnavailableMetadataIsAnError(t *testing.T) {
	s, _, p, g := serviceFixture(t)
	ctx := t.Context()
	source := send(t, s, p, g, "source", "约定")
	q := RememberRequest{GroupChatID: g.ID, Title: "标题", Body: "正文", Source: memorySourceFixture(source.Event, g.TopicID), IdempotencyKey: "remember"}
	if _, err := s.db.Exec(ctx, `DROP TABLE fusion_group_memory_refs`); err != nil {
		t.Fatal(err)
	}
	if values, err := s.Memories(ctx, p, g.ID); err == nil || len(values) != 0 {
		t.Fatalf("unavailable metadata treated as empty %+v %v", values, err)
	}
	if _, err := s.Remember(ctx, p, q); err == nil {
		t.Fatal("write admitted without metadata authority")
	}
}
