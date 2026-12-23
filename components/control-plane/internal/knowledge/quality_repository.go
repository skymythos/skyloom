package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
	"github.com/jackc/pgx/v5"
)

type QualityPolicy struct {
	WorkspaceID     string        `json:"workspaceId"`
	Revision        uint64        `json:"revision"`
	Enabled         bool          `json:"enabled"`
	AnalysisEnabled bool          `json:"analysisEnabled"`
	Hooks           []QualityHook `json:"hooks"`
}
type QualityHook struct {
	Phase   string `json:"phase"`
	Enabled bool   `json:"enabled"`
}

type qualityRepository interface {
	GetQualityEvent(context.Context, string) (q.Event, error)
	MetricQualityEvents(context.Context, time.Time) ([]q.Event, error)
	SaveRecallQuality(context.Context, RecallEvidence, q.Event) error
	GetRecallEvidence(context.Context, string) (RecallEvidence, error)
	SaveQualityEvent(context.Context, q.Event) (bool, error)
	ListQualityEvents(context.Context, q.Query) ([]q.Event, error)
	PendingQualityEvents(context.Context, int) ([]q.Event, error)
	MarkQualityExported(context.Context, string) error
	GetQualityPolicy(context.Context, string) (QualityPolicy, error)
	SaveQualityPolicy(context.Context, QualityPolicy, uint64) (QualityPolicy, error)
}

func (r *PostgresRepository) GetRecallEvidence(ctx context.Context, id string) (RecallEvidence, error) {
	var e RecallEvidence
	var bases, versions, hits []byte
	err := r.pool.QueryRow(ctx, `SELECT id,task_id,subject_id,organization_id,workspace_id,query,authorized_knowledge_base_ids,index_versions,hit_references,hit_count,queried_at,query_limit,conversation_id,turn_id,execution_kind FROM knowledge_control.recall_evidence WHERE id=$1`, id).Scan(&e.ID, &e.TaskID, &e.SubjectID, &e.OrganizationID, &e.WorkspaceID, &e.Query, &bases, &versions, &hits, &e.HitCount, &e.QueriedAt, &e.Limit, &e.ConversationID, &e.TurnID, &e.ExecutionKind)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, err
	}
	for _, v := range []struct {
		b   []byte
		out any
	}{{bases, &e.AuthorizedKBs}, {versions, &e.IndexVersions}, {hits, &e.Hits}} {
		if err = json.Unmarshal(v.b, v.out); err != nil {
			return e, err
		}
	}
	return e, nil
}
func (r *PostgresRepository) SaveQualityEvent(ctx context.Context, e q.Event) (bool, error) {
	payload, err := json.Marshal(e)
	if err != nil {
		return false, err
	}
	tag, err := r.pool.Exec(ctx, `INSERT INTO knowledge_control.quality_events(id,workspace_id,task_id,flow_id,evidence_id,subject_id,occurred_at,payload) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(id) DO NOTHING`, e.ID, e.WorkspaceID, e.TaskID, e.FlowID, e.EvidenceID, e.SubjectID, e.At, payload)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 1 {
		return true, nil
	}
	var existing []byte
	if err = r.pool.QueryRow(ctx, `SELECT payload FROM knowledge_control.quality_events WHERE id=$1`, e.ID).Scan(&existing); err != nil {
		return false, err
	}
	var old q.Event
	if err = json.Unmarshal(existing, &old); err != nil {
		return false, err
	}
	// The server timestamp is assigned only on first acceptance, not part of retry identity.
	e.At = old.At
	e.PolicyRevision = old.PolicyRevision
	e.TraceID = old.TraceID
	e.SpanID = old.SpanID
	payload, _ = json.Marshal(e)
	oldBytes, _ := json.Marshal(old)
	if string(payload) != string(oldBytes) {
		return false, ErrConflict
	}
	return false, nil
}
func (r *PostgresRepository) ListQualityEvents(ctx context.Context, v q.Query) ([]q.Event, error) {
	rows, err := r.pool.Query(ctx, `SELECT payload,subject_id FROM knowledge_control.quality_events WHERE workspace_id=$1 AND ($2='' OR task_id=$2) AND ($3='' OR flow_id=$3) AND occurred_at >= $4 AND occurred_at < $5 ORDER BY occurred_at DESC,id LIMIT $6`, v.WorkspaceID, v.TaskID, v.FlowID, v.From, v.To, v.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []q.Event{}
	for rows.Next() {
		var e q.Event
		var b []byte
		var subject string
		if err = rows.Scan(&b, &subject); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		e.SubjectID = subject
		out = append(out, e)
	}
	return out, rows.Err()
}
func (r *PostgresRepository) PendingQualityEvents(ctx context.Context, limit int) ([]q.Event, error) {
	rows, err := r.pool.Query(ctx, `SELECT payload,subject_id FROM knowledge_control.quality_events WHERE exported_at IS NULL ORDER BY occurred_at,id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []q.Event{}
	for rows.Next() {
		var e q.Event
		var b []byte
		var subject string
		if err = rows.Scan(&b, &subject); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		e.SubjectID = subject
		out = append(out, e)
	}
	return out, rows.Err()
}
func (r *PostgresRepository) MarkQualityExported(ctx context.Context, id string) error {
	_, err := r.pool.Exec(ctx, `UPDATE knowledge_control.quality_events SET exported_at=now() WHERE id=$1`, id)
	return err
}
func (r *PostgresRepository) GetQualityPolicy(ctx context.Context, id string) (QualityPolicy, error) {
	var p QualityPolicy
	var b []byte
	err := r.pool.QueryRow(ctx, `SELECT payload FROM knowledge_control.quality_policies WHERE workspace_id=$1`, id).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultQualityPolicy(id), nil
	}
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(b, &p)
	return p, err
}
func (r *PostgresRepository) SaveQualityPolicy(ctx context.Context, p QualityPolicy, expected uint64) (QualityPolicy, error) {
	p.Revision = expected + 1
	b, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	var affected int64
	if expected == 0 {
		tag, e := r.pool.Exec(ctx, `INSERT INTO knowledge_control.quality_policies(workspace_id,revision,payload) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.WorkspaceID, p.Revision, b)
		err = e
		affected = tag.RowsAffected()
	} else {
		tag, e := r.pool.Exec(ctx, `UPDATE knowledge_control.quality_policies SET revision=$2,payload=$3 WHERE workspace_id=$1 AND revision=$4`, p.WorkspaceID, p.Revision, b, expected)
		err = e
		affected = tag.RowsAffected()
	}
	if err != nil {
		return p, err
	}
	if affected != 1 {
		return p, ErrRevisionConflict
	}
	return p, nil
}

func defaultQualityPolicy(id string) QualityPolicy {
	return QualityPolicy{WorkspaceID: id, Enabled: true, AnalysisEnabled: true, Hooks: []QualityHook{{"retrieval.after", true}, {"retrieval.error", true}, {"skill.complete", true}, {"worknode.complete", true}, {"worknode.error", true}}}
}

func (r *PostgresRepository) SaveRecallQuality(ctx context.Context, e RecallEvidence, event q.Event) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	bases, _ := json.Marshal(e.AuthorizedKBs)
	versions, _ := json.Marshal(e.IndexVersions)
	hits, _ := json.Marshal(e.Hits)
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO knowledge_control.recall_evidence(id,task_id,subject_id,organization_id,workspace_id,query,authorized_knowledge_base_ids,index_versions,hit_references,hit_count,queried_at,query_limit,conversation_id,turn_id,execution_kind) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, e.ID, e.TaskID, e.SubjectID, e.OrganizationID, e.WorkspaceID, e.Query, bases, versions, hits, e.HitCount, e.QueriedAt, e.Limit, e.ConversationID, e.TurnID, e.ExecutionKind)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO knowledge_control.quality_events(id,workspace_id,task_id,flow_id,evidence_id,subject_id,occurred_at,payload) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, event.ID, event.WorkspaceID, event.TaskID, event.FlowID, event.EvidenceID, event.SubjectID, event.At, payload)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) GetQualityEvent(ctx context.Context, id string) (q.Event, error) {
	var e q.Event
	var b []byte
	var subject string
	err := r.pool.QueryRow(ctx, `SELECT payload,subject_id FROM knowledge_control.quality_events WHERE id=$1`, id).Scan(&b, &subject)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, err
	}
	err = json.Unmarshal(b, &e)
	e.SubjectID = subject
	return e, err
}

func (r *PostgresRepository) MetricQualityEvents(ctx context.Context, from time.Time) ([]q.Event, error) {
	rows, err := r.pool.Query(ctx, `SELECT payload FROM knowledge_control.quality_events WHERE occurred_at >= $1 AND exported_at IS NOT NULL ORDER BY occurred_at,id LIMIT 100001`, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []q.Event{}
	for rows.Next() {
		var e q.Event
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if len(out) > 100000 {
		return nil, ErrConflict
	}
	return out, rows.Err()
}
