package groupmaterials

import (
	"context"
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"os"
	"path/filepath"
	"testing"
)

func (b testBodies) Delete(_ context.Context, key string) error {
	err := os.Remove(filepath.Join(string(b), key))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func TestQueuedMaterialsAreVisibleBeforeAnyDownloadAndRecoverable(t *testing.T) {
	s := materialService(t)
	q := Scope{ExecutionID: "pending", OwnerID: "initiator", WorkspaceID: "ws", ConversationID: "conv"}
	snap := materialSnapshot()
	snap.MaterialMessages = []gc.MaterialMessage{{MessageReference: gc.MessageReference{Seq: 1}, Author: "lark:unbound", Attachments: []gc.Attachment{snap.Messages[0].Attachments[0]}}}
	summary, err := s.Enqueue(t.Context(), q, snap, "")
	if err != nil {
		t.Fatal(err)
	}
	if summary.State != "processing" || summary.Total != 1 || summary.Ready != 0 {
		t.Fatalf("not immediately visible: %+v", summary)
	}
	checked := 0
	s.SourceCheck = func(context.Context, gc.Attachment) (string, error) {
		checked++
		return "https://applink.larksuite.com/client/message/open?message_id=om-unbound-b", nil
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.ProcessQueued(cancelled, summary.InputID, func(context.Context, gc.Attachment) ([]byte, error) { t.Fatal("cancelled download"); return nil, nil }); err == nil {
		t.Fatal("cancelled job accepted")
	}
	input, err := s.ProcessQueued(t.Context(), summary.InputID, func(context.Context, gc.Attachment) ([]byte, error) { return wordFixture(t), nil })
	if err != nil || input.Summary().Ready != 1 || checked != 1 || input.Materials[0].Author != "lark:unbound" {
		t.Fatalf("%+v %v", input, err)
	}
	retry, err := s.Enqueue(t.Context(), q, snap, "owner-retry")
	if err != nil || retry.InputID == summary.InputID {
		t.Fatalf("retry did not create independent input: %+v %v", retry, err)
	}
}

func TestWithdrawnSourceCannotReuseParsedCheckpoint(t *testing.T) {
	s := materialService(t)
	q := Scope{ExecutionID: "withdraw", OwnerID: "owner", WorkspaceID: "ws", ConversationID: "conv"}
	snap := materialSnapshot()
	count := 0
	if _, err := s.Prepare(t.Context(), q, snap, func(context.Context, gc.Attachment) ([]byte, error) {
		count++
		if count == 1 {
			return wordFixture(t), nil
		}
		return nil, errors.New("interrupted")
	}); err == nil {
		t.Fatal("expected interruption")
	}
	s.SourceCheck = func(context.Context, gc.Attachment) (string, error) { return "", ErrSourceUnavailable }
	v, err := s.Prepare(t.Context(), q, snap, func(context.Context, gc.Attachment) ([]byte, error) {
		t.Fatal("withdrawn data downloaded")
		return nil, nil
	})
	if err != nil || v.Summary().Failed != 2 || len(v.Materials[0].Sections) != 0 {
		t.Fatalf("cached source reused: %+v %v", v, err)
	}
}

func TestExpiredMaterialCacheIsActuallyDeletedAndCannotBeRead(t *testing.T) {
	s := materialService(t)
	q := Scope{ExecutionID: "expiry", OwnerID: "owner", WorkspaceID: "ws", ConversationID: "conv"}
	v, err := s.Prepare(t.Context(), q, materialSnapshot(), func(context.Context, gc.Attachment) ([]byte, error) { return wordFixture(t), nil })
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.Pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_material_objects WHERE input_id=$1`, v.ID).Scan(&count); err != nil || count < 3 {
		t.Fatal("objects not journaled", count, err)
	}
	if _, err = s.Pool.Exec(t.Context(), `UPDATE fusion_group_material_inputs SET expires_at=now()-interval '1 second' WHERE id=$1`, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Input(t.Context(), v.ID); err == nil {
		t.Fatal("expired input readable")
	}
	if err = s.Cleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RawFile(t.Context(), q, v.ID, v.Materials[0].Attachment); err == nil {
		t.Fatal("expired raw readable")
	}
	var state string
	if err = s.Pool.QueryRow(t.Context(), `SELECT state FROM fusion_group_material_inputs WHERE id=$1`, v.ID).Scan(&state); err != nil || state != "expired" {
		t.Fatal(state, err)
	}
	if err = s.Pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_material_objects WHERE input_id=$1`, v.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("cleanup did not finish", count, err)
	}
}
