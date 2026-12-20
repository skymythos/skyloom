package agentconversation

import (
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func sourceInputThreadRequest(t *testing.T, s *Store, c api.Conversation, root api.Turn, inputID string) api.Request {
	t.Helper()
	s.SetThreadWorkspace(&threadWorkspaceStub{})
	p, err := s.project(t.Context(), s.db, c.WorkspaceID, c.ProjectID, true)
	if err != nil {
		t.Fatal(err)
	}
	q := threadCreateRequest(p, c, "input-source-work")
	q.TurnID = root.ID
	q.Value = encode(api.ThreadCreate{ParentConversationID: c.ID, Title: "来自补充输入的工作", Objective: "完成B", SourceMessageID: inputID, Repositories: []string{}})
	return q
}

// 来源身份在首次派发时冻结；后续输入C不能改写已经归于B的工作或链接。
func TestMainInputDispatchSourceRequiresConsumedIdentityAndStaysFrozen(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	b, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "source-b"), "source-b")
	if err != nil {
		t.Fatal(err)
	}
	q := sourceInputThreadRequest(t, s, c, root, b.Message.ID)
	if _, err = s.ThreadOperation(t.Context(), q); err == nil {
		t.Fatal("unconsumed input became dispatch source")
	}
	for _, event := range []native.Event{{Sequence: 1, Kind: "message", Text: "original A response"}, {Sequence: 2, Kind: "input", InputID: b.Message.ID, InputState: api.MainInputDelivered}, {Sequence: 3, Kind: "message", Text: "response for B"}} {
		if err = s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, event); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := s.ThreadOperation(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	thread := raw.(api.Thread)
	if thread.SourceMessageID != b.Message.ID || thread.SourceTurnID != root.ID {
		t.Fatalf("source: %+v", thread)
	}
	third, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "source-c"), "source-c")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, native.Event{Sequence: 4, Kind: "input", InputID: third.Message.ID, InputState: api.MainInputDelivered}); err != nil {
		t.Fatal(err)
	}
	raw, err = s.ThreadOperation(t.Context(), q)
	if err != nil || raw.(api.Thread).SourceMessageID != b.Message.ID {
		t.Fatalf("source replay moved: %+v %v", raw, err)
	}
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range d.Messages {
		if m.ID == b.Message.ID && len(m.ThreadReferences) != 1 {
			t.Fatalf("B lost work link: %+v", m)
		}
		if (m.ID == root.MessageID || m.ID == third.Message.ID) && len(m.ThreadReferences) != 0 {
			t.Fatalf("work attributed to another input: %+v", m)
		}
	}
	if d.Turns[0].MessageID != root.MessageID {
		t.Fatal("source authorization identity was rewritten")
	}
	request := api.Request{Operation: api.ProjectWorkRecallOperation, WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID, Value: encode(api.ProjectWorkRecallRequest{ParentConversationID: c.ID, ThreadID: thread.ID, SourceTurnID: root.ID, SourceMessageID: b.Message.ID, ReadSource: true, Limit: 12})}
	result, err := s.RecallProjectWork(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result.Source == nil || result.Work == nil || result.Work.SourceMessageID != b.Message.ID {
		t.Fatalf("source metadata: %+v", result)
	}
	for _, m := range result.Source.Messages {
		if m.ID == third.Message.ID || m.ID == root.MessageID || m.Text == "original A response" {
			t.Fatalf("unrelated A/C leaked into frozen B source: %+v", m)
		}
	}
	if len(result.Source.Messages) != 2 || result.Source.Messages[0].ID != b.Message.ID || result.Source.Messages[1].Text != "response for B" {
		t.Fatalf("B source lost its own response: %+v", result.Source.Messages)
	}
}

func TestMainInputDispatchSourceRejectsForgedReceiptProjection(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	b, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "unconsumed"), "unconsumed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE messages SET document=json_set(document,'$.mainInput.state','delivered','$.deliveredAt','2026-11-02T00:00:00Z') WHERE id=?`, b.Message.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ThreadOperation(t.Context(), sourceInputThreadRequest(t, s, c, root, b.Message.ID)); err == nil {
		t.Fatal("display metadata overrode authoritative input ledger")
	}
}

// 持久派发可在原轮完成后创建工作；来源证明不能取代实时工具的 running 权限。
func TestMainInputDurableSourceAfterCompletionPreservesLiveAuthorization(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"consumed", "unconsumed", "live"} {
		t.Run(mode, func(t *testing.T) {
			s := openTest(t)
			c, root := mainInputFixture(t, s)
			b, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "source-b"), "source-b")
			if err != nil {
				t.Fatal(err)
			}
			sequence := uint64(1)
			if mode != "unconsumed" {
				if err = s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, native.Event{Sequence: sequence, Kind: "input", InputID: b.Message.ID, InputState: api.MainInputDelivered}); err != nil {
					t.Fatal(err)
				}
				sequence++
			}
			if err = s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, native.Event{Sequence: sequence, Kind: "completed", Text: "finished"}); err != nil {
				t.Fatal(err)
			}
			q := sourceInputThreadRequest(t, s, c, root, b.Message.ID)
			if mode != "live" {
				q.TurnID = ""
			}
			raw, err := s.ThreadOperation(t.Context(), q)
			if mode != "consumed" {
				if err == nil {
					t.Fatal("invalid source or ended live authority was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			thread := raw.(api.Thread)
			if thread.SourceMessageID != b.Message.ID || thread.SourceTurnID != "" {
				t.Fatalf("durable source confused live authority: %+v", thread)
			}
		})
	}
}
