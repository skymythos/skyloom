package groupmaterials

import (
	"context"
	"encoding/json"
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

// Enqueue 只固定材料引用，不下载或解析。先展示 Work，再由独立 worker 消费。
// 同一执行重放沿用同一输入；retryKey 只来自 owner 的持久决策回执。
func (s *Service) Enqueue(ctx context.Context, q Scope, snap gc.Snapshot, retryKey string) (gc.MaterialSummary, error) {
	items, err := selected(snap)
	if err != nil {
		return gc.MaterialSummary{}, err
	}
	id := gc.Digest([]byte(q.ExecutionID + ":" + snap.SnapshotID + ":" + retryKey))
	v := gc.MaterialInput{ID: id, DiscussionSnapshotID: snap.SnapshotID, Materials: items}
	request, _ := json.Marshal(items)
	raw, _ := json.Marshal(v)
	scope, _ := json.Marshal(q)
	_, err = s.Pool.Exec(ctx, `INSERT INTO fusion_group_material_inputs(id,execution_id,owner_id,workspace_id,conversation_id,snapshot_id,request_digest,request,execution_scope) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(id) DO NOTHING`, id, q.ExecutionID, q.OwnerID, q.WorkspaceID, q.ConversationID, snap.SnapshotID, gc.Digest(request), raw, scope)
	if err != nil {
		return gc.MaterialSummary{}, err
	}
	return s.InputSummary(ctx, id)
}

func (s *Service) InputSummary(ctx context.Context, id string) (gc.MaterialSummary, error) {
	var raw, request []byte
	var state string
	err := s.Pool.QueryRow(ctx, `SELECT summary,request,state FROM fusion_group_material_inputs WHERE id=$1`, id).Scan(&raw, &request, &state)
	if err != nil {
		return gc.MaterialSummary{}, err
	}
	if state == "ready" {
		var summary gc.MaterialSummary
		err = json.Unmarshal(raw, &summary)
		summary.State = "ready"
		return summary, err
	}
	if state == "expired" || state == "purging" {
		return gc.MaterialSummary{State: "expired"}, ErrExpired
	}
	var input gc.MaterialInput
	if json.Unmarshal(request, &input) != nil {
		return gc.MaterialSummary{}, ErrInvalid
	}
	summary := input.Summary()
	summary.State = "processing"
	err = s.progressStates(ctx, &summary)
	return summary, err
}

func (s *Service) progressStates(ctx context.Context, summary *gc.MaterialSummary) error {
	rows, err := s.Pool.Query(ctx, `SELECT attachment_id,state FROM fusion_group_material_files WHERE input_id=$1`, summary.InputID)
	if err != nil {
		return err
	}
	defer rows.Close()
	states := map[string]string{}
	for rows.Next() {
		var id, state string
		if err = rows.Scan(&id, &state); err != nil {
			return err
		}
		states[id] = state
	}
	for i := range summary.Sources {
		if state := states[summary.Sources[i].ID]; state != "" {
			summary.Sources[i].State = state
		}
	}
	return rows.Err()
}

func (s *Service) NextQueued(ctx context.Context) (string, error) {
	var id string
	err := s.Pool.QueryRow(ctx, `SELECT m.id FROM fusion_group_material_inputs m JOIN fusion_work_intakes w ON w.material_input_id=m.id JOIN collaboration_roots r ON r.id=w.root_id WHERE m.state IN ('pending','ready') AND m.expires_at>now() AND (m.lease_until IS NULL OR m.lease_until<now()) AND w.phase='processing' AND r.state='active' ORDER BY m.updated_at,m.id LIMIT 1`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// ProcessQueued 在独立受监督 worker 中运行；取消保留检查点，不能固化为文件损坏。
func (s *Service) ProcessQueued(ctx context.Context, id string, fetch Fetch) (gc.MaterialInput, error) {
	var raw, scope []byte
	err := s.Pool.QueryRow(ctx, `SELECT request,execution_scope FROM fusion_group_material_inputs WHERE id=$1 AND state='pending' AND expires_at>now()`, id).Scan(&raw, &scope)
	var v gc.MaterialInput
	var q Scope
	if err != nil {
		return v, err
	}
	if json.Unmarshal(raw, &v) != nil || json.Unmarshal(scope, &q) != nil {
		return v, ErrInvalid
	}
	token, key, digest, err := s.claim(ctx, q, v)
	if err != nil {
		return v, err
	}
	if key != "" {
		return s.readInput(ctx, key, digest)
	}
	return s.processInput(ctx, v, token, fetch)
}

func (s *Service) Input(ctx context.Context, id string) (gc.MaterialInput, error) {
	var key, digest string
	err := s.Pool.QueryRow(ctx, `SELECT manifest_key,digest FROM fusion_group_material_inputs WHERE id=$1 AND state='ready' AND expires_at>now()`, id).Scan(&key, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return gc.MaterialInput{}, ErrExpired
	}
	if err != nil {
		return gc.MaterialInput{}, err
	}
	return s.readInput(ctx, key, digest)
}

// Retry 复用 owner 当时选定的来源，不把回复选取的一份材料扩大成全部历史附件。
func (s *Service) Retry(ctx context.Context, q Scope, original, retryKey string) (gc.MaterialSummary, error) {
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT request FROM fusion_group_material_inputs WHERE id=$1 AND owner_id=$2 AND workspace_id=$3 AND conversation_id=$4`, original, q.OwnerID, q.WorkspaceID, q.ConversationID).Scan(&raw)
	if err != nil {
		return gc.MaterialSummary{}, err
	}
	var input gc.MaterialInput
	if json.Unmarshal(raw, &input) != nil || input.ID != original {
		return gc.MaterialSummary{}, ErrInvalid
	}
	snap := gc.Snapshot{SnapshotID: input.DiscussionSnapshotID, MaterialMessages: []gc.MaterialMessage{}}
	for _, m := range input.Materials {
		snap.MaterialMessages = append(snap.MaterialMessages, gc.MaterialMessage{MessageReference: gc.MessageReference{Seq: m.MessageSeq}, Author: m.Author, Attachments: []gc.Attachment{m.Attachment}})
	}
	return s.Enqueue(ctx, q, snap, retryKey)
}
