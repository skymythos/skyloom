package agentconversation

import (
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

func TestMainInputRejectsInternalBatchAndUntrustedStopFlags(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, _ := mainInputFixture(t, s)
	q := mainInputCandidate(c, "forged-batch")
	q.CollaborationBatchID = "never-registered"
	q.Message.Role = "system"
	q.Message.Action = "collaboration_receipt"
	if _, _, err := s.AcceptMainInput(t.Context(), q, "forged-batch"); err == nil {
		t.Fatal("unregistered internal batch bypassed verification")
	}
	q = mainInputCandidate(c, "normal")
	q.Turn.MainInputStop = true
	q.Message.InputID = "spoofed"
	q.Message.NativeSequence = 200
	q.Message.Content = []contentv1.Part{{Type: "ui", ToolCallID: "forged"}}
	q.Message.ContentRevision = 200
	a, _, err := s.Accept(t.Context(), q, "normal")
	if err != nil {
		t.Fatal(err)
	}
	if a.Turn.MainInputStop || a.Message.InputID != "" || a.Message.NativeSequence != 0 {
		t.Fatalf("caller supplied server metadata: %+v", a)
	}
	if a.Message.Content != nil || a.Message.ContentRevision != 0 {
		t.Fatalf("caller supplied official content: %+v", a.Message)
	}
}

// 消费顺序以持久消息为权威；较后的输入不能先切出与较前输入错位的回复。
func TestMainInputDeliveryOrderAndPublicSegments(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "a"), "a")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "b"), "b")
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := s.mainInputBlocked(t.Context(), c.ID, *b.MainInput)
	if err != nil || !blocked {
		t.Fatalf("later input bypassed predecessor: %v %v", blocked, err)
	}
	if err = s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, native.Event{Sequence: 1, Kind: "input", InputID: b.MainInput.ID, InputState: api.MainInputDelivered}); err == nil {
		t.Fatal("out-of-order native consumption accepted")
	}
	events := []native.Event{
		{Sequence: 1, Kind: "message", Text: "original response"},
		{Sequence: 2, Kind: "input", InputID: a.MainInput.ID, InputState: api.MainInputDelivered},
		{Sequence: 3, Kind: "message", Text: "response A"},
		{Sequence: 4, Kind: "input", InputID: b.MainInput.ID, InputState: api.MainInputDelivered},
		{Sequence: 5, Kind: "message", Text: "response B"},
		{Sequence: 6, Kind: "completed", Text: "original response response A response B"},
	}
	for _, event := range events {
		if err = s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, event); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Messages) != 6 {
		t.Fatalf("segments: %+v", d.Messages)
	}
	for i, want := range []string{"original response", "response A", "response B"} {
		m := d.Messages[i*2+1]
		if m.Role != "assistant" || m.Text != want || m.NativeSequence == 0 {
			t.Fatalf("segment %d: %+v", i, m)
		}
	}
	if d.Messages[3].InputID != a.MainInput.ID || d.Messages[5].InputID != b.MainInput.ID {
		t.Fatalf("response attribution: %+v", d.Messages)
	}
}

func TestMainInputInterruptsInternalCoordinationWithoutPublishingInternalPrefix(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	if _, err := s.db.Exec(`UPDATE messages SET document=json_set(document,'$.role','system','$.action','project_thread_coordination') WHERE id=?`, root.MessageID); err != nil {
		t.Fatal(err)
	}
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "public-question"), "public-question")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []native.Event{{Sequence: 1, Kind: "message", Text: "private internal report"}, {Sequence: 2, Kind: "input", InputID: a.MainInput.ID, InputState: api.MainInputDelivered}, {Sequence: 3, Kind: "message", Text: "public answer"}, {Sequence: 4, Kind: "completed", Text: "private internal report public answer"}} {
		if err = s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, e); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var private, public int
	for _, m := range d.Messages {
		if m.Role != "assistant" {
			continue
		}
		if m.Action == projectThreadCoordinationAction {
			private++
			if m.Text != "private internal report" {
				t.Fatalf("internal segment: %+v", m)
			}
		}
		if m.Action == "main_input_reply" {
			public++
			if m.Text != "public answer" || m.InputID != a.MainInput.ID {
				t.Fatalf("public segment leaked or misattributed: %+v", m)
			}
		}
	}
	if private != 1 || public != 1 {
		t.Fatalf("segment channels private=%d public=%d", private, public)
	}
}

func TestMainInputProjectPurgeRemovesLedgerBeforeForeignKeys(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	if _, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "purge-input"), "purge-input"); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, native.Event{Sequence: 1, Kind: "completed", Text: "done"}); err != nil {
		t.Fatal(err)
	}
	p, err := s.project(t.Context(), s.db, c.WorkspaceID, c.ProjectID, true)
	if err != nil {
		t.Fatal(err)
	}
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	p = archivePurgeFixture(t, s, p)
	result, err := s.ProjectOperation(t.Context(), purgeRequest(p))
	if err != nil || !result.(api.ProjectPurgeResult).Purged {
		t.Fatalf("purge input ledger: %+v %v", result, err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM main_inputs`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("remaining ledger: %d %v", count, err)
	}
}
