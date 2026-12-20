package agentconversation

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// SQLite 故障发生在事务中任一步时，不能留下半条用户消息或可重放的投递意图。
func TestMainInputAdmissionRollbackKeepsStableRetry(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"messages", "main_inputs", "events", "turns", "conversations", "requests"} {
		t.Run(table, func(t *testing.T) {
			s := openTest(t)
			c, root := mainInputFixture(t, s)
			before := mainInputDurableView(t, s, c)
			verb := "INSERT"
			if table == "turns" || table == "conversations" {
				verb = "UPDATE"
			}
			installMainInputFault(t, s, table, verb)
			q := mainInputCandidate(c, "atomic-input")
			if _, _, err := s.AcceptMainInput(t.Context(), q, "atomic-input"); err == nil {
				t.Fatal("failed transaction acknowledged a new input")
			}
			if !bytes.Equal(before, mainInputDurableView(t, s, c)) {
				t.Fatal("failed admission changed messages, turn revision or event cursor")
			}
			if _, err := s.Find(t.Context(), c.WorkspaceID, "atomic-input"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("failed admission left a replay response: %v", err)
			}
			removeMainInputFault(t, s)
			a, fresh, err := s.AcceptMainInput(t.Context(), q, "atomic-input")
			if err != nil || fresh || a.MainInput == nil || a.MainInput.State != api.MainInputReceived || a.Turn.ID != root.ID {
				t.Fatalf("stable retry did not join original execution: %+v %v %v", a, fresh, err)
			}
			replay, fresh, err := s.AcceptMainInput(t.Context(), q, "atomic-input")
			if err != nil || fresh || replay.Message.ID != a.Message.ID {
				t.Fatalf("retry created a second message: %+v %v %v", replay, fresh, err)
			}
		})
	}
}

// 状态与幂等响应、事件水位必须一起提交，失败后同一输入仍可安全对账。
func TestMainInputStateRollbackKeepsReceiptAndCursor(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"main_inputs", "messages", "requests", "events", "turns"} {
		t.Run(table, func(t *testing.T) {
			s := openTest(t)
			c, _ := mainInputFixture(t, s)
			a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "state-input"), "state-input")
			if err != nil {
				t.Fatal(err)
			}
			before := mainInputDurableView(t, s, c)
			verb := "UPDATE"
			if table == "events" {
				verb = "INSERT"
			}
			installMainInputFault(t, s, table, verb)
			if err = s.updateMainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID, api.MainInputUnknown, "transport_lost"); err == nil {
				t.Fatal("partial state transition was acknowledged")
			}
			if !bytes.Equal(before, mainInputDurableView(t, s, c)) {
				t.Fatal("failed state update changed durable user view")
			}
			assertMainInputReplayState(t, s, c, "state-input", api.MainInputReceived)
			removeMainInputFault(t, s)
			if err = s.updateMainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID, api.MainInputUnknown, "transport_lost"); err != nil {
				t.Fatal(err)
			}
			assertMainInputReplayState(t, s, c, "state-input", api.MainInputUnknown)
		})
	}
}

// 一个损坏回执阻断整次恢复，不得先把另一条 received 输入改成可重新发送的状态。
func TestMainInputRecoveryCorruptLedgerFailsBeforeMutatingOtherInputs(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, _ := mainInputFixture(t, s)
	if _, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "pending-recovery"), "pending-recovery"); err != nil {
		t.Fatal(err)
	}
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "accepted-recovery"), "accepted-recovery")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.updateMainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID, api.MainInputAccepted, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE main_inputs SET document=json_set(document,'$.createdAt',123) WHERE id=?`, a.MainInput.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.recoverMainInputs(t.Context()); err == nil {
		t.Fatal("corrupt native acceptance journal was treated as safe to replay")
	}
	assertMainInputReplayState(t, s, c, "pending-recovery", api.MainInputReceived)
	assertMainInputReplayState(t, s, c, "accepted-recovery", api.MainInputAccepted)
	if _, err = s.db.Exec(`UPDATE main_inputs SET document=? WHERE id=?`, encode(api.MainInputReceipt{ID: a.MainInput.ID, MessageID: a.Message.ID, TurnID: a.Turn.ID, State: api.MainInputAccepted, CreatedAt: a.MainInput.CreatedAt}), a.MainInput.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.recoverMainInputs(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertMainInputReplayState(t, s, c, "pending-recovery", api.MainInputFailed)
	assertMainInputReplayState(t, s, c, "accepted-recovery", api.MainInputUnknown)
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(d.Turns) != 1 || len(d.Messages) != 3 {
		t.Fatalf("recovery created execution or messages: %+v %v", d, err)
	}
}

func TestMainInputStateRejectsInvalidOrForeignIdentityWithoutMutation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, _ := mainInputFixture(t, s)
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "protected-input"), "protected-input")
	if err != nil {
		t.Fatal(err)
	}
	before := mainInputDurableView(t, s, c)
	for _, tc := range []struct {
		name, workspace, id, state string
		want                       error
	}{
		{"foreign-workspace", "other-workspace", a.MainInput.ID, api.MainInputDelivered, ErrForbidden},
		{"missing-input", c.WorkspaceID, "missing-input", api.MainInputDelivered, ErrNotFound},
		{"invalid-state", c.WorkspaceID, a.MainInput.ID, "invented-state", ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := s.updateMainInput(t.Context(), tc.workspace, c.ID, tc.id, tc.state, "")
			if tc.name == "foreign-workspace" {
				if err == nil {
					t.Fatal("foreign workspace updated input")
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("state update: %v, want %v", err, tc.want)
			}
			if !bytes.Equal(before, mainInputDurableView(t, s, c)) {
				t.Fatal("rejected update changed input or event cursor")
			}
			assertMainInputReplayState(t, s, c, "protected-input", api.MainInputReceived)
		})
	}
}

func mainInputDurableView(t *testing.T, s *Store, c api.Conversation) []byte {
	t.Helper()
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(t.Context(), c.WorkspaceID, c.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return encode([]any{d, events})
}

func assertMainInputReplayState(t *testing.T, s *Store, c api.Conversation, key, state string) {
	t.Helper()
	a, err := s.Find(t.Context(), c.WorkspaceID, key)
	if err != nil || a.MainInput == nil || a.MainInput.State != state || a.Message.MainInput == nil || a.Message.MainInput.State != state {
		t.Fatalf("replay state want %s: %+v %v", state, a, err)
	}
}

func installMainInputFault(t *testing.T, s *Store, table, verb string) {
	t.Helper()
	// 表名和动作只来自本文件固定用例；故障仅限每个用例独立 SQLite。
	if _, err := s.db.Exec(fmt.Sprintf(`CREATE TRIGGER main_input_fault BEFORE %s ON %s BEGIN SELECT RAISE(ABORT,'input transaction unavailable'); END`, verb, table)); err != nil {
		t.Fatal(err)
	}
}

func removeMainInputFault(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`DROP TRIGGER main_input_fault`); err != nil {
		t.Fatal(err)
	}
}
