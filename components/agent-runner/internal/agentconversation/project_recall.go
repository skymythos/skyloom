package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// RecallProjectWork 在数据权威端截取目录和正文，避免完整历史先穿过 RPC 大小上限。
// 例如 20 MiB 事件历史的 Thread 仍只返回最多12条正文片段；不查询 events 表。
func (s *Store) RecallProjectWork(ctx context.Context, request api.Request) (api.ProjectWorkRecallResponse, error) {
	var q api.ProjectWorkRecallRequest
	if json.Unmarshal(request.Value, &q) != nil || !validProjectRecall(request, q) {
		return api.ProjectWorkRecallResponse{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.ProjectWorkRecallResponse{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.projectRecallScope(ctx, tx, request, q); err != nil {
		return api.ProjectWorkRecallResponse{}, err
	}
	if q.ThreadID == "" {
		return s.projectRecallDirectory(ctx, tx, request, q)
	}
	work, err := s.projectRecallThread(ctx, tx, request, q)
	if err != nil {
		return api.ProjectWorkRecallResponse{}, err
	}
	if q.MetadataOnly {
		return api.ProjectWorkRecallResponse{Work: &work, Items: []api.ProjectWorkRecallThread{}, Messages: []api.ProjectWorkRecallMessage{}}, nil
	}
	return s.projectRecallContext(ctx, tx, request, q, work)
}

func validProjectRecall(request api.Request, q api.ProjectWorkRecallRequest) bool {
	if !validID(request.WorkspaceID) || !validID(request.ProjectID) || !validID(q.ParentConversationID) {
		return false
	}
	if q.Limit < 1 || q.Limit > api.ProjectWorkRecallPageLimit || len(q.Query) > 800 || q.TextOffset < 0 {
		return false
	}
	return validProjectRecallIDs(q)
}

func validProjectRecallIDs(q api.ProjectWorkRecallRequest) bool {
	for _, id := range []string{q.ThreadID, q.AfterThreadID, q.BeforeMessageID, q.MessageID, q.SourceTurnID, q.SourceMessageID} {
		if id != "" && !validID(id) {
			return false
		}
	}
	return true
}

func (s *Store) projectRecallScope(ctx context.Context, tx *sql.Tx, request api.Request, q api.ProjectWorkRecallRequest) error {
	project, err := s.project(ctx, tx, request.WorkspaceID, request.ProjectID, true)
	if err != nil {
		return err
	}
	parent, err := s.conversation(ctx, tx, request.WorkspaceID, q.ParentConversationID)
	if err != nil {
		return err
	}
	if project.UserID != s.owner || project.MainConversationID != parent.ID || parent.ProjectID != project.ID || parent.Type != "agent_session" || parent.ThreadID != "" {
		return ErrForbidden
	}
	return nil
}

const projectRecallProjection = `SELECT json_object(
 'id',th.id,'userId',json_extract(th.document,'$.context.project.userId'),'workspaceId',th.workspace,
 'projectId',th.project,'parentConversationId',json_extract(th.document,'$.parentConversationId'),
 'kind',COALESCE(json_extract(th.document,'$.kind'),'execution'),
 'workItemId',json_extract(th.document,'$.workItemId'),'operationRevision',json_extract(th.document,'$.operationRevision'),
 'requirementsRevision',json_extract(th.document,'$.requirementsRevision'),'executionGeneration',json_extract(th.document,'$.executionGeneration'),
 'title',substr(COALESCE(json_extract(th.document,'$.title'),''),1,160),
 'objective',substr(COALESCE(json_extract(th.document,'$.objective'),''),1,600),
 'state',th.state,'reviewStatus',json_extract(th.document,'$.reviewStatus'),
 'archived',json(CASE WHEN json_extract(th.document,'$.archived')=1 THEN 'true' ELSE 'false' END),
 'sourceTurnId',json_extract(th.document,'$.sourceTurnId'),'sourceMessageId',json_extract(th.document,'$.sourceMessageId'),'revision',th.revision,
 'projectRevision',json_extract(th.document,'$.context.project.revision'),
 'activeTurnCount',(SELECT count(*) FROM turns t WHERE t.conversation=th.id AND t.status IN ('queued','running')),
 'lastTurnStatus',(SELECT status FROM turns t WHERE t.conversation=th.id ORDER BY ordinal DESC LIMIT 1)
 ) FROM project_threads th `

func (s *Store) projectRecallDirectory(ctx context.Context, tx *sql.Tx, request api.Request, q api.ProjectWorkRecallRequest) (api.ProjectWorkRecallResponse, error) {
	filter := `WHERE th.workspace=? AND th.project=? AND th.parent=? AND th.id>?
 AND (instr(lower(th.id),lower(?))>0 OR instr(lower(COALESCE(json_extract(th.document,'$.title'),'')),lower(?))>0
 OR instr(lower(COALESCE(json_extract(th.document,'$.objective'),'')),lower(?))>0 OR instr(lower(COALESCE(json_extract(th.document,'$.workItemId'),'')),lower(?))>0)
 ORDER BY th.id LIMIT ?`
	query := strings.TrimSpace(q.Query)
	rows, err := tx.QueryContext(ctx, projectRecallProjection+filter, request.WorkspaceID, request.ProjectID, q.ParentConversationID, q.AfterThreadID, query, query, query, query, q.Limit+1)
	if err != nil {
		return api.ProjectWorkRecallResponse{}, err
	}
	defer func() { _ = rows.Close() }()
	result := api.ProjectWorkRecallResponse{Items: []api.ProjectWorkRecallThread{}, Messages: []api.ProjectWorkRecallMessage{}}
	for rows.Next() {
		var raw []byte
		var work api.ProjectWorkRecallThread
		if err = rows.Scan(&raw); err != nil {
			return result, err
		}
		if json.Unmarshal(raw, &work) != nil || work.UserID != s.owner {
			return result, ErrForbidden
		}
		result.Items = append(result.Items, work)
	}
	if len(result.Items) > q.Limit {
		result.Items = result.Items[:q.Limit]
		result.NextThreadID = result.Items[len(result.Items)-1].ID
	}
	return result, rows.Err()
}

func (s *Store) projectRecallThread(ctx context.Context, tx *sql.Tx, request api.Request, q api.ProjectWorkRecallRequest) (api.ProjectWorkRecallThread, error) {
	var raw []byte
	var work api.ProjectWorkRecallThread
	err := tx.QueryRowContext(ctx, projectRecallProjection+`WHERE th.id=? AND th.workspace=? AND th.project=? AND th.parent=?`, q.ThreadID, request.WorkspaceID, request.ProjectID, q.ParentConversationID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return work, ErrNotFound
	}
	if err != nil {
		return work, err
	}
	if json.Unmarshal(raw, &work) != nil || work.UserID != s.owner {
		return work, ErrForbidden
	}
	child, err := s.conversation(ctx, tx, request.WorkspaceID, work.ID)
	if err != nil {
		return work, err
	}
	if child.ProjectID != work.ProjectID || !recallChildBinding(child, work) {
		return work, ErrForbidden
	}
	return work, s.projectRecallEvidence(ctx, tx, &work)
}

func recallChildBinding(child api.Conversation, work api.ProjectWorkRecallThread) bool {
	if work.Kind == "discussion" {
		return child.ThreadID == ""
	}
	return child.ThreadID == work.ID && child.ParentConversationID == work.ParentConversationID
}

func (s *Store) projectRecallEvidence(ctx context.Context, tx *sql.Tx, work *api.ProjectWorkRecallThread) error {
	var criteria []byte
	err := tx.QueryRowContext(ctx, `SELECT substr(COALESCE(json_extract(document,'$.reviewNote'),''),1,600),
 (SELECT json_group_array(substr(value,1,160)) FROM json_each(project_threads.document,'$.acceptanceCriteria') WHERE key<8),
 COALESCE(json_array_length(json_extract(document,'$.acceptanceCriteria')),0)>8 FROM project_threads WHERE id=?`, work.ID).Scan(&work.ReviewNote, &criteria, &work.CriteriaTruncated)
	if err != nil || json.Unmarshal(criteria, &work.AcceptanceCriteria) != nil {
		return errors.Join(err, ErrInvalid)
	}
	err = tx.QueryRowContext(ctx, `SELECT id FROM project_thread_deliveries WHERE thread=?
 AND COALESCE(json_extract(document,'$.executionGeneration'),0)=? AND COALESCE(json_extract(document,'$.requirementsRevision'),0)=? ORDER BY rowid DESC LIMIT 1`, work.ID, work.ExecutionGeneration, work.RequirementsRevision).Scan(&work.LatestDeliveryID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
