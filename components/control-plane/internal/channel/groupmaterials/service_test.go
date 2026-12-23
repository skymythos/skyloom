package groupmaterials

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testBodies string

func (b testBodies) Put(_ context.Context, key string, body []byte, _ string) (string, error) {
	p := filepath.Join(string(b), key)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return "", err
	}
	return gc.Digest(body), os.WriteFile(p, body, 0600)
}
func (b testBodies) Get(_ context.Context, key string, max int64) ([]byte, error) {
	body, err := os.ReadFile(filepath.Join(string(b), key))
	if int64(len(body)) > max {
		return nil, ErrLimit
	}
	return body, err
}

func materialService(t *testing.T) *Service {
	t.Helper()
	p, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	s := &Service{Pool: p, Bodies: testBodies(t.TempDir()), Parser: Parser{OCRLanguages: "eng"}}
	if err = s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}
func materialSnapshot() gc.Snapshot {
	a := gc.Attachment{ID: strings.Repeat("a", 64), MessageID: "om-unbound-b", Name: "plan.docx", ResourceKey: "file-plan", Kind: "file"}
	b := gc.Attachment{ID: strings.Repeat("b", 64), MessageID: "om-unbound-c", Name: "prices.xlsx", ResourceKey: "file-prices", Kind: "file"}
	s := gc.Snapshot{SnapshotID: "discussion-v1", GroupChatID: "group", TopicID: "topic", CutoffSeq: 3, Messages: []gc.Event{{MessageID: "m1", Seq: 1, ExternalAuthor: &gc.ExternalAuthor{Provider: "lark", Subject: "unbound-b"}, Attachments: []gc.Attachment{a}}, {MessageID: "m2", Seq: 2, ExternalAuthor: &gc.ExternalAuthor{Provider: "lark", Subject: "unbound-c"}, Attachments: []gc.Attachment{b}}}}
	return s
}

func TestMaterialInputFreezesUnboundAuthorsAndRecoversWithoutRedownload(t *testing.T) {
	s := materialService(t)
	q := Scope{ExecutionID: "execute-1", OwnerID: "initiator-a", WorkspaceID: "ws", ConversationID: "conv"}
	snap := materialSnapshot()
	calls := 0
	fetch := func(_ context.Context, a gc.Attachment) ([]byte, error) {
		calls++
		if a.Kind != "file" {
			t.Fatal(a)
		}
		if a.Name == "plan.docx" {
			return wordFixture(t), nil
		}
		return excelFixture(t), nil
	}
	v, err := s.Prepare(t.Context(), q, snap, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if v.Summary().Ready != 2 || v.Materials[0].Author != "lark:unbound-b" || !strings.Contains(Prompt(v), "Plan A") || !strings.Contains(v.Materials[0].RuntimePath, "inputs/group-materials/") {
		t.Fatalf("%+v", v)
	}
	prior, err := s.Prepare(t.Context(), q, snap, func(context.Context, gc.Attachment) ([]byte, error) { t.Fatal("redownload"); return nil, nil })
	if err != nil || prior.Digest != v.Digest || calls != 2 {
		t.Fatalf("%+v %v %d", prior, err, calls)
	}
	body, err := s.RawFile(t.Context(), q, v.ID, v.Materials[0].Attachment)
	if err != nil || gc.Digest(body) != v.Materials[0].Digest {
		t.Fatalf("%v", err)
	}
	other := q
	other.OwnerID = "other"
	if _, err = s.RawFile(t.Context(), other, v.ID, v.Materials[0].Attachment); err == nil {
		t.Fatal("foreign raw read")
	}
	if _, err = s.Prepare(t.Context(), other, snap, fetch); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	summary, err := s.Summary(t.Context(), q.ExecutionID)
	if err != nil || summary.InputID != v.ID || summary.Sources[1].Locations[1] != "报价!B1" {
		t.Fatalf("%+v %v", summary, err)
	}
	if missing, err := s.Summary(t.Context(), "absent"); err != nil || missing != nil {
		t.Fatal(err)
	}
	q.ExecutionID = "execute-2"
	snap.SnapshotID = "discussion-v2"
	v2, err := s.Prepare(t.Context(), q, snap, fetch)
	if err != nil || v2.ID == v.ID {
		t.Fatalf("%+v %v", v2, err)
	}
}

func TestInterruptedDownloadResumesCommittedFileAndRecordsActualFailure(t *testing.T) {
	s := materialService(t)
	q := Scope{ExecutionID: "recover", OwnerID: "a", WorkspaceID: "ws", ConversationID: "conv"}
	snap := materialSnapshot()
	first := 0
	_, err := s.Prepare(t.Context(), q, snap, func(_ context.Context, a gc.Attachment) ([]byte, error) {
		if a.Name == "plan.docx" {
			first++
			return wordFixture(t), nil
		}
		return nil, errors.New("temporary")
	})
	if err == nil {
		t.Fatal("transient download succeeded")
	}
	// 模拟原文已确认、解析回执尚未提交的中断窗口；恢复仍不能重新下载原文。
	if _, err = s.Pool.Exec(t.Context(), `UPDATE fusion_group_material_files SET result_key='',result_digest='' WHERE attachment_id=$1`, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	v, err := s.Prepare(t.Context(), q, snap, func(_ context.Context, a gc.Attachment) ([]byte, error) {
		if a.Name == "plan.docx" {
			t.Fatal("lost parsed checkpoint")
		}
		return nil, ErrSourceUnavailable
	})
	if err != nil || first != 1 || v.Summary().Failed != 1 || v.Materials[1].FailureCode != "source_unavailable" {
		t.Fatalf("%+v %v", v, err)
	}
	if !strings.Contains(Prompt(v), "failed") {
		t.Fatal("missing partial input warning")
	}
	_, err = s.Pool.Exec(t.Context(), `UPDATE fusion_group_material_inputs SET request_digest='changed' WHERE id=$1`, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Prepare(t.Context(), q, snap, func(context.Context, gc.Attachment) ([]byte, error) { return nil, nil }); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestLeaseFenceLimitAndObjectIntegrity(t *testing.T) {
	s := materialService(t)
	q := Scope{ExecutionID: "lease", OwnerID: "a", WorkspaceID: "ws", ConversationID: "conv"}
	snap := materialSnapshot()
	items, _ := selected(snap)
	v := gc.MaterialInput{ID: gc.Digest([]byte(q.ExecutionID + ":" + snap.SnapshotID)), DiscussionSnapshotID: snap.SnapshotID, Materials: items}
	token, _, _, err := s.claim(t.Context(), q, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Prepare(t.Context(), q, snap, func(context.Context, gc.Attachment) ([]byte, error) { return nil, nil }); !errors.Is(err, ErrWaiting) {
		t.Fatal(err)
	}
	if err = s.extend(t.Context(), v.ID, "wrong-token"); !errors.Is(err, ErrWaiting) {
		t.Fatal(err)
	}
	s.release(t.Context(), v.ID, token)
	result, err := s.Prepare(t.Context(), q, snap, func(context.Context, gc.Attachment) ([]byte, error) { return nil, ErrLimit })
	if err != nil || result.Summary().Failed != 2 {
		t.Fatalf("%+v %v", result, err)
	}
	var key string
	if err = s.Pool.QueryRow(t.Context(), `SELECT manifest_key FROM fusion_group_material_inputs WHERE id=$1`, v.ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Bodies.Put(t.Context(), key, []byte("tampered"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Prepare(t.Context(), q, snap, func(context.Context, gc.Attachment) ([]byte, error) { return nil, nil }); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = s.Prepare(t.Context(), q, snap, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if empty, err := s.Prepare(t.Context(), q, gc.Snapshot{}, nil); err != nil || empty.ID != "" {
		t.Fatal(err)
	}
}
