package threadwait

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func collectTurnInvocationsTx(ctx context.Context, tx *sql.Tx, ws, convID, turnID string) ([]string, error) {
	ids, err := memberInvocationTableIDsTx(ctx, tx, ws, convID, turnID)
	if err != nil {
		return nil, err
	}
	memberIDs, err := memberDocInvocationsTx(ctx, tx, convID, turnID)
	if err != nil {
		return nil, err
	}
	receiptIDs, err := receiptDocInvocationsTx(ctx, tx, convID, turnID)
	if err != nil {
		return nil, err
	}
	return mergeSortedIDs(mergeSortedIDs(ids, memberIDs), receiptIDs), nil
}

func memberInvocationTableIDsTx(ctx context.Context, tx *sql.Tx, ws, convID, turnID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT invocation_id FROM member_invocations WHERE workspace=? AND conversation=? AND parent_turn_id=?`, ws, convID, turnID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func memberDocInvocationsTx(ctx context.Context, tx *sql.Tx, convID, turnID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM collaboration WHERE conversation=? AND kind='member'`, convID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m struct {
			LastInvocationID     string `json:"lastInvocationId"`
			LastInvocationTurnID string `json:"lastInvocationTurnId"`
			LocalTurn            string `json:"_invocationTurnId"`
		}
		if json.Unmarshal(raw, &m) == nil && m.LastInvocationID != "" && (m.LastInvocationTurnID == turnID || m.LocalTurn == turnID) {
			ids = append(ids, m.LastInvocationID)
		}
	}
	return ids, rows.Err()
}

func receiptDocInvocationsTx(ctx context.Context, tx *sql.Tx, convID, turnID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM collaboration_receipts WHERE conversation=? AND disposition='pending'`, convID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r api.CollaborationReceipt
		if json.Unmarshal(raw, &r) == nil && r.SourceTurnID == turnID && r.InvocationID != "" {
			ids = append(ids, r.InvocationID)
		}
	}
	return ids, rows.Err()
}

func pendingReceiptStateTx(ctx context.Context, tx *sql.Tx, convID, turnID string, wanted []string) ([]string, bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM collaboration_receipts WHERE conversation=? AND disposition='pending'`, convID)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	want := make(map[string]bool, len(wanted))
	for _, id := range wanted {
		want[id] = true
	}
	var satisfied []string
	urgent := false
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, false, err
		}
		var r api.CollaborationReceipt
		if json.Unmarshal(raw, &r) != nil || r.SourceTurnID != turnID || !want[r.InvocationID] {
			continue
		}
		satisfied = mergeSortedIDs(satisfied, []string{r.InvocationID})
		if r.Status == "failed" || r.Status == "input_required" {
			urgent = true
		}
	}
	return satisfied, urgent, rows.Err()
}

func hasActiveMembersTx(ctx context.Context, tx *sql.Tx, convID, turnID string, wanted, satisfied []string) (bool, error) {
	want := pendingWantedSet(wanted, satisfied)
	if len(want) == 0 {
		return false, nil
	}
	active, err := hasActiveMemberDocsTx(ctx, tx, convID, turnID, want)
	if err != nil || active {
		return active, err
	}
	return hasActiveInvocationsTx(ctx, tx, convID, turnID, want)
}

func pendingWantedSet(wanted, satisfied []string) map[string]bool {
	done := make(map[string]bool, len(satisfied))
	for _, id := range satisfied {
		done[id] = true
	}
	want := make(map[string]bool, len(wanted))
	for _, id := range wanted {
		if !done[id] {
			want[id] = true
		}
	}
	return want
}

func hasActiveMemberDocsTx(ctx context.Context, tx *sql.Tx, convID, turnID string, want map[string]bool) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM collaboration WHERE conversation=? AND kind='member'`, convID)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return false, err
		}
		if memberDocActiveForTurn(raw, turnID, want) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func memberDocActiveForTurn(raw []byte, turnID string, want map[string]bool) bool {
	var m struct {
		Status               string `json:"status"`
		LastInvocationID     string `json:"lastInvocationId"`
		LastInvocationTurnID string `json:"lastInvocationTurnId"`
		LocalTurn            string `json:"_invocationTurnId"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	if !want[m.LastInvocationID] || (m.LastInvocationTurnID != turnID && m.LocalTurn != turnID) {
		return false
	}
	return m.Status == "working" || m.Status == "queued" || m.Status == "input_required"
}

func hasActiveInvocationsTx(ctx context.Context, tx *sql.Tx, convID, turnID string, want map[string]bool) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT invocation_id,state FROM member_invocations WHERE conversation=? AND parent_turn_id=?`, convID, turnID)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, state string
		if err = rows.Scan(&id, &state); err != nil {
			return false, err
		}
		if want[id] && (state == "queued" || state == "working" || state == "input_required") {
			return true, nil
		}
	}
	return false, rows.Err()
}

func loadByTurnTx(ctx context.Context, q Queryer, turnID string) (api.ThreadMemberWait, bool, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT document FROM thread_member_waits WHERE turn_id=?`, turnID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return api.ThreadMemberWait{}, false, nil
	}
	if err != nil {
		return api.ThreadMemberWait{}, false, err
	}
	var w api.ThreadMemberWait
	if json.Unmarshal(raw, &w) != nil {
		return api.ThreadMemberWait{}, false, ErrInvalid
	}
	return w, true, nil
}

func saveTx(ctx context.Context, tx *sql.Tx, w api.ThreadMemberWait) error {
	raw, err := json.Marshal(w)
	if err != nil {
		return err
	}
	ready := 0
	if w.Ready {
		ready = 1
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO thread_member_waits(wait_id,turn_id,conversation,workspace,execution_generation,state,ready,resume_turn_id,updated_at,document) VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(wait_id) DO UPDATE SET state=excluded.state,ready=excluded.ready,resume_turn_id=excluded.resume_turn_id,updated_at=excluded.updated_at,document=excluded.document`,
		w.WaitID, w.TurnID, w.ConversationID, w.WorkspaceID, w.ExecutionGeneration, w.State, ready, w.ResumeTurnID, w.UpdatedAt.UnixNano(), raw)
	return err
}

func mergeSortedIDs(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	seen := make(map[string]bool, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, id := range list {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}
