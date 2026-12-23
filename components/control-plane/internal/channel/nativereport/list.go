package nativereport

import (
	"context"
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"time"

	"github.com/jackc/pgx/v5"
)

type Work struct {
	Phase               string              `json:"phase,omitempty"`
	Materials           *gc.MaterialSummary `json:"materials,omitempty"`
	ID                  string              `json:"id"`
	Title               string              `json:"title"`
	ConversationID      string              `json:"conversationId"`
	State               string              `json:"state"`
	GroupName           string              `json:"groupName,omitempty"`
	RequirementRevision int64               `json:"requirementRevision"`
	UpdatedAt           time.Time           `json:"updatedAt"`
	Report              *Version            `json:"report,omitempty"`
}

type ListQuery struct {
	WorkspaceID, Query, State string
	Page, Size                int
}
type Page struct {
	Works []Work `json:"works"`
	Total int    `json:"total"`
}

func (q ListQuery) Valid() bool {
	if q.WorkspaceID == "" || q.Page < 1 || q.Size < 1 || q.Size > 100 || q.Page-1 > int(^uint(0)>>1)/q.Size {
		return false
	}
	switch q.State {
	case "", "active", "paused", "cancelling", "completed", "failed", "cancelled", "expired":
		return true
	default:
		return false
	}
}

// 显式登记业务 Work 后才进入列表；Thread 准入和成员协作的内部 Root 保留在执行域。
// 不能用缺省标题把内部 Root 当作任务，也不能要求报告已生成才展示真正的 Work。
const workScopeSQL = ` FROM collaboration_roots r
 JOIN fusion_work_presentations p ON p.root_id=r.id
 LEFT JOIN fusion_group_chats g ON r.audience_kind='group' AND g.id=r.audience_id
 WHERE r.owner_user_id=$1 AND r.workspace_id=$2 AND r.contract_version=2
 AND (r.audience_kind='direct' OR EXISTS(SELECT 1 FROM fusion_group_members m WHERE m.group_id=r.audience_id AND m.user_id=$1 AND m.workspace_id=$2 AND m.can_read))
`

const workWhere = workScopeSQL + ` AND ($3='' OR strpos(lower(coalesce(p.title,'') || ' ' || r.id),lower($3))>0)
 AND ($4='' OR r.state=$4)`

// List 从原 Work 权威读取，并在同一数据库快照中计数、分页和关联最新报告。
// 它不创建 Workflow Task，也不会把 owner 的私人列表授予其他群成员。
func (p Postgres) List(ctx context.Context, owner string, q ListQuery) (Page, error) {
	if owner == "" || !q.Valid() {
		return Page{}, ErrInvalid
	}
	tx, err := p.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Page{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	page := Page{Works: []Work{}}
	if err = tx.QueryRow(ctx, "SELECT count(*)"+workWhere, owner, q.WorkspaceID, q.Query, q.State).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := tx.Query(ctx, `SELECT r.id,coalesce(p.title,'调研工作'),r.conversation_id,r.state,coalesce(g.name,''),r.requirement_revision,r.updated_at`+workWhere+` ORDER BY r.created_at DESC,r.id DESC LIMIT $5 OFFSET $6`, owner, q.WorkspaceID, q.Query, q.State, q.Size, (q.Page-1)*q.Size)
	if err != nil {
		return page, err
	}
	page.Works, err = readWorks(rows)
	rows.Close()
	if err != nil {
		return page, err
	}
	if err = fillWorkProjections(ctx, tx, page.Works); err != nil {
		return page, err
	}
	return page, tx.Commit(ctx)
}

func readWorks(rows pgx.Rows) ([]Work, error) {
	works := []Work{}
	for rows.Next() {
		var w Work
		if err := rows.Scan(&w.ID, &w.Title, &w.ConversationID, &w.State, &w.GroupName, &w.RequirementRevision, &w.UpdatedAt); err != nil {
			return nil, err
		}
		works = append(works, w)
	}
	return works, rows.Err()
}

func latestReport(ctx context.Context, tx pgx.Tx, root string) (*Version, error) {
	v, err := scan(tx.QueryRow(ctx, "SELECT "+columns+" FROM fusion_work_reports WHERE root_id=$1 ORDER BY version DESC LIMIT 1", root))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if v.DeliverySeq > 0 {
		err = tx.QueryRow(ctx, `SELECT state FROM fusion_group_outbox WHERE topic_id=$1 AND seq=$2`, v.Scope.TopicID, v.DeliverySeq).Scan(&v.DeliveryState)
	}
	return &v, err
}

func fillWorkProjections(ctx context.Context, tx pgx.Tx, works []Work) error {
	var err error
	for i := range works {
		works[i].Phase, err = workPhase(ctx, tx, works[i].ID)
		if err != nil {
			return err
		}
		works[i].Materials, err = workMaterials(ctx, tx, works[i].ID, works[i].RequirementRevision)
		if err != nil {
			return err
		}
		works[i].Report, err = latestReport(ctx, tx, works[i].ID)
		if err != nil {
			return err
		}
	}
	return nil
}
