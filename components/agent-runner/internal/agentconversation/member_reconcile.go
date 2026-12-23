package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

type MemberExecutionReader interface {
	Get(context.Context, managedrole.GetRequest) (managedrole.Execution, error)
}

// RunMemberReconciler follows local execution receipts independently of page
// polling or a Control Plane worker. Optimistic revisions fence concurrent RPCs.
func (s *Server) RunMemberReconciler(reader MemberExecutionReader) {
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	safego.Go(&s.wg, "agentconversation.member_reconcile", func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
				if err := s.store.reconcileMembers(s.ctx, reader, s.observeMemberReconciled); err != nil && s.ctx.Err() == nil {
					slog.Warn("协作成员状态与回执同步失败，将重试")
				}
			}
		}
	})
}
func (s *Store) reconcileMembers(ctx context.Context, reader MemberExecutionReader, afterTerminal ...func(context.Context, string, string, string)) error {
	values, err := s.pendingMemberDocuments(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, document := range values {
		if err := s.reconcileMember(ctx, reader, document, afterTerminal); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *Store) pendingMemberDocuments(ctx context.Context) (values []json.RawMessage, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.document FROM collaboration d JOIN conversations c ON c.id=d.conversation WHERE c.deleted=0 AND d.kind='member' AND json_extract(d.document,'$.status') IN ('working','input_required') AND json_extract(d.document,'$.agent.executionKind')='fusion_managed_role' AND COALESCE(json_extract(d.document,'$.executionId'),'')<>'' LIMIT 128`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		values = append(values, b)
	}
	return values, rows.Err()
}

type memberReconcileValue struct {
	ID, WorkspaceID, ConversationID, ExecutionID, LastInvocationID string
	Revision                                                       uint64
	Turn                                                           string `json:"_invocationTurnId"`
	Status                                                         string `json:"status"`
}

func (s *Store) reconcileMember(ctx context.Context, reader MemberExecutionReader, document json.RawMessage, afterTerminal []func(context.Context, string, string, string)) error {
	var fields map[string]json.RawMessage
	var value memberReconcileValue
	if json.Unmarshal(document, &fields) != nil || json.Unmarshal(document, &value) != nil {
		return ErrInvalid
	}
	result, available := memberCurrentResult(ctx, reader, value)
	if !available {
		return nil
	}
	if memberStateUnchanged(result.State, value.Status) {
		return nil
	}
	state, kind, memoryStatus := memberReconcileState(result.State)
	update, event := s.memberReconcileDocuments(value, fields, result, state, kind, memoryStatus)
	_, err := s.Collaboration(ctx, value.WorkspaceID, value.ConversationID, "members.update", api.Collaboration{ID: value.ID, Value: update, Event: event, Revision: value.Revision})
	if errors.Is(err, ErrConflict) {
		return nil
	}
	if err != nil {
		return err
	}
	notifyMemberTerminal(ctx, value, state, afterTerminal)
	return nil
}

func memberCurrentResult(ctx context.Context, reader MemberExecutionReader, value memberReconcileValue) (managedrole.Execution, bool) {
	result, err := reader.Get(ctx, managedrole.GetRequest{WorkspaceID: value.WorkspaceID, ConversationID: value.ConversationID, ExecutionID: value.ExecutionID})
	return result, err == nil
}

func memberStateUnchanged(state managedrole.State, stored string) bool {
	return state == managedrole.StateWorking && stored == "working" ||
		state == managedrole.StateInputRequired && stored == "input_required"
}

func notifyMemberTerminal(ctx context.Context, value memberReconcileValue, state string, callbacks []func(context.Context, string, string, string)) {
	if (state == "ready" || state == "failed") && value.Turn != "" && len(callbacks) > 0 {
		callbacks[0](ctx, value.WorkspaceID, value.ConversationID, value.Turn)
	}
}

func memberReconcileState(result managedrole.State) (state, kind, memoryStatus string) {
	switch result {
	case managedrole.StateCompleted:
		return "ready", "role_agent.invocation.completed", "not_collected"
	case managedrole.StateInputRequired:
		return "input_required", "role_agent.invocation.input_required", ""
	case managedrole.StateWorking:
		return "working", "role_agent.invocation.resumed", ""
	case managedrole.StateFailed:
		return "failed", "role_agent.invocation.failed", ""
	default:
		return "ready", "role_agent.invocation.completed", ""
	}
}

func (s *Store) memberReconcileDocuments(value memberReconcileValue, fields map[string]json.RawMessage, result managedrole.Execution, state, kind, memoryStatus string) (json.RawMessage, json.RawMessage) {
	now := time.Now().UTC()
	fields["status"], fields["revision"], fields["updatedAt"] = encode(state), encode(value.Revision+1), encode(now)
	fields["lastOutput"], fields["lastFailureCode"] = encode(result.Text), encode(result.ErrorCode)
	eventData := map[string]string{"status": state, "invocationId": value.LastInvocationID}
	// 托管角色业务记忆尚未接通；成功仅记录 not_collected，不写旧 JSONL。
	if memoryStatus != "" {
		fields["memoryStatus"] = encode(memoryStatus)
		eventData["memoryStatus"] = memoryStatus
	}
	event := map[string]any{"id": fmt.Sprintf("local-%s-%d", value.ID, value.Revision+1), "conversationId": value.ConversationID, "sessionId": value.ID, "turnId": value.Turn, "type": kind, "actorUserId": s.owner, "data": eventData, "occurredAt": now}
	return encode(fields), encode(event)
}
